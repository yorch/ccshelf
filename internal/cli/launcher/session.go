package launcher

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yorch/ccshelf/internal/cache"
	"github.com/yorch/ccshelf/internal/claude"
	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/names"
	"github.com/yorch/ccshelf/internal/orgconfig"
	"github.com/yorch/ccshelf/internal/profile"
	"github.com/yorch/ccshelf/internal/profile/gitsource"
	"github.com/yorch/ccshelf/internal/profile/pluginsource"
	"github.com/yorch/ccshelf/internal/trust"
	"github.com/yorch/ccshelf/internal/ui"
)

// PreparedSource is a profile source that must be prepared (fetched and
// verified) before use. gitsource.Source and pluginsource.Source satisfy it.
type PreparedSource interface {
	profile.Source
	// Prepare makes the source usable.
	Prepare(ctx context.Context) error
}

// GitFactory builds a git source from options. Tests replace it so that no
// repository is cloned.
type GitFactory func(opts gitsource.Options) (PreparedSource, error)

func defaultGit(opts gitsource.Options) (PreparedSource, error) {
	s, err := gitsource.New(opts)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// cachedLister is implemented by git sources that can list the commits they
// have cached (gitsource.Source), newest first.
type cachedLister interface {
	CachedCommits() ([]string, error)
}

// cachedPreparer is implemented by git sources that can be prepared from a
// verified cached checkout of a known commit without any network access
// (gitsource.Source). Sources that do not implement it are always prepared
// with Prepare.
type cachedPreparer interface {
	PrepareCached(ctx context.Context, commit string) error
}

// commitPreparer is implemented by git sources that can fetch one known commit
// by id without resolving any ref (gitsource.Source).
type commitPreparer interface {
	PrepareAt(ctx context.Context, commit string) error
}

// orgConfigSource is implemented by sources that read the org config
// (ccshelf.toml) themselves, from the pinned tree they verified.
type orgConfigSource interface {
	OrgConfig() (cfg *orgconfig.Config, found bool)
}

// sourceFailure is a shared source that could not be loaded in this run.
type sourceFailure struct {
	label string
	err   error
}

// projectState is what is known about the working directory's .ccshelf folder.
type projectState struct {
	// Root is the real path of the directory that holds .ccshelf, or "".
	Root string
	// Present is true when a .ccshelf folder was found.
	Present bool
	// Allowed is true when project profiles may be loaded (SR2).
	Allowed bool
	// Reason says why project profiles are not loaded, when Present.
	Reason string
}

// session is the resolved shared state of one command invocation.
type session struct {
	l       *launcher
	cc      *clicore.Context
	cfg     *config.Config
	cfgPath string
	// choice and env are the account choice and the child environment.
	choice config.AccountChoice
	env    []string
	cwd    string
	bin    string

	sources []profile.Source
	// unconfirmed has the ID of each git source whose commit does not come from
	// its configured ref: the remote was not reachable, so an older cached
	// checkout is used. Its ref and commit must never be recorded together.
	unconfirmed map[string]bool
	// protectedPlugins and protectedMCP are what the settings must never mask:
	// the declared lists plus the last known ones of a source that is
	// unavailable or that protects less than before (see guardProtected). pinPlugins and pinMCP are the declared lists only; they are
	// what the trust closure pins.
	protectedPlugins []string
	protectedMCP     []string
	pinPlugins       []string
	pinMCP           []string
	assumedPlugins   []string
	assumedMCP       []string
	hasPluginSource  bool
	proj             projectState

	// refresh makes git sources re-resolve their tag on the remote instead of
	// using the commit the trust lockfile pinned (trust, ls --refresh).
	refresh bool
	// refreshBranches is refresh for the git sources that track a branch only
	// (run --refresh): tags and commits keep using the pinned commit.
	refreshBranches bool
	// install is run --install-missing: the pipeline may install the plugins
	// of the profile that claude does not list.
	install installRequest
	// branchFresh holds the locators of the branch sources whose head was
	// resolved on the remote while the sources were prepared, so the periodic
	// check does not ask the remote a second time.
	branchFresh map[string]bool
	// pinned maps a tracked branch (branchKey) to the commit that the profile
	// being run trusted. It overrides the newest recorded commit, which may
	// be the one another profile accepted.
	pinned map[string]string
	// failed lists the shared sources that could not be loaded; their profiles
	// are unavailable but nothing else is affected.
	failed []sourceFailure
	// warnings are the warnings raised while the sources were prepared; run
	// adds them to the structured warnings (dry-run --json), because the
	// terminal of the claude TUI hides what was printed before it started.
	warnings []string
	// gitIDs holds the ids of the prepared git sources, which are the ones
	// expected to carry a ccshelf.toml.
	gitIDs map[string]bool
	// gitConf holds the configuration of each prepared git source by its id.
	gitConf map[string]config.SourceConfig
	// gitReads are the git sources that were read, in the order of the
	// configuration.
	gitReads []gitRead
	// record is what the git sources protected before (see compareWithRecord),
	// and recordErr is why it cannot be read. lost is what they lost since.
	record    map[config.GitIdentity]trust.Protection
	recordErr error
	lost      []protectLoss
	// lock caches the trust lockfile entries read for the cached commits.
	lock       []trust.Entry
	lockLoaded bool
	// lockErr is why the lockfile could not be read (lock is then empty).
	lockErr error
	// marketplaces is the memoized answer of listMarketplaces.
	marketplaces       []claude.Marketplace
	marketplacesErr    error
	marketplacesListed bool
	// check is set for "ccshelf doctor" only. The session then writes nothing,
	// uses no network and goes on after a problem that stops a run.
	check *setupCheck
}

// loadConfig reads the configuration named by --config or the default path.
func loadConfig(cc *clicore.Context) (*config.Config, string, error) {
	return cc.LoadConfig()
}

// writableConfig is the configuration as a command that changes it read it:
// paths keep the text that the user wrote, and raw holds the exact bytes, so
// the write is refused if the file changes in between.
type writableConfig struct {
	cfg  *config.Config
	path string
	// raw is nil when the file does not exist yet.
	raw []byte
	// baseline is cfg encoded as it was read, to find a save that changes
	// nothing.
	baseline []byte
	// wrote is true after a save replaced an existing file.
	wrote bool
	// created is true after a save created the file.
	created bool
	// unlock releases the configuration lock.
	unlock func()
	// lockErr is why there is no lock. A save that has something to write
	// returns it.
	lockErr error
}

// commentsDropped reports whether a save replaced a file that had comments.
// The new file has none.
func (w *writableConfig) commentsDropped() bool {
	return w.wrote && config.HasComment(w.raw)
}

// warnCommentsDropped warns after a save that replaced a file with comments.
// It prints nothing otherwise.
func (w *writableConfig) warnCommentsDropped(cc *clicore.Context) {
	if w.commentsDropped() {
		warnf(cc, "wrote %s without its comments (the previous file, with the comments, is kept as %s)",
			ui.SanitizeLine(w.path), ui.SanitizeLine(config.BackupPath(w.path)))
	}
}

// beforeConfigSave is a test seam. It runs just before a save writes.
var beforeConfigSave func()

// loadConfigForWrite reads the configuration for "account add" and "account
// rm", which prompt for nothing after this. It holds the configuration lock
// until the caller calls unlock, so parallel commands build on each other.
//
// With create, a missing file gives the defaults, and save then creates the
// file. Without create, a missing --config file is an error, and a missing
// default file gives the defaults without a lock, because there is nothing to
// change. When the lock cannot be taken, only a save that writes fails.
func loadConfigForWrite(ctx context.Context, cc *clicore.Context, create bool) (*writableConfig, error) {
	p, err := configPath(cc)
	if err != nil {
		return nil, err
	}
	if !create {
		if _, _, exists, err := cc.ReadConfig(); err != nil {
			return nil, err
		} else if !exists {
			return &writableConfig{cfg: config.Default(), path: p, unlock: func() {}}, nil
		}
	}
	unlock, lockErr := lockConfig(ctx, p)
	if lockErr != nil {
		unlock = func() {}
	}
	if ctx.Err() != nil {
		unlock()
		return nil, ctx.Err()
	}
	w, err := readConfigForWrite(p)
	if err != nil {
		unlock()
		return nil, err
	}
	w.unlock, w.lockErr = unlock, lockErr
	return w, nil
}

func readConfigForWrite(p string) (*writableConfig, error) {
	raw, err := config.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return &writableConfig{cfg: config.Default(), path: p}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("configuration %s: %w", p, err)
	}
	cfg, err := config.ParseUnexpanded(raw, p)
	if err != nil {
		return nil, fmt.Errorf("configuration %s: %w", p, err)
	}
	base, err := config.EncodeUnexpanded(cfg)
	if err != nil {
		return nil, fmt.Errorf("configuration %s: %w", p, err)
	}
	return &writableConfig{cfg: cfg, path: p, raw: raw, baseline: base}, nil
}

// save writes cfg without expanding paths. For an existing file it refuses to
// write when the file changed since it was read, and it keeps the previous
// file as a .bak. It writes nothing when cfg encodes to what was read. For a
// missing file it creates the file and refuses if the file appeared since.
func (w *writableConfig) save(cfg *config.Config) error {
	data, err := config.EncodeUnexpanded(cfg)
	if err != nil {
		return err
	}
	changed := func() error {
		return withHint(fmt.Errorf("%s changed while editing, nothing written", ui.SanitizeLine(w.path)),
			"run the command again to start from the current file")
	}
	if w.raw != nil && bytes.Equal(data, w.baseline) {
		return nil
	}
	if w.lockErr != nil {
		return w.lockErr
	}
	if w.raw == nil {
		if beforeConfigSave != nil {
			beforeConfigSave()
		}
		if err := config.CreateNew(w.path, data); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return changed()
			}
			return err
		}
		w.created = true
		return nil
	}
	if beforeConfigSave != nil {
		beforeConfigSave()
	}
	if _, err := config.SaveRawChecked(w.path, data, w.raw); err != nil {
		if errors.Is(err, config.ErrChangedWhileEditing) {
			return changed()
		}
		return err
	}
	w.wrote = true
	return nil
}

// openOpts says what open prepares.
type openOpts struct {
	// prepare fetches and verifies the git sources and locates the plugin
	// sources. Without it only local names are available.
	prepare bool
	// needClaude locates the claude binary.
	needClaude bool
	// refresh re-resolves git tags on the remote even when the trust lockfile
	// pins a cached commit (the trust command and ls --refresh).
	refresh bool
	// refreshBranches re-resolves the branch of git sources that track one,
	// and nothing else (run --refresh).
	refreshBranches bool
	// pinned makes branch sources use the given commits (see session.pinned).
	pinned map[string]string
}

// open loads the configuration, resolves the initial account (the profile's
// own account is applied later by run), and builds the sources. When prepare
// is false git and plugin sources are not fetched or located (used by
// commands that only need local names).
func (l *launcher) open(ctx context.Context, cc *clicore.Context, prepare bool) (*session, error) {
	return l.openWith(ctx, cc, openOpts{prepare: prepare})
}

// openWith is open with all the options.
func (l *launcher) openWith(ctx context.Context, cc *clicore.Context, o openOpts) (*session, error) {
	cfg, cfgPath, err := loadConfig(cc)
	if err != nil {
		return nil, err
	}
	cwd, err := cc.Getwd()
	if err != nil {
		return nil, fmt.Errorf("working directory: %w", err)
	}
	choice, extra, err := cc.AccountEnv(cfg, "")
	if err != nil {
		return nil, err
	}
	s := &session{
		l: l, cc: cc, cfg: cfg, cfgPath: cfgPath, choice: choice, cwd: cwd,
		env: cc.AccountEnviron(choice, extra), refresh: o.refresh, refreshBranches: o.refreshBranches, gitIDs: map[string]bool{}, gitConf: map[string]config.SourceConfig{}, branchFresh: map[string]bool{}, pinned: o.pinned,
	}
	if o.needClaude {
		if _, err := s.locate(); err != nil {
			return nil, ui.Failure(err)
		}
	}
	if err := s.buildSources(ctx, o.prepare); err != nil {
		return nil, err
	}
	if o.prepare {
		s.pruneCache()
	}
	return s, nil
}

// locate finds the claude binary: --claude, then claude.path from the
// configuration, then the usual search (see claude.Locate).
func (s *session) locate() (string, error) {
	if s.bin != "" {
		return s.bin, nil
	}
	override := s.cc.G.ClaudePath
	if override == "" {
		override = s.cfg.Claude.Path
	}
	bin, err := claude.Locate(override)
	if err != nil {
		if errors.Is(err, claude.ErrNotFound) {
			return "", withHint(err, "install Claude Code, or pass --claude <path> or set claude.path in the configuration")
		}
		return "", err
	}
	s.bin = bin
	return bin, nil
}

// findProject walks up from dir to the nearest directory holding .ccshelf
// (never the user's home directory, which is not a project).
func findProject(dir, goos string) string {
	home, _ := os.UserHomeDir()
	for {
		if !samePath(dir, home, goos) {
			if fi, err := os.Lstat(filepath.Join(dir, trust.ProjectFolder)); err == nil && fi.IsDir() {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func detectProject(cfg *config.Config, cwd, goos string) projectState {
	root := findProject(cwd, goos)
	if root == "" {
		return projectState{}
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	st := projectState{Root: root, Present: true}
	if !cfg.Trust.TrustProjectProfiles {
		st.Reason = "project profiles are off (trust.trust_project_profiles is false)"
		return st
	}
	pp, err := config.ProjectTrustPath()
	if err != nil {
		st.Reason = fmt.Sprintf("project trust file: %v", err)
		return st
	}
	ps, err := trust.OpenProjects(pp)
	if err != nil {
		st.Reason = fmt.Sprintf("project trust file: %v", err)
		return st
	}
	ok, err := trust.ProjectAllowed(cfg, ps, root)
	switch {
	case err != nil:
		st.Reason = fmt.Sprintf("the .ccshelf folder cannot be trusted: %v", err)
	case !ok:
		st.Reason = "the .ccshelf folder is not trusted (or changed since). Review it, then run: ccshelf trust --project"
	default:
		st.Allowed = true
	}
	return st
}

// caseInsensitiveOS reports whether paths are compared without regard to case
// on goos (the default file systems of Windows and macOS are case-insensitive).
func caseInsensitiveOS(goos string) bool { return goos == "windows" || goos == "darwin" }

// samePath compares two cleaned paths, ignoring case on Windows and macOS. An
// empty path equals nothing.
func samePath(a, b, goos string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = filepath.Clean(a), filepath.Clean(b)
	if caseInsensitiveOS(goos) {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// sameDir reports whether two directories are the same place (best effort,
// resolving symlinks that exist, and ignoring case on Windows and macOS).
func sameDir(a, b, goos string) bool {
	norm := func(p string) string {
		p = filepath.Clean(p)
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return p
	}
	return samePath(norm(a), norm(b), goos)
}

// buildSources assembles the source list: the personal directory first, then
// the configured sources in order, then the trusted project folder. A shared
// source that cannot be loaded is reported as a warning and left out (see
// failSource); the others still load.
func (s *session) buildSources(ctx context.Context, prepare bool) error {
	personal, err := profile.PersonalDir()
	if err != nil {
		return fmt.Errorf("personal profiles directory: %w", err)
	}
	s.sources = append(s.sources, profile.DirSource(profile.KindPersonal, personal))
	newGit := s.l.opt.NewGit
	if newGit == nil {
		newGit = defaultGit
	}
	for i, sc := range s.cfg.Sources {
		switch sc.Type {
		case config.SourceDir:
			p, err := sc.ResolvedPath()
			if err != nil {
				// For example an unset variable. The other sources still work.
				label := fmt.Sprintf("source %d (dir %s)", i+1, ui.Sanitize(sc.Path))
				if prepare {
					s.failSource(label, sc, err, nil)
				} else {
					s.failed = append(s.failed, sourceFailure{label: label, err: err})
					s.warn("%s is unavailable: %s. Its profiles are not available in this run", label, ui.SanitizeLine(err.Error()))
				}
				continue
			}
			if sameDir(p, personal, s.cc.GOOS) {
				continue
			}
			src := s.orgDirSource(i, p)
			if prepare {
				label := fmt.Sprintf("source %d (dir %s)", i+1, ui.Sanitize(p))
				if dirMissing(p) {
					// An org config above a missing profiles folder still
					// declares its protected controls, so that source stays.
					if _, found, oerr := orgConfigOf(src); oerr == nil && !found {
						s.failSource(label, sc, errNoSourceDir, nil)
						continue
					}
					s.warn("%s has no profiles: %s", label, errNoSourceDir)
				}
				s.addShared(label, sc, src)
			} else {
				s.sources = append(s.sources, src)
			}
		case config.SourceGit:
			if !prepare {
				continue
			}
			label := fmt.Sprintf("source %d (git %s)", i+1, ui.Sanitize(sc.URL))
			g, err := s.prepareGit(ctx, newGit, sc)
			if err != nil {
				if cerr := sourcesInterrupted(ctx); cerr != nil {
					return cerr
				}
				if errors.Is(err, orgconfig.ErrInvalid) && s.check == nil {
					return fmt.Errorf("%s: %w", label, err)
				}
				s.failSource(label, sc, err, nil)
				continue
			}
			if s.addShared(label, sc, g) {
				s.gitIDs[g.ID()] = true
				s.gitConf[g.ID()] = sc
				s.gitReads = append(s.gitReads, gitRead{src: g, sc: sc, number: i + 1})
			}
		case config.SourcePlugin:
			s.hasPluginSource = true
			if !prepare {
				continue
			}
			label := fmt.Sprintf("source %d (plugin %s)", i+1, ui.Sanitize(sc.Plugin))
			ps, err := pluginsource.New(pluginsource.Options{
				Plugin: sc.Plugin, Path: sc.Path, Installed: s.listInstalledFor,
				MarketplaceSource: s.marketplaceSourceFor, ExpectedMarketplace: sc.Marketplace,
			})
			if err != nil {
				s.failSource(label, sc, err, nil)
				continue
			}
			// The plugin that carries the profiles is protected even when it
			// cannot be read this time.
			s.protectedPlugins = append(s.protectedPlugins, ps.ProtectedPluginIDs()...)
			if err := ps.Prepare(ctx); err != nil {
				if cerr := sourcesInterrupted(ctx); cerr != nil {
					return cerr
				}
				if errors.Is(err, orgconfig.ErrInvalid) && s.check == nil {
					return fmt.Errorf("%s: %w", label, err)
				}
				s.failSource(label, sc, err, nil)
				continue
			}
			s.addShared(label, sc, ps)
		default:
			return fmt.Errorf("source %d: unknown type %q", i+1, sc.Type)
		}
	}
	s.proj = detectProject(s.cfg, s.cwd, s.cc.GOOS)
	if s.proj.Allowed {
		s.sources = append(s.sources, profile.DirSource(profile.KindProject, filepath.Join(s.proj.Root, trust.ProjectFolder, "profiles")))
	}
	if !prepare {
		return nil
	}
	if err := sourcesInterrupted(ctx); err != nil {
		return err
	}
	return s.collectProtected()
}

// sourcesInterrupted returns an error when the user interrupted the command
// while it read the sources. A source that is not ready then is not
// "unavailable", and a warning about its protection would be wrong.
func sourcesInterrupted(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("reading the profile sources: %w", err)
	}
	return nil
}

var errNoSourceDir = errors.New("the folder does not exist")

// dirMissing reports whether nothing exists at p.
func dirMissing(p string) bool {
	_, err := os.Stat(p)
	return errors.Is(err, fs.ErrNotExist)
}

// warnDirSource warns when the profiles of a dir source that is being added
// cannot be used now. The source is still valid: the folder or the variable
// may exist later. n is the number of the source.
func warnDirSource(cc *clicore.Context, n int, src config.SourceConfig) {
	if src.Type != config.SourceDir {
		return
	}
	p, err := src.ResolvedPath()
	if err == nil && dirMissing(p) {
		err = fmt.Errorf("%w: %s", errNoSourceDir, p)
	}
	if err != nil {
		warnf(cc, "the profiles of source %d are not available now: %s", n, ui.SanitizeLine(err.Error()))
	}
}

// failSource records that a shared source cannot be used in this run and
// says so. Its profiles are unavailable; every other source, and the personal
// profiles, are unaffected. Protection never fails open for what is known: a
// source that was trusted before keeps its last known protected plugins and
// MCP servers (from the trust lockfile) enforced for every profile, and so does
// a git source that was read before (from the protection record). Only a source
// of which nothing is known is simply left out. src is not nil when the source
// was prepared.
func (s *session) failSource(label string, sc config.SourceConfig, err error, src profile.Source) {
	s.failed = append(s.failed, sourceFailure{label: label, err: err})
	plugins, mcp := s.lastKnownProtected()
	// A source that was prepared and verified but cannot be used (for example
	// its profiles folder is refused) still has a verified org config: its
	// protect lists are enforced from it, whatever the lockfile says.
	if src != nil {
		if oc, found, oerr := orgConfigOf(src); oerr == nil && found {
			plugins = append(plugins, oc.Protect.Plugins...)
			mcp = append(mcp, oc.Protect.MCP...)
		}
	}
	was, known := s.remembered(sc)
	const enforced = "The protected plugins and MCP servers recorded for the trusted sources are still enforced"
	msg := "No protection applies for this source: nothing is known about the plugins and MCP servers it protects. A profile may mask a plugin or MCP server that it protects"
	switch {
	case was.Protects():
		msg = fmt.Sprintf("What it protected when ccshelf last read it (commit %s) is still enforced: %s", shortSHA(was.Commit), ui.SanitizeLine(protectedNames(was.Plugins, was.MCP)))
		if len(plugins)+len(mcp) > 0 {
			msg += ". " + enforced
		}
		plugins, mcp = append(plugins, was.Plugins...), append(mcp, was.MCP...)
	case len(plugins)+len(mcp) > 0:
		msg = enforced
	case known:
		msg = fmt.Sprintf("It protected nothing when ccshelf last read it (commit %s). It may protect something now, and ccshelf cannot tell", shortSHA(was.Commit))
	}
	s.assumedPlugins = append(s.assumedPlugins, plugins...)
	s.assumedMCP = append(s.assumedMCP, mcp...)
	s.warn("%s is unavailable: %s. Its profiles are not available in this run. %s", label, ui.SanitizeLine(err.Error()), msg)
}

// warn prints a warning and keeps it for the structured warnings of run.
func (s *session) warn(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	s.warnings = append(s.warnings, msg)
	warnf(s.cc, "%s", msg)
}

// lastKnownProtected returns the protected plugins and MCP labels pinned in
// all the trust lockfile entries. A source that only declares [protect] never
// appears in the sources of an entry (it has no profile of its own), so the
// entries cannot be matched to the unavailable source; the union of all of
// them is enforced instead. Every entry pins the protected controls of its
// whole closure, so this may protect more than the failed source declared,
// which is the safe direction.
func (s *session) lastKnownProtected() (plugins, mcp []string) {
	for _, e := range s.lockEntries() {
		for _, it := range e.Items {
			switch it.Kind {
			case itemProtectPlugin:
				plugins = append(plugins, it.Name)
			case itemProtectMCP:
				mcp = append(mcp, it.Name)
			}
		}
	}
	return plugins, mcp
}

// failedSummary describes the unavailable sources for an error message.
func (s *session) failedSummary() string {
	parts := make([]string, 0, len(s.failed))
	for _, f := range s.failed {
		parts = append(parts, fmt.Sprintf("%s is unavailable: %s", f.label, ui.SanitizeLine(f.err.Error())))
	}
	return strings.Join(parts, ", and ")
}

// addShared adds a prepared shared source, after checking that its profiles
// can be listed; a source that cannot is reported like any other failure. It
// reports whether the source was added.
func (s *session) addShared(label string, sc config.SourceConfig, src profile.Source) bool {
	if _, err := src.Names(); err != nil {
		s.failSource(label, sc, err, src)
		return false
	}
	s.sources = append(s.sources, src)
	return true
}

// prepareGit builds and prepares one git source. When the trust lockfile
// already pins the commit of its tag and a verified checkout of it is cached,
// the source is prepared from the cache without contacting the remote: what
// runs is exactly what was trusted, and an unreachable remote does not matter.
// The tag is re-resolved on the remote only for the commands that review
// (trust, ls --refresh), for a ref that is not a tag or SHA pin
// (trust.require_pin = false), and when nothing usable is cached.
func (s *session) prepareGit(ctx context.Context, newGit GitFactory, sc config.SourceConfig) (PreparedSource, error) {
	if s.check != nil {
		return s.prepareGitOffline(ctx, newGit, sc)
	}
	g, err := newGit(gitOptions(sc, s.cfg.Trust.RequirePin))
	if err != nil {
		return nil, err
	}
	var perr error
	if commit := s.lockedCommit(sc); commit != "" {
		if cp, ok := g.(cachedPreparer); ok && cp.PrepareCached(ctx, commit) == nil {
			return g, nil
		}
		if ap, ok := g.(commitPreparer); ok && sc.Branch != "" {
			// A branch source never moves to the head on its own: fetch
			// exactly the trusted commit. A failure is the failure of this
			// source, not a reason to resolve the head.
			if perr = ap.PrepareAt(ctx, commit); perr == nil {
				return g, nil
			}
		}
		// Otherwise (a tag): Prepare fetches again, or reports the problem
		// with the folder to delete.
	}
	err = perr
	if perr == nil {
		err = g.Prepare(ctx)
	}
	if err == nil {
		if sc.Branch != "" {
			// The head was just read from the remote: this counts as a check.
			s.branchFresh[branchLocator(sc)] = true
			s.recordBranchCheck(sc)
		}
		return g, nil
	}
	if ctx.Err() != nil || errors.Is(err, orgconfig.ErrInvalid) || s.refresh || (s.refreshBranches && sc.Branch != "") {
		// After Ctrl+C nothing else is tried. A broken org config is fatal, and a review (trust, ls --refresh)
		// wants the current state of the remote, never an older checkout.
		return nil, err
	}
	if s.prepareNewestCached(ctx, g, sc, err) {
		return g, nil
	}
	return nil, err
}

// prepareNewestCached is the offline fallback for a source whose remote cannot
// be used and for which nothing usable is pinned: it prepares the newest
// cached checkout of the repository that passes the verification of the
// gitsource package, so that the protected plugins and MCP servers of the org
// stay enforced and its profiles stay available. What runs is still checked
// against the trust lockfile like any closure. It reports whether a checkout
// was used, and says so (the checkout may be older than the tag).
func (s *session) prepareNewestCached(ctx context.Context, g PreparedSource, sc config.SourceConfig, cause error) bool {
	cl, ok := g.(cachedLister)
	cp, ok2 := g.(cachedPreparer)
	if !ok || !ok2 {
		return false
	}
	commits, err := cl.CachedCommits()
	if err != nil {
		return false
	}
	for _, c := range commits {
		if cp.PrepareCached(ctx, c) == nil {
			s.markUnconfirmed(g)
			s.warn("git %s is unreachable (%s), so ccshelf uses the newest verified cached checkout (commit %s), which may be older than %s",
				ui.Sanitize(sc.URL), ui.SanitizeLine(cause.Error()), shortSHA(c), ui.Sanitize(pinLabel(sc)))
			return true
		}
	}
	return false
}

// markUnconfirmed notes that the commit of src was not read from its ref.
func (s *session) markUnconfirmed(src profile.Source) {
	if s.unconfirmed == nil {
		s.unconfirmed = map[string]bool{}
	}
	s.unconfirmed[src.ID()] = true
}

// usesUnconfirmed reports whether r has content of such a source.
func (s *session) usesUnconfirmed(r *profile.Resolved) bool {
	return slices.ContainsFunc(r.Chain, func(f *profile.File) bool {
		return f.Source != nil && s.unconfirmed[f.Source.ID()]
	})
}

// gitOptions builds the options of the git source for sc.
func gitOptions(sc config.SourceConfig, requirePin bool) gitsource.Options {
	return gitsource.Options{URL: sc.URL, Ref: sc.Ref, Branch: sc.Branch, Subpath: sc.Path, RequirePin: requirePin}
}

// pinLabel names what a git source follows, for messages: the ref, or
// "branch <name>".
func pinLabel(sc config.SourceConfig) string {
	if sc.Branch != "" {
		return "branch " + sc.Branch
	}
	return sc.Ref
}

func shortSHA(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}

// lockedCommit returns the commit that the trust lockfile recorded for the tag
// of sc, or "" when the cache must not be used for it: after --refresh, when
// refs may move (require_pin is off), when the ref is a commit SHA already,
// or when nothing is recorded. When several records differ (a tag that moved
// between two acceptances) the most recent one wins; a profile accepted
// against the other commit then needs a new review, as it should.
func (s *session) lockedCommit(sc config.SourceConfig) string {
	if sc.Branch != "" {
		// A branch source stays on the commit the user trusted, whatever
		// require_pin says: the branch is explicit, and a new head is only
		// looked at by the periodic check or on request (D-55).
		if s.refresh || s.refreshBranches {
			return ""
		}
		if c := s.pinned[branchLocator(sc)]; c != "" {
			return c
		}
		if c := s.lockedCommits(sc); len(c) > 0 {
			return c[0]
		}
		return ""
	}
	if s.refresh || !s.cfg.Trust.RequirePin || names.FullSHA.MatchString(strings.ToLower(sc.Ref)) {
		return ""
	}
	if c := s.lockedCommits(sc); len(c) > 0 {
		return c[0]
	}
	return ""
}

// lockedCommits lists every commit the trust lockfile recorded for the tag of
// a git source, the most recent acceptance first, whatever require_pin and
// --refresh say: it answers "which commits did the user accept", not "which
// commit does a run use".
func (s *session) lockedCommits(sc config.SourceConfig) []string {
	return s.lockedCommitsAt("git:"+sc.URL, sc.TrustRef())
}

// lockedCommitsAt is lockedCommits for a source known by its locator and
// trust ref.
func (s *session) lockedCommitsAt(locator, ref string) []string {
	type rec struct {
		commit string
		at     time.Time
	}
	var found []rec
	for _, e := range s.lockEntries() {
		recs := e.Sources
		if len(recs) == 0 {
			recs = []trust.SourceRecord{{Source: e.Source, Ref: e.Ref, Commit: e.Commit}}
		}
		for _, r := range recs {
			if r.Source == locator && r.Ref == ref && names.FullSHA.MatchString(r.Commit) {
				found = append(found, rec{r.Commit, e.AcceptedAt})
			}
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].at.After(found[j].at) })
	var out []string
	seen := map[string]bool{}
	for _, f := range found {
		if !seen[f.commit] {
			seen[f.commit] = true
			out = append(out, f.commit)
		}
	}
	return out
}

// lockEntries returns the trust lockfile entries (none when it cannot be read:
// the trust check reports that problem itself).
func (s *session) lockEntries() []trust.Entry {
	if !s.lockLoaded {
		s.lock, s.lockErr = s.readLock()
		s.lockLoaded = true
	}
	return s.lock
}

func (s *session) readLock() ([]trust.Entry, error) {
	p, err := config.LockfilePath()
	if err != nil {
		return nil, err
	}
	st, err := trust.Open(p)
	if err != nil {
		return nil, err
	}
	return st.List(), nil
}

// orgDirSource builds the source of a configured directory. When the folder is
// the profiles folder of an org data repository, the org config
// (ccshelf.toml) found in the repository root says where the MCP registry is
// (profiles.mcp_registry), as it does for the lint; the profiles folder is the
// one the user configured, and a disagreement with profiles.dir is reported.
func (s *session) orgDirSource(i int, p string) profile.Source {
	def := profile.DirSource(profile.KindOrg, p)
	root := filepath.Dir(p)
	for level := 0; level < 3; level++ {
		cfg, found, err := orgconfig.Find(root)
		if err == nil && found {
			rel, rerr := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			switch {
			case rerr == nil && rel == path.Clean(cfg.Profiles.Dir):
				return profile.DirSourceAt(profile.KindOrg, root, profile.Layout{Profiles: cfg.Profiles.Dir, Registry: cfg.Profiles.MCPRegistry})
			case level == 0 && filepath.Base(p) == "profiles":
				warnf(s.cc, "source %d: the org config in %s says profiles.dir = %q, but this source uses the folder %q. ccshelf uses the folder from the configuration",
					i+1, ui.Sanitize(root), cfg.Profiles.Dir, rel)
				return profile.DirSourceAt(profile.KindOrg, root, profile.Layout{Profiles: "profiles", Registry: cfg.Profiles.MCPRegistry})
			}
		}
		parent := filepath.Dir(root)
		if parent == root {
			break
		}
		root = parent
	}
	return def
}

// listInstalledFor lists installed plugins for the plugin source (never
// cached: a source needs the live answer).
func (s *session) listInstalledFor(ctx context.Context) ([]claude.Plugin, error) {
	if s.check != nil {
		return s.check.listInstalled(ctx, s)
	}
	bin, err := s.locate()
	if err != nil {
		return nil, err
	}
	return claude.ListInstalled(ctx, bin, s.cwd, s.env)
}

// marketplaceSourceFor returns the real source the named marketplace was added
// from (its canonical, kind-tagged identity, see claude.Marketplace.Identity),
// by asking the read-only `claude plugin marketplace list --json`. The answer
// is never cached and any unknown shape is an error (SR2: the plugin source is
// bound to where its marketplace really comes from). The command runs from the
// cache directory, not the project: a project's extraKnownMarketplaces must
// not be able to add or shadow the org marketplace (SR3).
func (s *session) marketplaceSourceFor(ctx context.Context, name string) (string, error) {
	if s.check != nil {
		list, err := s.check.listMarketplaces(ctx, s)
		if err != nil {
			return "", err
		}
		return claude.MarketplaceIdentity(list, name)
	}
	bin, err := s.locate()
	if err != nil {
		return "", err
	}
	dir, err := cache.Dir()
	if err != nil {
		return "", fmt.Errorf("finding a neutral directory to list marketplaces from: %w", err)
	}
	list, err := claude.ListMarketplaces(ctx, bin, dir, s.env)
	if err != nil {
		return "", err
	}
	return claude.MarketplaceIdentity(list, name)
}

// orgConfigOf returns the org config of a shared source and whether the source
// has one. Sources that read it themselves (git, plugin) answer from the
// verified tree; for the others it is read from the root of the source, which
// is confined to that root.
func orgConfigOf(src profile.Source) (cfg *orgconfig.Config, found bool, err error) {
	if oc, ok := src.(orgConfigSource); ok {
		if cfg, found = oc.OrgConfig(); cfg != nil {
			return cfg, found, nil
		}
	}
	if src.Root() == "" {
		return orgconfig.Default(), false, nil
	}
	return orgconfig.Find(src.Root())
}

// collectProtected reads the protected plugins and MCP labels (SR3) declared
// by the org config of every shared source. A broken org config is an error
// that stops the command: guessing what it meant could mask a protected
// control. A git source whose repository has no ccshelf.toml gets a warning,
// so that a repository that forgot the file is not mistaken for one that
// protects nothing; an empty ccshelf.toml is the way to say so.
func (s *session) collectProtected() error {
	for _, src := range s.sources {
		if src.Kind() != profile.KindOrg || src.Root() == "" {
			continue
		}
		oc, found, err := orgConfigOf(src)
		if err != nil {
			if s.check != nil {
				s.failed = append(s.failed, sourceFailure{label: "org config of source " + ui.Sanitize(profile.PortableSourceID(src)), err: err})
				continue
			}
			return fmt.Errorf("org config of source %s: %w", ui.Sanitize(profile.PortableSourceID(src)), err)
		}
		if !found && s.gitIDs[src.ID()] {
			warnf(s.cc, "source %s has no %s, so it declares no protected plugins or MCP servers (add a %s, which may be empty, to the repository to say so)",
				ui.Sanitize(profile.PortableSourceID(src)), orgconfig.FileName, orgconfig.FileName)
		}
		s.protectedPlugins = append(s.protectedPlugins, oc.Protect.Plugins...)
		s.protectedMCP = append(s.protectedMCP, oc.Protect.MCP...)
	}
	// What the closure pins is what is declared now. The last-known lists only
	// guard the settings.
	s.pinPlugins = uniqSorted(s.protectedPlugins)
	s.pinMCP = uniqSorted(s.protectedMCP)
	s.compareWithRecord()
	s.guardProtected()
	return nil
}

// Closure item kinds for the protected controls (SR3). The protect lists live in
// each org source's ccshelf.toml, outside the profile files, so they are pinned
// here: an edit of a list (a plugin or MCP server dropped from protection)
// changes the closure hash and needs a review like any other risky change.
const (
	itemProtectPlugin = trust.ItemProtectPlugin
	itemProtectMCP    = trust.ItemProtectMCP
)

// pinProtected adds the protected plugins and MCP labels to the closure of r
// and recomputes its hash. The trust check, the accept command and the run
// pipeline all resolve through session.resolve, so they agree on one hash.
// A closure without any protected control is left as Resolve built it.
func (s *session) pinProtected(r *profile.Resolved) {
	if len(s.pinPlugins) == 0 && len(s.pinMCP) == 0 {
		return
	}
	items := append([]profile.ClosureItem(nil), r.Closure.Items...)
	add := func(kind string, names []string) {
		for _, n := range names {
			items = append(items, profile.ClosureItem{Kind: kind, Name: n, Digest: profile.DigestBytes([]byte(kind + "\x00" + n)), Risky: true})
		}
	}
	add(itemProtectPlugin, s.pinPlugins)
	add(itemProtectMCP, s.pinMCP)
	profile.SortItems(items)
	r.Closure = profile.Closure{Hash: profile.HashItems(items), Items: items}
}

func uniqSorted(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	m := map[string]bool{}
	for _, x := range in {
		m[x] = true
	}
	out := make([]string, 0, len(m))
	for x := range m {
		out = append(out, x)
	}
	sort.Strings(out)
	return out
}

// resolve resolves a profile across the sources and maps the failures to exit
// codes: not found is a usage error (2), an untrusted project is a trust error
// (4), the rest are failures (1).
func (s *session) resolve(name string) (*profile.Resolved, error) {
	r, err := profile.Resolve(name, s.sources, profile.ResolveOptions{AllowProject: s.proj.Allowed})
	if err == nil {
		s.pinProtected(r)
		// Deprecated plugins are a warning only. r.Closure is already computed,
		// so the trust hash does not depend on what the catalog says today.
		r.Warnings = append(r.Warnings, s.deprecationWarnings(r)...)
		return r, nil
	}
	switch {
	case errors.Is(err, profile.ErrNotFound) && len(s.failed) > 0:
		// The profile may be in a source that could not be loaded.
		return nil, ui.Failure(withHint(fmt.Errorf("%w, and %s", err, s.failedSummary()),
			"fix the source, or run again when it is reachable. Profiles of the other sources are not affected"))
	case errors.Is(err, profile.ErrNotFound):
		hint := "ccshelf ls lists the available profiles"
		if s.proj.Present && !s.proj.Allowed {
			hint += ". This directory has a .ccshelf folder that is not loaded: " + s.proj.Reason
		}
		return nil, ui.Usage(withHint(err, "%s", hint))
	case errors.Is(err, profile.ErrProjectNotTrusted):
		return nil, ui.TrustRequired(withHint(err, "review the folder, then run: ccshelf trust --project"))
	}
	return nil, ui.Failure(hintMCP(err))
}

// hintMCP adds to the error for an unknown MCP server of a personal profile the
// file that must define the server, and an example. It returns any other error
// unchanged.
func hintMCP(err error) error {
	var u *profile.UnknownMCPServerError
	if !errors.As(err, &u) || u.Source.Kind() != profile.KindPersonal || u.RegistryFile() == "" {
		return err
	}
	path := u.RegistryFile()
	key := u.Server
	if strings.Contains(key, ".") {
		key = strconv.Quote(key)
	}
	const own = ". ccshelf does not read the MCP servers that you added to Claude Code"
	if _, serr := os.Lstat(path); errors.Is(serr, fs.ErrNotExist) {
		return withHint(err, `create %s with a line like this for a command: servers.%s = { command = "npx", args = ["-y", "example-mcp-server"] }. Or like this for a URL: servers.%s = { type = "http", url = "https://mcp.example.com/mcp" }`+own, path, key, key)
	}
	return withHint(err, `add a table [servers.%s] to %s. For a command, it needs command = "npx" and args = ["-y", "example-mcp-server"]. For a URL, it needs type = "http" and url = "https://mcp.example.com/mcp"`+own, key, path)
}

// sourceLabel maps a source id to a machine-independent label.
func (s *session) sourceLabels() map[string]string {
	m := map[string]string{}
	for _, src := range s.sources {
		m[src.ID()] = profile.PortableSourceID(src)
	}
	return m
}

// sourceTracks describes a source that follows a branch, for example
// "branch main @ 1a2b3c4", and returns "" for every other source.
func sourceTracks(src profile.Source) string {
	if bs, ok := src.(branchSource); ok && bs.Branch() != "" {
		return branchLabel(bs.Branch(), bs.Commit())
	}
	return ""
}

// pruneStamp is the cache file whose content is the time of the last pruning.
var pruneStamp = "prune-" + strings.Repeat("0", 32) + ".stamp"

// pruneInterval is how often the cache is pruned at most.
const pruneInterval = 24 * time.Hour

// pruneCache removes cache files and git checkouts that have not been used
// for cache.DefaultMaxAge, at most once a day (a stamp file records the last
// time). The checkouts that the trust lockfile pins are kept whatever their
// age: they are what a run without network uses. It is best effort and never
// fails a run.
func (s *session) pruneCache() {
	dir, err := cache.Dir()
	if err != nil {
		return
	}
	now := time.Now()
	if s.cc.Now != nil {
		now = s.cc.Now()
	}
	if b, err := cache.ReadFile(dir, pruneStamp); err == nil {
		if last, perr := time.Parse(time.RFC3339, string(b)); perr == nil && now.Sub(last) < pruneInterval && !last.After(now) {
			return
		}
	}
	// Stamp first: a pruning that is interrupted must not repeat on every run.
	if err := cache.WriteReplace(dir, pruneStamp, []byte(now.UTC().Format(time.RFC3339))); err != nil {
		return
	}
	pinned := map[string]bool{}
	base := filepath.Join(dir, "git")
	entries := s.lockEntries()
	if s.lockErr != nil {
		// What the lockfile pins is unknown, so the checkouts that a run
		// without network needs must not be pruned: only the other cache files.
		s.pruneCacheFiles(dir, base)
		return
	}
	for _, e := range entries {
		for _, r := range e.Sources {
			if url, ok := strings.CutPrefix(r.Source, "git:"); ok && names.FullSHA.MatchString(r.Commit) {
				pinned[filepath.Clean(gitsource.CheckoutDir(base, url, r.Commit))] = true
			}
		}
		if url, ok := strings.CutPrefix(e.Source, "git:"); ok && names.FullSHA.MatchString(e.Commit) {
			pinned[filepath.Clean(gitsource.CheckoutDir(base, url, e.Commit))] = true
		}
	}
	_, _ = cache.PruneDir(dir, cache.DefaultMaxAge, func(p string) bool { return pinned[filepath.Clean(p)] })
}

// pruneCacheFiles prunes the cache without touching the git folder.
func (s *session) pruneCacheFiles(dir, gitDir string) {
	keep := filepath.Clean(gitDir)
	_, _ = cache.PruneDir(dir, cache.DefaultMaxAge, func(p string) bool {
		p = filepath.Clean(p)
		return p == keep || strings.HasPrefix(p, keep+string(filepath.Separator))
	})
}
