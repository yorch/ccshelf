package launcher

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/yorch/ccshelf/internal/cache"
	"github.com/yorch/ccshelf/internal/claude"
	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/doctor"
	"github.com/yorch/ccshelf/internal/names"
	"github.com/yorch/ccshelf/internal/orgconfig"
	"github.com/yorch/ccshelf/internal/policy"
	"github.com/yorch/ccshelf/internal/profile"
	"github.com/yorch/ccshelf/internal/profile/gitsource"
	"github.com/yorch/ccshelf/internal/trust"
	"github.com/yorch/ccshelf/internal/ui"
	upd "github.com/yorch/ccshelf/internal/update"
	"github.com/yorch/ccshelf/internal/version"
)

// This file holds the setup check of "ccshelf doctor". It builds the same
// session as a run, but read only: git sources come from the cache, nothing is
// written, no trust is recorded and nothing is printed. A problem that stops a
// run becomes a finding, and the check goes on.

// Time limits of the setup check, for one call of claude and for one git
// source. Tests lower them.
var (
	setupClaudeTimeout = 20 * time.Second
	setupSourceTimeout = 30 * time.Second
)

// setupCheck holds the answers of claude for one setup check, by account, so
// that each question is asked once. It keeps failures too.
type setupCheck struct {
	installed map[string]answer[[]claude.Plugin]
	markets   map[string]answer[[]claude.Marketplace]
	// silent is set when claude did not answer in time. It is not asked again.
	silent error
}

type answer[T any] struct {
	val T
	err error
}

// accountKey identifies the account of a child environment.
func accountKey(env []string) string {
	key := ""
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, config.EnvConfigDir+"="); ok {
			key = v
		}
	}
	return key
}

// ask runs one question to claude with the time limit, once per account.
func ask[T any](ctx context.Context, c *setupCheck, s *session, memo map[string]answer[T], f func(ctx context.Context, bin string) (T, error)) (T, error) {
	key := accountKey(s.env)
	if a, ok := memo[key]; ok {
		return a.val, a.err
	}
	var a answer[T]
	bin, err := s.locate()
	switch {
	case err != nil:
		a.err = err
	case c.silent != nil:
		a.err = c.silent
	default:
		cctx, cancel := context.WithTimeout(ctx, setupClaudeTimeout)
		a.val, a.err = f(cctx, bin)
		cancel()
		if errors.Is(a.err, context.DeadlineExceeded) {
			c.silent = a.err
		}
	}
	memo[key] = a
	return a.val, a.err
}

func (c *setupCheck) listInstalled(ctx context.Context, s *session) ([]claude.Plugin, error) {
	return ask(ctx, c, s, c.installed, func(ctx context.Context, bin string) ([]claude.Plugin, error) {
		return claude.ListInstalled(ctx, bin, s.cwd, s.env)
	})
}

// listMarketplaces runs outside the project, because a project must not add or
// shadow a marketplace (SR3).
func (c *setupCheck) listMarketplaces(ctx context.Context, s *session) ([]claude.Marketplace, error) {
	return ask(ctx, c, s, c.markets, func(ctx context.Context, bin string) ([]claude.Marketplace, error) {
		dir, err := neutralDir()
		if err != nil {
			return nil, err
		}
		return claude.ListMarketplaces(ctx, bin, dir, s.env)
	})
}

// neutralDir is the cache directory, or its nearest parent that exists. The
// setup check creates no directory.
func neutralDir() (string, error) {
	dir, err := cache.Path()
	if err != nil {
		return "", err
	}
	for {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("no directory outside the project was found to run claude in")
		}
		dir = parent
	}
}

// prepareGitOffline is prepareGit for the setup check. It uses the commit that
// a run would use when the cache holds it. With no trusted commit, it uses the
// newest cached one. It never contacts the remote and changes nothing.
func (s *session) prepareGitOffline(ctx context.Context, newGit GitFactory, sc config.SourceConfig) (PreparedSource, error) {
	opts := gitOptions(sc, s.cfg.Trust.RequirePin)
	opts.ReadOnly, opts.Timeout = true, setupSourceTimeout
	g, err := newGit(opts)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, setupSourceTimeout)
	defer cancel()
	cp, ok := g.(cachedPreparer)
	if !ok {
		return nil, gitsource.ErrNotCached
	}
	want := s.lockedCommit(sc)
	if want == "" && names.FullSHA.MatchString(strings.ToLower(sc.Ref)) {
		want = strings.ToLower(sc.Ref)
	}
	if want != "" {
		if err := cp.PrepareCached(ctx, want); err != nil {
			return nil, err
		}
		return g, nil
	}
	err = gitsource.ErrNotCached
	if cl, ok := g.(cachedLister); ok {
		commits, lerr := cl.CachedCommits()
		if lerr != nil {
			return nil, lerr
		}
		for _, c := range commits {
			if err = cp.PrepareCached(ctx, c); err == nil {
				s.markUnconfirmed(g)
				return g, nil
			}
			if ctx.Err() != nil {
				break
			}
		}
	}
	return nil, err
}

// setupRun is one setup check.
type setupRun struct {
	l     *launcher
	cc    *clicore.Context // prints nothing
	cfg   *config.Config
	rep   *doctor.SetupReport
	check *setupCheck
	// base has the account choice of a run whose profile selects no account.
	base *session
	// pinned memoizes the sessions for the profiles that trust an older commit
	// of a branch than the newest trusted one.
	pinned map[string]*session
	data   *clicore.SetupData
	// missing collects the marketplaces that are not added, by account and name.
	missing map[string]*missingMarket
	// failedLists has the accounts whose list failure is already reported.
	failedLists map[string]bool
	// skillsSeen has the skill messages that are already reported, by account.
	skillsSeen map[string]bool
}

type missingMarket struct {
	name, url               string
	plugins, profiles, near []string
}

// SetupProvider returns the launcher's implementation of clicore.SetupProvider.
// It uses opt.Policy and opt.NewGit.
func SetupProvider(opt Options) clicore.SetupProvider {
	l := &launcher{opt: opt}
	return l.checkSetup
}

func (l *launcher) checkSetup(ctx context.Context, cc *clicore.Context) (*clicore.SetupData, error) {
	env := *cc.Env
	env.Streams.Out, env.Streams.Err = io.Discard, io.Discard
	quiet := *cc
	quiet.Env = &env
	u := &setupRun{
		l: l, cc: &quiet, rep: &doctor.SetupReport{},
		check:  &setupCheck{installed: map[string]answer[[]claude.Plugin]{}, markets: map[string]answer[[]claude.Marketplace]{}},
		pinned: map[string]*session{}, missing: map[string]*missingMarket{}, failedLists: map[string]bool{}, skillsSeen: map[string]bool{},
	}
	u.data = &clicore.SetupData{Report: u.rep}

	cfg, path, cfgErr := loadConfig(u.cc)
	u.cfg = cfg
	if cfgErr != nil {
		u.cfg = config.Default()
	}
	choice, extra, err := u.cc.AccountEnv(u.cfg, "")
	if err != nil && cfgErr == nil {
		return nil, err // --account names an unknown account
	}
	cwd, err := u.cc.Getwd()
	if err != nil {
		return nil, fmt.Errorf("working directory: %w", err)
	}
	u.base = u.session(cwd, choice, u.cc.AccountEnviron(choice, extra), nil)

	u.claude(ctx)
	u.config(path, cfgErr)
	if cfgErr != nil {
		const why = "not checked, because the configuration is not valid"
		for _, x := range [][2]string{
			{doctor.AreaAccounts, doctor.SetupAccountDir},
			{doctor.AreaSources, doctor.SetupSourceFailed},
			{doctor.AreaProfiles, doctor.SetupProfileInvalid},
			{doctor.AreaPlugins, doctor.SetupNotInstalled},
		} {
			u.rep.SetArea(x[0], why, true)
			u.rep.Skip(x[1], why)
		}
		u.policy(ctx)
		u.update()
		return u.data, ctx.Err()
	}
	u.accounts()
	// The errors that stop a run are kept in the session. What remains is an
	// environment without a home directory.
	if err := u.base.buildSources(ctx, true); err != nil {
		return nil, err
	}
	u.sources()
	u.policy(ctx)
	u.profiles(ctx)
	u.plugins()
	u.update()
	// The policy needs the profiles, but the summary keeps the order of a run.
	order := []string{doctor.AreaClaude, doctor.AreaConfig, doctor.AreaAccounts, doctor.AreaSources, doctor.AreaProfiles, doctor.AreaPlugins, doctor.AreaPolicy, doctor.AreaUpdate}
	sort.SliceStable(u.rep.Areas, func(i, j int) bool {
		return slices.Index(order, u.rep.Areas[i].Name) < slices.Index(order, u.rep.Areas[j].Name)
	})
	return u.data, ctx.Err()
}

func (u *setupRun) session(cwd string, choice config.AccountChoice, env []string, pins map[string]string) *session {
	return &session{
		l: u.l, cc: u.cc, cfg: u.cfg, choice: choice, env: env, cwd: cwd, pinned: pins, check: u.check,
		gitIDs: map[string]bool{}, gitConf: map[string]config.SourceConfig{}, branchFresh: map[string]bool{},
	}
}

func (u *setupRun) add(code, profileName, message, hint string) {
	u.rep.Add(doctor.Finding{Code: code, Profile: profileName, Message: message, Hint: hint})
}

// run renders "run: ccshelf ...".
func (u *setupRun) run(args ...string) string { return "run: " + commandLine(u.cc, args...) }

func (u *setupRun) claude(ctx context.Context) {
	bin, err := u.base.locate()
	if err != nil {
		hint := "install Claude Code. If it is installed, set claude.path with: " + commandLine(u.cc, "config", "edit")
		if errors.Is(err, claude.ErrShimOnly) {
			hint = "set claude.path to the full path of claude.exe with: " + commandLine(u.cc, "config", "edit")
		}
		u.add(doctor.SetupNoClaude, "", err.Error(), hint)
		u.check.silent = err
		u.rep.SetArea(doctor.AreaClaude, "no usable claude", false)
		return
	}
	var v string
	dir, err := neutralDir()
	if err == nil {
		cctx, cancel := context.WithTimeout(ctx, setupClaudeTimeout)
		v, err = claude.Version(cctx, bin, dir, u.base.env)
		cancel()
	}
	if err == nil {
		u.rep.SetArea(doctor.AreaClaude, v+" ("+bin+")", false)
		return
	}
	code := doctor.SetupNoClaude
	switch {
	case errors.Is(err, claude.ErrVersionFormat):
		code = doctor.SetupClaudeVersion
	case errors.Is(err, context.DeadlineExceeded):
		code = doctor.SetupClaudeVersion
		u.check.silent = errors.New("claude did not answer in time")
	}
	line, qerr := ui.Join(shell(u.cc), []string{bin, "--version"})
	if qerr != nil {
		line = "claude --version"
	}
	u.add(code, "", err.Error(), "check that this command works: "+line)
	u.rep.SetArea(doctor.AreaClaude, "version unknown ("+bin+")", false)
}

func (u *setupRun) config(path string, err error) {
	if err != nil {
		hint := u.run("config", "edit")
		var h interface{ Hint() string }
		if errors.As(err, &h) {
			hint = h.Hint()
		}
		u.add(doctor.SetupConfig, "", err.Error(), hint)
		u.rep.SetArea(doctor.AreaConfig, "not valid", false)
		return
	}
	if _, serr := os.Stat(path); serr != nil {
		u.add(doctor.SetupNoConfig, "", "there is no configuration file at "+path+". ccshelf uses the defaults", u.run("init"))
		u.rep.SetArea(doctor.AreaConfig, "no file, ccshelf uses the defaults", false)
		return
	}
	u.rep.SetArea(doctor.AreaConfig, path, false)
}

func (u *setupRun) accounts() {
	list := make([]string, 0, len(u.cfg.Accounts))
	for n := range u.cfg.Accounts {
		list = append(list, n)
	}
	sort.Strings(list)
	for _, n := range list {
		dir := u.cfg.Accounts[n].ConfigDir
		fi, err := os.Stat(dir)
		switch {
		case err == nil && fi.IsDir():
		case err == nil:
			u.add(doctor.SetupAccountDir, "", fmt.Sprintf("account %s: %s is not a directory", n, dir), u.run("config", "edit"))
		case errors.Is(err, os.ErrNotExist):
			u.add(doctor.SetupAccountDir, "", fmt.Sprintf("account %s: the directory %s does not exist", n, dir), u.run("account", "add", n, "--dir", dir))
		default:
			u.add(doctor.SetupAccountDir, "", fmt.Sprintf("account %s: %v", n, err), "correct the permissions of the directory")
		}
	}
	detail := "none configured"
	if len(list) > 0 {
		detail = count(len(list), "account") + " (" + strings.Join(list, ", ") + "), default: "
		if u.cfg.DefaultAccount == "" {
			detail += "none"
		} else {
			detail += u.cfg.DefaultAccount
		}
	}
	switch c := u.base.choice; {
	case c.FromEnv:
		detail += ". This check uses CLAUDE_CONFIG_DIR from the environment"
	case c.Source == "flag":
		detail += ". This check uses " + c.Name + " from --account"
	}
	u.rep.SetArea(doctor.AreaAccounts, detail, false)
}

// failedSource returns the failure of the source with this number, or nil.
func (s *session) failedSource(number int) error {
	for _, f := range s.failed {
		if strings.HasPrefix(f.label, fmt.Sprintf("source %d (", number)) {
			return f.err
		}
	}
	return nil
}

func (u *setupRun) sources() {
	s := u.base
	usable, hasGit := 0, false
	var state branchState
	base, cerr := cache.Path()
	if cerr == nil {
		state = loadBranchState(base, s.now())
	}
	for i, sc := range u.cfg.Sources {
		n := i + 1
		row := doctor.SetupSource{Number: n, Type: sc.Type, Location: sc.Path}
		refresh := u.run("ls", "--refresh")
		hint := u.run("config", "edit")
		switch sc.Type {
		case config.SourceGit:
			hasGit = true
			hint = refresh
			row.Location = sc.URL
			row.Follows = followsOf(sc)
			if at, ok := state.Checks[branchLocator(sc)]; ok && sc.Branch != "" {
				row.CheckedAt = at.UTC().Format(time.RFC3339)
			}
			for _, src := range s.sources {
				if c, ok := s.gitConf[src.ID()]; ok && c == sc {
					if v, ok := src.(interface{ Commit() string }); ok {
						row.Commit, row.Unconfirmed = v.Commit(), s.unconfirmed[src.ID()]
					}
				}
			}
			if row.Commit != "" && cerr == nil {
				// git writes FETCH_HEAD when it fetches the commit, and no later
				// use of the checkout changes it.
				head := filepath.Join(gitsource.CheckoutDir(filepath.Join(base, "git"), sc.URL, row.Commit), ".git", "FETCH_HEAD")
				if fi, err := os.Stat(head); err == nil {
					row.FetchedAt = fi.ModTime().UTC().Format(time.RFC3339)
				}
			}
		case config.SourcePlugin:
			row.Location = sc.Plugin
			hint = "inside Claude Code, run: /plugin install " + sc.Plugin
		}
		err := s.failedSource(n)
		row.State = sourceState(err)
		switch {
		case err == nil:
			usable++
		case errors.Is(err, gitsource.ErrNotCached):
			u.add(doctor.SetupSourceNoCache, "", fmt.Sprintf("source %d (git %s, %s) is not in the cache, so its profiles were not checked", n, sc.URL, row.Follows), u.run("ls"))
		case errors.Is(err, orgconfig.ErrInvalid):
			u.add(doctor.SetupOrgConfig, "", fmt.Sprintf("source %d (%s %s): %v. Every run stops until this file is correct", n, sc.Type, row.Location, err),
				"ask the owner of the source to correct the file, or remove the source with: "+commandLine(u.cc, "config", "source", "rm", fmt.Sprint(n)))
		default:
			u.add(doctor.SetupSourceFailed, "", fmt.Sprintf("source %d (%s %s) is not available: %v", n, sc.Type, row.Location, err), hint)
		}
		u.rep.Sources = append(u.rep.Sources, row)
	}
	for _, f := range s.failed {
		if !strings.HasPrefix(f.label, "source ") {
			u.add(doctor.SetupOrgConfig, "", fmt.Sprintf("%s: %v. Every run stops until this file is correct", f.label, f.err), "correct "+orgconfig.FileName+" of the source")
		}
	}
	// Offline, the check can only look at the cached commit. A run that already
	// read that commit from the ref reports the same names.
	for _, l := range s.lost {
		msg := l.what()
		if s.unconfirmed[l.read.src.ID()] {
			msg += ". The check read the cached commit, which can be another version"
		}
		u.add(doctor.SetupProtectLess, "", msg, "to accept the smaller list, run: "+l.accept(u.cc))
	}
	if s.recordErr != nil {
		u.add(doctor.SetupProtectLess, "", recordProblem(s.recordErr), "")
	}
	detail := "none configured"
	if len(u.cfg.Sources) > 0 {
		detail = fmt.Sprintf("%s, %d usable: ", count(len(u.cfg.Sources), "source"), usable)
		parts := make([]string, 0, len(u.rep.Sources))
		for _, r := range u.rep.Sources {
			parts = append(parts, describeSource(r))
		}
		detail += strings.Join(parts, "; ")
	}
	if hasGit {
		detail += ". Read from the cache. To refresh: " + commandLine(u.cc, "ls", "--refresh")
	}
	u.rep.SetArea(doctor.AreaSources, detail, false)
}

// sourceState names the state of a source for scripts. err is why a run without
// a download cannot use it, or nil.
func sourceState(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, gitsource.ErrNotCached):
		return "not-cached"
	}
	return "unavailable"
}

func followsOf(sc config.SourceConfig) string {
	switch {
	case sc.Branch != "":
		return "branch " + sc.Branch
	case names.FullSHA.MatchString(strings.ToLower(sc.Ref)):
		return "commit " + shortSHA(sc.Ref)
	}
	return "tag " + sc.Ref
}

func describeSource(r doctor.SetupSource) string {
	d := r.Type + " " + r.Location
	if r.Follows != "" {
		d += " " + r.Follows
	}
	if r.Commit != "" && !strings.HasPrefix(r.Follows, "commit ") {
		if r.Unconfirmed {
			d += ", checked with the cached commit " + shortSHA(r.Commit) + ", which can be another version"
		} else {
			d += " @ " + shortSHA(r.Commit)
		}
	}
	day := func(at string) string { return strings.SplitN(at, "T", 2)[0] }
	switch {
	case r.State != "ok":
		d += " (" + r.State + ")"
	case r.CheckedAt != "":
		d += " (checked " + day(r.CheckedAt) + ")"
	case r.FetchedAt != "":
		d += " (fetched " + day(r.FetchedAt) + ")"
	}
	return d
}

func (u *setupRun) policy(ctx context.Context) {
	pol, err := policy.Detect(ctx, u.l.opt.Policy)
	if err != nil {
		u.add(doctor.SetupPolicyNotKnown, "", "reading managed policy: "+err.Error(), "ask the administrator of this machine")
		u.rep.SetArea(doctor.AreaPolicy, "not known", false)
		return
	}
	u.data.Policy = pol
	u.data.Matrix = policy.Evaluate(pol, nil)
	used := 0
	for _, s := range pol.Sources {
		if s.Used {
			used++
		}
	}
	detail := "no managed policy found on this machine"
	if used > 0 || pol.Unreadable {
		detail = "managed policy found"
	}
	u.rep.SetArea(doctor.AreaPolicy, detail+". For the capability matrix, add --policy", false)
}

func (u *setupRun) profiles(ctx context.Context) {
	s := u.base
	s.sources = slices.DeleteFunc(s.sources, func(src profile.Source) bool {
		_, err := src.Names()
		if err != nil {
			u.add(doctor.SetupProfileInvalid, "", fmt.Sprintf("the %s profiles cannot be listed: %v", src.Kind(), err), "correct the folder or its permissions")
		}
		return err != nil
	})
	if s.proj.Present && !s.proj.Allowed {
		hint := ""
		if u.cfg.Trust.TrustProjectProfiles {
			hint = u.run("trust", "--project")
		}
		u.add(doctor.SetupProjectFolder, "", "this directory has a .ccshelf folder that is not loaded: "+s.proj.Reason, hint)
	}
	store, serr := openTrustStore()
	if serr != nil {
		hint := "correct the file"
		if p, err := config.LockfilePath(); err == nil {
			hint = "correct or remove " + p
		}
		u.add(doctor.SetupTrustRecord, "", serr.Error()+". Nothing runs until ccshelf can read the trust records", hint)
	}
	list, err := profile.List(s.sources)
	if err != nil {
		u.add(doctor.SetupProfileInvalid, "", err.Error(), u.run("ls"))
	}
	known := map[string]bool{}
	for _, e := range s.lockEntries() {
		known[e.Profile] = true
	}
	labels := s.sourceLabels()
	var untrusted []string
	states := map[string]int{}
	for _, p := range list {
		if ctx.Err() != nil {
			return
		}
		row := doctor.SetupProfile{Name: p.Name, Kind: p.Kind.String(), Source: labelOr(labels, p.Source), State: "invalid"}
		r, own, rerr := u.resolve(ctx, p)
		switch {
		case errors.Is(rerr, gitsource.ErrNotCached):
			// A run fetches the commit, so the profile is not broken.
			row.State, row.Error = "unknown", rerr.Error()
			u.add(doctor.SetupSourceNoCache, p.Name, fmt.Sprintf("profile %s was not checked: %v", p.Name, rerr), u.run("dry-run", p.Name))
		case rerr != nil:
			row.Error = rerr.Error()
			// A parent can be in a source that is not available now, and the
			// source has its own finding.
			lost := errors.Is(rerr, profile.ErrNotFound) && len(s.failed) > 0
			sev := doctor.Warning
			if (p.Kind == profile.KindPersonal || known[p.Name]) && !lost {
				sev = doctor.Error
			}
			hint := "ask the owner of the source to correct the profile"
			switch {
			case len(p.Conflict) > 0:
				hint = "rename one of the profiles"
			case lost:
				hint = "first correct the source that is not available"
			case p.Kind == profile.KindPersonal:
				hint = u.run("edit", p.Name)
			}
			u.rep.Add(doctor.Finding{
				Code: doctor.SetupProfileInvalid, Severity: sev, Profile: p.Name,
				Message: fmt.Sprintf("profile %s cannot run: %v", p.Name, rerr), Hint: hint,
			})
		default:
			row.State = "unknown"
			if store != nil {
				row.State = u.trustState(store, r, own)
			}
			if row.State == "needs-trust" {
				untrusted = append(untrusted, p.Name)
			}
			row.RunRefused = u.needs(ctx, r, own, row.State == "ready")
		}
		states[row.State]++
		u.rep.Profiles = append(u.rep.Profiles, row)
	}
	if len(untrusted) > 0 {
		one, verb, hint := "", "profiles need", u.run("trust")+" <profile>"
		if len(untrusted) == 1 {
			one, verb, hint = untrusted[0], "profile needs", u.run("trust", untrusted[0])
		}
		u.add(doctor.SetupNeedsTrust, one, fmt.Sprintf("%d %s your review before a run: %s", len(untrusted), verb, strings.Join(untrusted, ", ")), hint)
	}
	detail := "none"
	if len(list) == 0 {
		if len(s.failed) == 0 && err == nil {
			u.add(doctor.SetupNoProfiles, "", "there are no profiles", u.run("new")+" <name>")
		}
	} else {
		detail = count(len(list), "profile")
		sep := ": "
		for _, x := range [][2]string{
			{"ready", "ready"},
			{"needs-trust", "need trust"},
			{"changed", "changed"},
			{"project-untrusted", "in an untrusted project"},
			{"unknown", "with unknown trust"},
			{"invalid", "invalid"},
		} {
			if n := states[x[0]]; n > 0 {
				detail += fmt.Sprintf("%s%d %s", sep, n, x[1])
				sep = ", "
			}
		}
	}
	u.rep.SetArea(doctor.AreaProfiles, detail, false)
}

// resolve resolves a listed profile in the session that a run would use: with
// the commit of a branch that this profile trusted.
func (u *setupRun) resolve(ctx context.Context, p profile.Summary) (*profile.Resolved, *session, error) {
	if len(p.Conflict) > 0 {
		labels := u.base.sourceLabels()
		in := make([]string, 0, len(p.Conflict))
		for _, x := range p.Conflict {
			in = append(in, labelOr(labels, x))
		}
		return nil, nil, fmt.Errorf("the name exists in more than one source: %s", strings.Join(in, ", "))
	}
	r, err := u.base.resolve(p.Name)
	if err != nil {
		return nil, nil, err
	}
	pins := u.base.ownPins(r, p.Name)
	if len(pins) == 0 {
		return r, u.base, nil
	}
	parts := make([]string, 0, len(pins))
	for k, c := range pins {
		parts = append(parts, k+"="+c)
	}
	sort.Strings(parts)
	key := strings.Join(parts, " ")
	own := u.pinned[key]
	if own == nil {
		own = u.session(u.base.cwd, u.base.choice, u.base.env, pins)
		if err := own.buildSources(ctx, true); err != nil {
			return nil, nil, err
		}
		u.pinned[key] = own
	}
	if len(own.failed) > len(u.base.failed) {
		// The older commit is not in the cache. A run fetches it.
		return nil, nil, fmt.Errorf("the commit that you trusted for it is not available: %w", own.failed[len(own.failed)-1].err)
	}
	r, err = own.resolve(p.Name)
	return r, own, err
}

// trustState does the trust check of a run and records nothing.
func (u *setupRun) trustState(store *trust.Store, r *profile.Resolved, s *session) string {
	v := store.CheckWithProject(r, s.proj.Allowed)
	switch {
	case v.State == trust.Trusted:
		return "ready"
	case v.Problem != "":
		u.add(doctor.SetupTrustRecord, r.Name, fmt.Sprintf("profile %s: %v: %s", r.Name, trust.ErrInconsistentClosure, v.Problem), "do not run this profile. This is a bug or a tampered file")
		return "unknown"
	case v.State == trust.ProjectUntrusted:
		return "project-untrusted"
	case v.State == trust.New:
		return "needs-trust"
	}
	u.add(doctor.SetupTrustChanged, r.Name, fmt.Sprintf("profile %s changed after you trusted it, so a run needs a new review", r.Name), u.run("trust", r.Name))
	return "changed"
}

// needs records what the profile asks of the managed policy and which of its
// plugins are missing. It reports whether a run refuses the profile.
func (u *setupRun) needs(ctx context.Context, r *profile.Resolved, s *session, runnable bool) (refused bool) {
	m := r.Merged.WithDefaults()
	choice, extra, err := u.cc.AccountEnv(u.cfg, m.Account)
	if err == nil && s.otherAccount(choice) {
		err = fmt.Errorf("it selects account %q, but the plugin profile source uses another account", choice.Name)
	}
	own := *s
	if err != nil {
		sev := doctor.Warning
		if runnable {
			sev = doctor.Error
		}
		hint := u.run("account", "add", m.Account)
		if s.hasPluginSource {
			hint = "add --account " + m.Account + " to the command"
		}
		u.rep.Add(doctor.Finding{Code: doctor.SetupAccount, Severity: sev, Profile: r.Name, Message: fmt.Sprintf("profile %s cannot run: %v", r.Name, err), Hint: hint})
	} else {
		own.choice, own.env = choice, u.cc.AccountEnviron(choice, extra)
	}
	installed, lerr := u.check.listInstalled(ctx, &own)
	if lerr != nil {
		u.listFailed(doctor.SetupPluginList, own.env, lerr)
	}
	var applied *policy.Applied
	if u.data.Policy != nil {
		matrix := policy.Evaluate(u.data.Policy, installed)
		if matrix.NeedsMarketplaces(own.judgedPlugins(m.Plugins.Include, installed)) {
			matrix.SetMarketplaces(u.check.listMarketplaces(ctx, &own))
		}
		needs, strictWhy := own.launchNeeds(r, matrix)
		_, err := matrix.Plan(needs, m.Policy.OnBlocked)
		var be *policy.BlockedError
		refused = errors.As(err, &be)
		if applied, err = matrix.Plan(needs, profile.OnBlockedWarn); err != nil {
			applied = nil
		}
		if matrix.Features[policy.StrictMCPConfig].State != policy.Blocked {
			strictWhy = ""
		}
		hide := m.MCP.ClaudeAIConnectors == profile.ConnectorsNone
		u.data.Profiles = append(u.data.Profiles, clicore.SetupProfile{
			View: doctor.ProfileView{
				Name: r.Name, Kind: r.Kind.String(), Plugins: m.Plugins.Include, Exclude: m.Plugins.Exclude, Mode: m.Plugins.Mode,
				HideConnectors: hide, StrictMCP: needs.StrictMCPConfig,
			},
			Needs: needs, OnBlocked: m.Policy.OnBlocked, StrictWhy: strictWhy, Matrix: matrix, Runnable: runnable,
		})
		if accountKey(own.env) == accountKey(u.base.env) {
			u.data.Matrix = matrix
		}
	}
	if runnable && lerr == nil {
		u.missingPlugins(ctx, r, &own, installed, applied)
	}
	if runnable && err == nil {
		u.skills(r, &own)
	}
	return refused
}

// skills reports the skills that a run would warn about. A skill in a parent
// profile is reported once, not for each profile that extends the parent.
func (u *setupRun) skills(r *profile.Resolved, s *session) {
	for _, t := range s.runSkillTypos(r) {
		key := accountKey(s.env) + "\x00" + t.profile + "\x00" + t.message
		if u.skillsSeen[key] {
			continue
		}
		u.skillsSeen[key] = true
		hint := t.fix
		if hint == "" {
			hint = "ask the owner of profile " + ui.SanitizeLine(t.profile) + " to correct the name"
		}
		u.add(doctor.SetupSkillName, t.profile, fmt.Sprintf("profile %s changes a skill that is not found: %s", ui.SanitizeLine(t.profile), t.message), hint)
	}
}

func (u *setupRun) listFailed(code string, env []string, err error) {
	if _, lerr := u.base.locate(); lerr != nil {
		return // reported as DOC101
	}
	key := code + "\x00" + accountKey(env)
	if u.failedLists[key] {
		return
	}
	u.failedLists[key] = true
	what := "claude plugin list --json"
	if code == doctor.SetupMarketList {
		what = "claude plugin marketplace list --json"
	}
	u.add(code, "", err.Error(), "check that this command works in this directory: "+what)
}

func (u *setupRun) missingPlugins(ctx context.Context, r *profile.Resolved, s *session, installed []claude.Plugin, applied *policy.Applied) {
	have := map[string]bool{}
	ids := make([]string, 0, len(installed))
	for _, p := range installed {
		have[p.ID] = true
		ids = append(ids, p.ID)
	}
	blockedMarket := map[string]bool{}
	if applied != nil {
		for _, id := range applied.PluginsOff() {
			have[id] = true // policy keeps it off, so an install does not help
		}
		for _, v := range applied.BlockedMarketplaces {
			blockedMarket[v.Name] = true
		}
	}
	var missing []string
	for _, id := range r.Merged.Plugins.Include {
		if _, mkt := claude.SplitID(id); !have[id] && !blockedMarket[mkt] && validPluginID(id) {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return
	}
	list, err := u.check.listMarketplaces(ctx, s)
	if err != nil {
		u.listFailed(doctor.SetupMarketList, s.env, err)
	}
	added := map[string]int{}
	for _, m := range list {
		added[m.Name]++
	}
	// --install-missing refuses a profile from a project source.
	project := slices.ContainsFunc(r.Chain, func(f *profile.File) bool { return f.Source.Kind() == profile.KindProject })
	flag := !project
	var rest []string
	for _, id := range missing {
		_, mkt := claude.SplitID(id)
		state, near := checkPlugin(id, ids, list, err)
		switch state {
		case pluginUnlisted:
			u.add(doctor.SetupNotInstalled, r.Name, fmt.Sprintf("profile %s includes plugin %s, which is not installed, and your local copy of marketplace %s does not list it.%s", r.Name, id, mkt, didYouMean(near)),
				correctName(s, r, func(m *profile.Manifest) bool { return slices.Contains(m.Plugins.Include, id) })+". If the plugin is new, first run inside Claude Code: /plugin marketplace update "+mkt)
			continue
		case marketplaceAbsent:
			key := accountKey(s.env) + "\x00" + mkt
			mm := u.missing[key]
			if mm == nil {
				mm = &missingMarket{name: mkt, url: s.marketplaceURL(mkt)}
				u.missing[key] = mm
			}
			mm.plugins, mm.profiles, mm.near = append(mm.plugins, id), append(mm.profiles, r.Name), append(mm.near, near)
			continue
		case pluginListed, pluginUnknown:
		}
		if policy.NotMarketplace(mkt) || added[mkt] > 1 {
			flag = false
		}
		rest = append(rest, id)
	}
	if len(rest) == 0 {
		return
	}
	hint := "run: " + s.installCommand(r.Name)
	if !flag {
		hint = "inside Claude Code, run: /plugin install " + rest[0]
	}
	u.add(doctor.SetupNotInstalled, r.Name, fmt.Sprintf("profile %s includes plugins that are not installed: %s", r.Name, strings.Join(rest, ", ")), hint)
}

func (u *setupRun) plugins() {
	keys := make([]string, 0, len(u.missing))
	for k := range u.missing {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		m := u.missing[k]
		hint := "inside Claude Code, run: /plugin marketplace add " + m.url
		if m.url == "" {
			hint = "ask the owner of the profile for the source of the marketplace. Then, inside Claude Code, run: /plugin marketplace add <source>"
		}
		u.add(doctor.SetupNoMarketplace, "", fmt.Sprintf("marketplace %s is not added. Profiles that need it: %s. Plugins: %s.%s",
			m.name, strings.Join(uniqSorted(m.profiles), ", "), strings.Join(uniqSorted(m.plugins), ", "), didYouMean(m.near...)), hint)
	}
	detail, skipped := "the plugins of the profiles that you can run are installed", false
	ready := 0
	for _, p := range u.rep.Profiles {
		if p.State == "ready" {
			ready++
		}
	}
	codes := map[string]bool{}
	for _, f := range u.rep.Findings {
		codes[f.Code] = true
	}
	switch {
	case codes[doctor.SetupNoClaude] || codes[doctor.SetupPluginList]:
		detail, skipped = "not checked, because claude did not list the plugins", true
		u.rep.Skip(doctor.SetupNotInstalled, detail)
	case codes[doctor.SetupNotInstalled] || codes[doctor.SetupNoMarketplace]:
		detail = "plugins are missing"
	case ready == 0:
		detail = "nothing to check, because no profile is ready to run"
	}
	u.rep.SetArea(doctor.AreaPlugins, detail, skipped)
}

func (u *setupRun) update() {
	cur := version.Info().Version
	skip := func(why string) {
		u.rep.SetArea(doctor.AreaUpdate, cur+", "+why, true)
		u.rep.Skip(doctor.SetupUpdate, why)
	}
	if upd.IsDevVersion(cur) {
		skip("this is a development build")
		return
	}
	dir, err := cache.Path()
	st := upd.State{}
	if err == nil {
		st = upd.LoadState(dir, u.base.now())
	}
	have, err1 := upd.ParseVersion(cur)
	latest, err2 := upd.ParseVersion(st.Latest)
	if st.Latest == "" || err1 != nil || err2 != nil {
		skip("no earlier check is recorded, and doctor uses no network. To check, run: ccshelf update --check")
		return
	}
	if latest.Compare(have) > 0 {
		u.add(doctor.SetupUpdate, "", fmt.Sprintf("ccshelf %s is available (you have %s)", latest, have), "run: ccshelf update")
	}
	detail := cur + ", latest known version " + latest.String()
	if !st.LastCheck.IsZero() {
		detail += " (checked " + st.LastCheck.UTC().Format("2006-01-02") + ")"
	}
	u.rep.SetArea(doctor.AreaUpdate, detail, false)
}

func count(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}
