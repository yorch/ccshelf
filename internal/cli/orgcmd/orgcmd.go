package orgcmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/yorch/ccshelf/internal/catalog"
	"github.com/yorch/ccshelf/internal/catalog/lint"
	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/marketplace"
	"github.com/yorch/ccshelf/internal/orgconfig"
	"github.com/yorch/ccshelf/internal/profile"
	"github.com/yorch/ccshelf/internal/ui"
)

// Options holds what internal/cli injects into the org commands.
type Options struct {
	// Catalog finds catalog data for search and recommend when the working
	// directory is not an org data repo. Nil means there is no fallback.
	Catalog clicore.CatalogProvider
	// Setup checks this machine's setup for doctor outside an org data repo and
	// for doctor --setup. Nil means that doctor checks only org data repos.
	Setup clicore.SetupProvider
}

// Commands returns the org and catalog commands: lint, compile, catalog
// (with the build subcommand), search, recommend and doctor, without a
// configured org source to fall back on.
func Commands(get clicore.Provider) []*cobra.Command {
	return CommandsWith(get, Options{})
}

// CommandsWith is Commands with the injected pieces of opt.
func CommandsWith(get clicore.Provider, opt Options) []*cobra.Command {
	return []*cobra.Command{
		newLint(get),
		newCompile(get),
		newCatalog(get),
		newSearch(get, opt),
		newRecommend(get, opt),
		newDoctor(get, opt),
	}
}

// repo is an opened org data repo.
type repo struct {
	root    string
	cfg     *orgconfig.Config
	catalog *catalog.Catalog
}

// openRepo finds the root (--root or the working directory) and loads
// ccshelf.toml from it.
func openRepo(c *clicore.Context) (*repo, error) {
	root := c.G.Root
	if root == "" {
		wd, err := c.Getwd()
		if err != nil {
			return nil, fmt.Errorf("finding the current directory: %w", err)
		}
		root = wd
	} else if !filepath.IsAbs(root) {
		if wd, err := c.Getwd(); err == nil {
			root = filepath.Join(wd, root)
		}
	}
	root = filepath.Clean(root)
	st, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("org data repo root: %w", err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("org data repo root %s is not a directory", root)
	}
	cfg, err := orgconfig.Load(root)
	if err != nil {
		return nil, fmt.Errorf("loading the org config: %w", err)
	}
	return &repo{root: root, cfg: cfg}, nil
}

// isOrgRepo reports whether the repo's first configured marketplace file can
// be read, which is what makes a directory an org data repo (the check
// requireMarketplace applies to a catalog build).
func (r *repo) isOrgRepo() bool {
	if !r.cfg.Catalog.Enabled {
		return false
	}
	if len(r.cfg.Catalog.Marketplaces) == 0 {
		return false
	}
	_, err := marketplace.LoadFile(r.root, r.cfg.Catalog.Marketplaces[0])
	return err == nil
}

// hasOrgFiles reports whether the directory holds ccshelf.toml or a configured
// marketplace file, readable or not. A broken org data repo is then reported as
// such, and not taken for a directory of another kind.
func (r *repo) hasOrgFiles() bool {
	for _, rel := range append([]string{orgconfig.FileName}, r.cfg.Catalog.Marketplaces...) {
		if _, err := os.Lstat(filepath.Join(r.root, filepath.FromSlash(rel))); err == nil {
			return true
		}
	}
	return false
}

// openCatalogRepo is openRepo for the commands that only read the catalog
// (search, recommend). An explicit --root, or a working directory that is an
// org data repo, is used as before. Otherwise the user's configured remote
// catalog or org source is used (see clicore.CatalogProvider). When there is
// nothing to fall back on, the working directory repo is returned and the
// caller reports "not an org data repo" with a hint that names the options.
//
// cd says what the provider returned. It is empty, never nil, when the working
// directory or --root is used.
func openCatalogRepo(ctx context.Context, c *clicore.Context, opt Options) (r *repo, cd *clicore.CatalogData, err error) {
	none := &clicore.CatalogData{}
	r, err = openRepo(c)
	if err != nil || c.G.Root != "" || r.isOrgRepo() || opt.Catalog == nil {
		return r, none, err
	}
	cd, err = opt.Catalog(ctx, c)
	if err != nil {
		if errors.Is(err, clicore.ErrNoCatalog) {
			return r, none, nil
		}
		return nil, none, fmt.Errorf("reading the configured org source: %w", err)
	}
	if cd.Catalog != nil {
		return &repo{catalog: cd.Catalog}, cd, nil
	}
	cfg, err := orgconfig.Load(cd.Root)
	if err != nil {
		return nil, none, fmt.Errorf("loading the org config of %s: %w", ui.SanitizeLine(cd.Source), err)
	}
	return &repo{root: cd.Root, cfg: cfg}, cd, nil
}

// noteSource tells, on stderr and only in text mode, which configured source
// a catalog command read when it did not read the working directory, and
// whether that source is trusted.
func noteSource(c *clicore.Context, cd *clicore.CatalogData) {
	if cd.Source == "" || c.Mode.JSON {
		return
	}
	src := ui.SanitizeLine(cd.Source)
	if strings.HasPrefix(src, "remote catalog ") {
		fmt.Fprintf(errw(c), "note: retrieving %s\n", src)
		return
	}
	fmt.Fprintf(errw(c), "note: reading the cached catalog of %s\n", src)
	if cd.Untrusted {
		fmt.Fprintln(errw(c), "note: you trust nothing from this source at this commit yet. This command only reads the catalog. To review a profile before you run it: ccshelf trust <profile>")
	}
}

// notOrgRepo wraps the "not an org data repo" failure of a catalog command
// with the ways out.
func notOrgRepo(err error, withSource bool, extra ...string) error {
	if err == nil {
		return nil
	}
	hint := "run it inside an org data repo, or pass --root <dir>" + strings.Join(extra, "")
	if withSource {
		hint += ". You can also configure catalog.remote_url in config.toml, or add the organization's git source with: ccshelf config source add"
	}
	return withHintErr(err, hint)
}

type hintErr struct {
	err  error
	hint string
}

func (e *hintErr) Error() string { return e.err.Error() }
func (e *hintErr) Unwrap() error { return e.err }

// Hint returns the advice shown after the error.
func (e *hintErr) Hint() string { return e.hint }

func withHintErr(err error, hint string) error { return &hintErr{err: err, hint: hint} }

// profilesDir is the absolute directory of the profile manifests.
func (r *repo) profilesDir() string {
	return filepath.Join(r.root, filepath.FromSlash(r.cfg.Profiles.Dir))
}

func (r *repo) source() profile.Source {
	return profile.DirSource(profile.KindOrg, r.profilesDir())
}

// profileProblem is a profile that could not be loaded or resolved.
type profileProblem struct {
	Name string
	Err  error
}

// resolveAll resolves every profile of the repo, sorted by name. Profiles that
// fail are returned as problems, not as an error.
func (r *repo) resolveAll() ([]*profile.Resolved, []profileProblem, error) {
	src := r.source()
	names, err := src.Names()
	if err != nil {
		return nil, nil, fmt.Errorf("listing profiles: %w", err)
	}
	sort.Strings(names)
	var ok []*profile.Resolved
	var bad []profileProblem
	for _, n := range names {
		res, err := profile.Resolve(n, []profile.Source{src}, profile.ResolveOptions{})
		if err != nil {
			bad = append(bad, profileProblem{n, err})
			continue
		}
		ok = append(ok, res)
	}
	return ok, bad, nil
}

// openProfiles opens (parses and validates) every profile without resolving
// extends; invalid ones are skipped. It feeds catalog and recommend rows.
func (r *repo) openProfiles() ([]*profile.Manifest, error) {
	src := r.source()
	names, err := src.Names()
	if err != nil {
		return nil, fmt.Errorf("listing profiles: %w", err)
	}
	sort.Strings(names)
	var out []*profile.Manifest
	for _, n := range names {
		f, err := src.Open(n)
		if err != nil || f == nil || f.Manifest == nil {
			continue
		}
		out = append(out, f.Manifest)
	}
	return out, nil
}

// catalogProfiles returns the profile rows of the catalog. resolved gives the
// plugins of each profile. A profile that is not in it gets no plugin list.
func (r *repo) catalogProfiles(resolved []*profile.Resolved) ([]catalog.ProfileInfo, error) {
	ms, err := r.openProfiles()
	if err != nil {
		return nil, err
	}
	byName := map[string]*profile.Resolved{}
	for _, res := range resolved {
		byName[res.Name] = res
	}
	out := make([]catalog.ProfileInfo, 0, len(ms))
	for _, m := range ms {
		st := m.Status
		if st == "" {
			st = profile.StatusActive
		}
		info := catalog.ProfileInfo{Name: m.Name, Description: m.Description, Owner: m.Owner, Status: st, WhenToUse: append([]string{}, m.WhenToUse...), Extends: m.Extends}
		if res := byName[m.Name]; res != nil {
			ids := res.Merged.Plugins.Include
			// An additive profile with no include keeps the user's plugins, so
			// "no plugins" would be wrong.
			if len(ids) > 0 || res.Merged.Plugins.Mode != profile.ModeAdditive {
				info.Plugins = append([]string{}, ids...)
			}
			info.AddsNothing = addsNothing(res)
		}
		out = append(out, info)
	}
	return out, nil
}

// addsNothing reports that the resolved profile selects no plugins, skills or
// MCP servers and has no prompt, instructions, model, output style or
// environment variables. Effort, connector and policy settings do not count.
func addsNothing(res *profile.Resolved) bool {
	m := res.Merged
	return len(m.Plugins.Include) == 0 && len(m.Plugins.Exclude) == 0 &&
		len(m.Skills.Off) == 0 && len(m.Skills.NameOnly) == 0 && len(m.MCP.Servers) == 0 &&
		len(res.Prompt) == 0 && len(res.Instructions) == 0 &&
		m.Session.Model == "" && m.Session.OutputStyle == "" && len(m.Session.Env) == 0
}

// profileProblemFindings turns profile problems into lint findings (PRF001),
// dropping exact duplicates (a broken parent breaks every child).
func (r *repo) profileFindings(bad []profileProblem, good []*profile.Resolved) []lint.Finding {
	var out []lint.Finding
	seen := map[string]bool{}
	add := func(f lint.Finding) {
		k := fmt.Sprintf("%s|%s|%d|%s", f.Severity, f.File, f.Line, f.Message)
		if !seen[k] {
			seen[k] = true
			out = append(out, f)
		}
	}
	rel := func(name string) string { return r.cfg.Profiles.Dir + "/" + name + ".toml" }
	for _, p := range bad {
		var ve *profile.ValidationError
		if errors.As(p.Err, &ve) && len(ve.Problems) > 0 {
			file := rel(p.Name)
			if base := filepath.Base(ve.File); base == "registry.toml" {
				file = r.cfg.Profiles.MCPRegistry
			} else if b := strings.TrimSuffix(base, ".toml"); b != base && profile.ValidName(b) {
				file = rel(b)
			}
			for _, pr := range ve.Problems {
				msg := pr.Message
				if pr.Field != "" {
					msg = pr.Field + ": " + msg
				}
				add(lint.Finding{Severity: lint.Error, Code: "PRF001", Message: msg, File: file, Line: pr.Line})
			}
			continue
		}
		add(lint.Finding{Severity: lint.Error, Code: "PRF001", Message: p.Err.Error(), File: rel(p.Name)})
	}
	for _, res := range good {
		for _, w := range res.Warnings {
			add(lint.Finding{Severity: lint.Warning, Code: "PRF002", Message: w, File: rel(res.Name)})
		}
		// The documented Windows launcher (cmd /c npx -y pkg@1.2.3) is not a
		// warning; it is shown as info so that it stays visible.
		names := make([]string, 0, len(res.MCP))
		for n := range res.MCP {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			for _, note := range profile.MCPNotes(res.MCP[n]) {
				add(lint.Finding{Severity: lint.Info, Code: "PRF002", Message: note, File: rel(res.Name)})
			}
		}
	}
	return out
}

// hostingMarketplace returns the name of the marketplace that hosts the
// profile bundles: the first configured marketplace that lists a profile-*
// plugin, else the first configured one.
func (r *repo) hostingMarketplace() (string, error) {
	var first string
	for i, rel := range r.cfg.Catalog.Marketplaces {
		m, err := marketplace.LoadFile(r.root, rel)
		if err != nil {
			if i == 0 {
				return "", err
			}
			continue
		}
		if i == 0 {
			first = m.Name
		}
		for _, p := range m.Plugins {
			if strings.HasPrefix(p.Name, lint.BundlePrefix) {
				return m.Name, nil
			}
		}
	}
	if first == "" {
		return "", errors.New("no marketplace is configured (catalog.marketplaces)")
	}
	return first, nil
}

// requireCatalog fails with exit 1 when the repo is profiles-only ([catalog]
// enabled = false): it has no marketplace, so bundles and the catalog do not
// exist. A repo that came from a remote or cached catalog has no cfg and
// passes.
func requireCatalog(r *repo, what string) error {
	if r.cfg == nil || r.cfg.Catalog.Enabled {
		return nil
	}
	return withHintErr(
		ui.Failure(fmt.Errorf("%s: [catalog] enabled = false in ccshelf.toml: this repo has no marketplace, so there are no bundles/catalog", what)),
		"remove enabled = false from [catalog] in ccshelf.toml to use bundles and the catalog. Profile checks still work with \"ccshelf lint\"")
}

// requireMarketplace fails with exit 1 when the repo is not an org data repo:
// a marketplace file listed in ccshelf.toml (by default
// .claude-plugin/marketplace.json) cannot be read. lint and compile fail in
// that case; the commands that read the catalog do the same, so a wrong
// --root or working directory is never mistaken for an empty catalog.
func requireMarketplace(r *repo, rep *lint.Report) error {
	for _, f := range rep.Findings {
		if f.Code == "CAT001" {
			return ui.Failure(fmt.Errorf("%s is not an org data repo: %s", ui.SanitizeLine(r.root), ui.SanitizeLine(f.Message)))
		}
	}
	return nil
}

// out writes s to the command's stdout.
func out(c *clicore.Context) io.Writer { return c.Streams.Out }

// errw is the command's stderr.
func errw(c *clicore.Context) io.Writer { return c.Streams.Err }

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// noArgs rejects positional arguments as a usage error (exit 2).
func noArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return ui.Usage(fmt.Errorf("%s takes no arguments, got %q", cmd.CommandPath(), args[0]))
	}
	return nil
}
