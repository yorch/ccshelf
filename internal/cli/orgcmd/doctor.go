package orgcmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/yorch/ccshelf/internal/analytics"
	"github.com/yorch/ccshelf/internal/cache"
	"github.com/yorch/ccshelf/internal/catalog"
	"github.com/yorch/ccshelf/internal/claude"
	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/doctor"
	"github.com/yorch/ccshelf/internal/marketplace"
	"github.com/yorch/ccshelf/internal/policy"
	"github.com/yorch/ccshelf/internal/profile"
	"github.com/yorch/ccshelf/internal/ui"
)

// detectPolicy is policy.Detect; tests replace it so they never read the
// machine's managed settings.
var detectPolicy = policy.Detect

// Policy finding codes added by doctor --policy.
const (
	codePolicyUnreadable  = "POL001"
	codePolicyBlocked     = "POL002"
	codePolicyExcluded    = "POL003"
	codePolicyForced      = "POL004"
	codePolicyNeedBlocked = "POL005"
	codePolicyMarketplace = "POL006"
	codePolicyNeedUnknown = "POL007"
	checkPolicy           = "policy"
)

// maxSkillEntries caps the entries read from --skills-dir.
const maxSkillEntries = 5000

// doctorJSON is the data of `doctor --json` (kind "doctor"). The envelope is
// ui.WriteJSON's; the data mirrors doctor.Report plus the capability matrix.
type doctorJSON struct {
	// Mode is "org" or "setup".
	Mode         string           `json:"mode"`
	Summary      doctor.Counts    `json:"summary"`
	Findings     []doctor.Finding `json:"findings"`
	Skipped      []doctor.Skip    `json:"skipped"`
	Capabilities []capabilityJSON `json:"capabilities,omitempty"`
	PolicySource []policy.Source  `json:"policy_sources,omitempty"`
	// Setup is present only when Mode is "setup".
	Setup *setupJSON `json:"setup,omitempty"`
}

// Values of doctorJSON.Mode.
const (
	modeOrg   = "org"
	modeSetup = "setup"
)

type setupJSON struct {
	Areas    []doctor.Area         `json:"areas"`
	Sources  []doctor.SetupSource  `json:"sources"`
	Profiles []doctor.SetupProfile `json:"profiles"`
}

func reportJSON(mode string, rep *doctor.Report, matrix *policy.Matrix) doctorJSON {
	pl := rep.Payload()
	data := doctorJSON{Mode: mode, Summary: pl.Summary, Findings: pl.Findings, Skipped: pl.Skipped}
	if matrix != nil {
		data.Capabilities = capabilities(matrix)
		data.PolicySource = matrix.Sources
	}
	return data
}

type capabilityJSON struct {
	ID     string   `json:"id"`
	State  string   `json:"state"`
	Reason string   `json:"reason"`
	Items  []string `json:"items,omitempty"`
}

func newDoctor(get clicore.Provider, opt Options) *cobra.Command {
	var setup, usePolicy, installed, usageAPI, strict bool
	var usageFile, skillsDir string
	var usageDays int
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check this machine's setup, or an org's catalog and profiles",
		Long: `Check one of two things. The first line of the output says which one:
  - The setup of this machine. This is the default outside an org data repo.
    --setup selects it everywhere.
  - An org data repo. This is the default in the root of an org data repo.
    --root selects one from another directory.

The setup check looks at:
  - claude and its version
  - the configuration and the directories of the accounts
  - each profile source, from the cache
  - each profile: whether it resolves, and whether you trust it
  - the plugins and marketplaces that the profiles you can run need
  - the names of the skills that the profiles you can run change
  - managed policy, with the same rules as "ccshelf run"
  - a newer ccshelf, if an earlier check recorded one
It writes nothing, records no trust, installs nothing and uses no network. It
runs 'claude --version', 'claude plugin list' and 'claude plugin marketplace
list', each with a time limit. To refresh the sources, run "ccshelf ls
--refresh". Its findings have the codes DOC101 to DOC123 and POL001 to POL007.
A policy block on a profile that you do not trust yet is a warning.

The check of an org data repo looks at overlapping plugins, plugins in no
profile, deprecated plugins in use, stale or missing review dates and owners,
protected plugins that a profile masks or that the marketplace does not list,
and plugins that need platform review.

The command skips the checks that need more input and lists them as skipped.
It never passes them silently. These flags give the input:
  - --installed reads 'claude plugin list' (read only). With --policy, it can
    also read 'claude plugin marketplace list' (read only). It uses the account
    from --account, CLAUDE_CONFIG_DIR or default_account, in that order.
  - --usage-file reads an OpenTelemetry JSONL export.
  - --usage-api asks the Enterprise Analytics API. It needs the admin key in
    CCSHELF_ANALYTICS_KEY. This is the only network call.
  - --skills-dir lists the standalone skills in a directory (read only). Each
    subdirectory with a SKILL.md is a skill. ccshelf never reads ~/.claude on
    its own.
  - --policy reads the machine's managed Claude Code policy (read only, never
    bypassed) and prints the capability matrix. The setup check always reads
    the policy, and --policy adds the matrix.
The usage and skills flags apply only to an org data repo.

With --policy, the command checks the needs of every profile against the
policy that it could read. The needs are its MCP servers, strict MCP, dropping
user settings, a system prompt file, hiding claude.ai connectors, and the
marketplaces of its plugins. A need whose state is unknown is a warning
(POL007), never a failure. The marketplace lists match the source of a
marketplace. Add --installed, so that ccshelf asks claude for that source.

Exit codes, for both checks:
  - 3 when the policy blocks something a profile needs (POL002, POL005,
    POL006). With --strict, also for a policy that exists but could not be read.
  - 1 for other error findings, and when the directory that --root names is not
    an org data repo (its marketplace file cannot be read).
  - 0 otherwise, also with warnings.`,
		Example: `  ccshelf doctor
  ccshelf doctor --setup --policy
  ccshelf doctor --root ../org-data-repo --installed`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := get()
			if err != nil {
				return err
			}
			if usageFile != "" && usageAPI {
				return ui.Usage(errors.New("use only one of --usage-file and --usage-api"))
			}
			if usageDays < 1 || usageDays > 365 {
				return ui.Usage(errors.New("--usage-days must be between 1 and 365"))
			}
			orgOnly := ""
			for _, n := range []string{"usage-file", "usage-api", "usage-days", "skills-dir"} {
				if cmd.Flags().Changed(n) {
					orgOnly = "--" + n
					break
				}
			}
			so := doctorOptions{policy: usePolicy, strict: strict}
			if setup {
				switch {
				case c.G.Root != "":
					return ui.Usage(errors.New("use only one of --setup and --root"))
				case orgOnly != "":
					return ui.Usage(fmt.Errorf("%s applies only to an org data repo, not to --setup", orgOnly))
				case opt.Setup == nil:
					return errors.New("the setup check is not available")
				}
				return checkSetup(cmd.Context(), cmd, c, opt.Setup, so)
			}
			r, err := openRepo(c)
			if err != nil {
				return err
			}
			if c.G.Root == "" && orgOnly == "" && opt.Setup != nil && r.cfg.Catalog.Enabled && !r.isOrgRepo() && (usePolicy || !r.hasOrgFiles()) {
				return checkSetup(cmd.Context(), cmd, c, opt.Setup, so)
			}
			if !c.Mode.JSON && r.isOrgRepo() {
				fmt.Fprintf(errw(c), "note: checking the org data repo %s. To check the setup of this machine, run: ccshelf doctor --setup\n", ui.SanitizeLine(r.root))
			}
			return runDoctor(cmd.Context(), c, r, doctorOptions{policy: usePolicy, installed: installed, usageAPI: usageAPI, usageFile: usageFile, usageDays: usageDays, skillsDir: skillsDir, strict: strict})
		},
	}
	f := cmd.Flags()
	f.BoolVar(&setup, "setup", false, "check the setup of this machine, also inside an org data repo")
	f.BoolVar(&usePolicy, "policy", false, "also read managed Claude Code policy and print the capability matrix")
	f.BoolVar(&installed, "installed", false, "read the installed plugins with 'claude plugin list' (the setup check always does)")
	f.StringVar(&usageFile, "usage-file", "", "OpenTelemetry JSONL export to read plugin usage from")
	f.BoolVar(&usageAPI, "usage-api", false, "read plugin usage from the Enterprise Analytics API")
	f.IntVar(&usageDays, "usage-days", 30, "usage window in days for --usage-api and --usage-file")
	f.StringVar(&skillsDir, "skills-dir", "", "directory of standalone skills to check against the profiles (read only)")
	f.BoolVar(&strict, "strict", false, "with --policy: exit 3 also when a managed policy exists but could not be read")
	return cmd
}

type doctorOptions struct {
	policy, installed, usageAPI, strict bool
	usageFile, skillsDir                string
	usageDays                           int
}

func runDoctor(ctx context.Context, c *clicore.Context, r *repo, o doctorOptions) error {
	if !r.cfg.Catalog.Enabled && !c.Mode.JSON {
		fmt.Fprintln(errw(c), "note: [catalog] enabled = false in ccshelf.toml: the checks that need the catalog (overlap, review dates, owners) have nothing to check, but the command checks profiles and policy")
	}
	cat, lrep, err := catalog.BuildContext(ctx, r.root, r.cfg, catalog.Options{Now: c.Now})
	if err != nil {
		return fmt.Errorf("building the catalog: %w", err)
	}
	good, bad, err := r.resolveAll()
	if err != nil {
		return err
	}
	if err := requireMarketplace(r, lrep); err != nil {
		return notOrgRepo(err, false, " (doctor --setup works anywhere)")
	}
	dropAbstractBundles(lrep, good)
	src := profile.PortableSourceID(r.source())
	views := make([]doctor.ProfileView, 0, len(good))
	profs := make([]policyProfile, 0, len(good))
	for _, res := range good {
		m := res.Merged
		strict := m.MCP.Strict != nil && *m.MCP.Strict
		hide := m.MCP.ClaudeAIConnectors == profile.ConnectorsNone
		v := doctor.ProfileView{
			Name: res.Name, Kind: res.Kind.String(), Source: src,
			Plugins: m.Plugins.Include, Exclude: m.Plugins.Exclude, Mode: m.Plugins.Mode,
			StandaloneOff: m.Skills.Off, NameOnly: m.Skills.NameOnly,
			Abstract: len(m.Plugins.Include) == 0, HideConnectors: hide, StrictMCP: strict,
		}
		views = append(views, v)
		profs = append(profs, policyProfile{view: v, onBlocked: m.Policy.OnBlocked, needs: clicore.PolicyNeeds(res, c.GOOS)})
	}
	in := doctor.Input{
		Catalog: cat, Lint: lrep, Profiles: views, Org: r.cfg,
		Now: c.Now(), ReviewMaxAgeDays: r.cfg.Lint.MaxReviewAgeDays,
	}
	if r.cfg.Catalog.Enabled {
		for _, rel := range r.cfg.Catalog.Marketplaces {
			if m, err := marketplace.LoadFile(r.root, rel); err == nil {
				for _, p := range m.Plugins {
					in.Listed = append(in.Listed, p.Name+"@"+m.Name)
				}
			}
		}
	} else {
		in.Catalog = nil
		in.NoCatalogReason = "[catalog] enabled = false in ccshelf.toml: this repo has no marketplace, so there is no catalog"
	}
	for _, f := range r.profileFindings(bad, nil) {
		in.Policy = append(in.Policy, doctor.Finding{Severity: doctor.Severity(f.Severity), Code: f.Code, Check: "profile", Message: f.File + ": " + f.Message})
	}
	if o.installed {
		if in.Installed, err = listInstalled(ctx, c); err != nil {
			return err
		}
	}
	if o.skillsDir != "" {
		if in.StandaloneSkills, err = readSkillNames(o.skillsDir); err != nil {
			return fmt.Errorf("--skills-dir: %w", err)
		}
	}
	if in.Usage, err = loadUsage(ctx, c, o); err != nil {
		return err
	}

	var matrix *policy.Matrix
	policyBlocked := false
	if o.policy {
		pol, err := detectPolicy(ctx, policy.Options{GOOS: c.GOOS})
		if err != nil {
			return fmt.Errorf("reading managed policy: %w", err)
		}
		matrix = policy.Evaluate(pol, in.Installed)
		var ids []string
		for _, p := range profs {
			ids = append(ids, p.needs.Plugins...)
		}
		if o.installed && matrix.NeedsMarketplaces(ids) {
			list, err := listMarketplaces(ctx, c)
			if cerr := ctx.Err(); cerr != nil {
				return fmt.Errorf("listing marketplaces: %w", cerr)
			}
			matrix.SetMarketplaces(list, err)
		}
		pf := policyFindings(pol, matrix, profs, o.strict, o.installed)
		in.Policy = append(in.Policy, pf...)
		for _, f := range pf {
			if f.Severity == doctor.Error {
				policyBlocked = true
			}
		}
	}

	return finishDoctor(c, doctor.Run(in), matrix, policyBlocked)
}

// checkSetup is doctor for this machine's setup. The provider reads the setup,
// and the policy findings come from the same code as in an org data repo.
func checkSetup(ctx context.Context, cmd *cobra.Command, c *clicore.Context, provider clicore.SetupProvider, o doctorOptions) error {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[clicore.NoAutoUpdate] = "true"
	d, err := provider(ctx, c)
	if err != nil {
		return err
	}
	rep := d.Report
	var pf []doctor.Finding
	if d.Policy != nil {
		pf = policyFindings(d.Policy, d.Matrix, nil, o.strict, true)
	}
	for _, p := range d.Profiles {
		pf = append(pf, setupPolicyFindings(p, o.policy)...)
	}
	blocked := false
	for _, f := range pf {
		blocked = blocked || f.Severity == doctor.Error
		rep.Add(f)
	}
	rep.Finish()

	var matrix *policy.Matrix
	if o.policy {
		matrix = d.Matrix
	}
	if c.Mode.JSON {
		data := reportJSON(modeSetup, &rep.Report, matrix)
		data.Setup = &setupJSON{Areas: rep.Areas, Sources: rep.Sources, Profiles: rep.Profiles}
		if data.Setup.Sources == nil {
			data.Setup.Sources = []doctor.SetupSource{}
		}
		if data.Setup.Profiles == nil {
			data.Setup.Profiles = []doctor.SetupProfile{}
		}
		err = ui.WriteJSON(out(c), "doctor", data)
	} else {
		if _, err := fmt.Fprint(out(c), "Checking the setup of this machine (read only, no network). To check an org data repo, add --root <dir>.\n\n"); err != nil {
			return err
		}
		if err = rep.WriteText(out(c)); err == nil && matrix != nil {
			err = writeMatrix(out(c), c.Mode, matrix)
		}
	}
	if err != nil {
		return err
	}
	return doctorExit(&rep.Report, blocked, "your profiles need")
}

// setupPolicyFindings gives the policy findings of one profile. A profile that
// needs trust cannot run yet, so its findings are warnings.
func setupPolicyFindings(p clicore.SetupProfile, all bool) []doctor.Finding {
	var out []doctor.Finding
	for _, f := range profilePolicyFindings(p.Matrix, policyProfile{view: p.View, needs: p.Needs, onBlocked: p.OnBlocked}, true) {
		if f.Severity == doctor.Info && !all {
			continue
		}
		out = append(out, f)
	}
	if p.StrictWhy != "" {
		out = append(out, doctor.Finding{
			Severity: doctor.Warning, Code: codePolicyNeedBlocked, Check: checkPolicy, Profile: p.View.Name,
			Message: fmt.Sprintf("profile %s sets mcp.strict, but a run does not use --strict-mcp-config (%s). The run turns off the known plugin MCP servers instead", p.View.Name, p.StrictWhy),
		})
	}
	if !p.Runnable {
		for i := range out {
			if out[i].Severity == doctor.Error {
				out[i].Severity = doctor.Warning
			}
		}
	}
	return out
}

// listInstalled is doctor --installed: it runs 'claude plugin list' under
// the account the launcher would use (--account, then CLAUDE_CONFIG_DIR, then
// default_account). No profile applies here. The result is never nil, so
// "none installed" differs from "not read".
func listInstalled(ctx context.Context, c *clicore.Context) ([]claude.Plugin, error) {
	bin, env, choice, err := claudeCommand(c)
	if err != nil {
		return nil, err
	}
	c.PrintAccountNotes(choice)
	wd, _ := c.Getwd()
	got, err := claude.ListInstalled(ctx, bin, wd, env)
	if err != nil {
		return nil, fmt.Errorf("--installed: %w", err)
	}
	if got == nil {
		got = []claude.Plugin{}
	}
	return got, nil
}

// listMarketplaces lists the marketplaces under the same account. Like run, it
// uses the cache directory, because a project must not add a marketplace (SR3).
func listMarketplaces(ctx context.Context, c *clicore.Context) ([]claude.Marketplace, error) {
	bin, env, _, err := claudeCommand(c)
	if err != nil {
		return nil, err
	}
	dir, err := cache.Dir()
	if err != nil {
		return nil, err
	}
	return claude.ListMarketplaces(ctx, bin, dir, env)
}

// claudeCommand returns the claude binary and environment for --installed.
func claudeCommand(c *clicore.Context) (bin string, env []string, choice config.AccountChoice, err error) {
	cfg, _, err := c.LoadConfig()
	if err != nil {
		return "", nil, choice, fmt.Errorf("--installed: %w", err)
	}
	choice, extra, err := c.AccountEnv(cfg, "")
	if err != nil {
		return "", nil, choice, err
	}
	override := c.G.ClaudePath
	if override == "" {
		override = cfg.Claude.Path
	}
	bin, err = claude.Locate(override)
	if err != nil {
		return "", nil, choice, fmt.Errorf("--installed: %w", err)
	}
	return bin, c.AccountEnviron(choice, extra), choice, nil
}

// finishDoctor prints the report (and the capability matrix when there is one)
// and maps it to the exit code.
func finishDoctor(c *clicore.Context, rep *doctor.Report, matrix *policy.Matrix, policyBlocked bool) error {
	if c.Mode.JSON {
		if err := ui.WriteJSON(out(c), "doctor", reportJSON(modeOrg, rep, matrix)); err != nil {
			return err
		}
	} else {
		if err := rep.WriteText(out(c)); err != nil {
			return err
		}
		if matrix != nil {
			if err := writeMatrix(out(c), c.Mode, matrix); err != nil {
				return err
			}
		}
	}
	return doctorExit(rep, policyBlocked, "this org's profiles need")
}

// doctorExit maps a report to the exit code: 3 when managed policy blocks
// something that a profile needs, else 1 for an error finding, else 0.
func doctorExit(rep *doctor.Report, policyBlocked bool, need string) error {
	switch {
	case policyBlocked:
		return ui.Policy(errors.New("managed policy blocks something " + need + ", or (with --strict) could not be read (see the policy findings)"))
	case rep.HasErrors():
		return ui.Failure(fmt.Errorf("doctor found %s", plural(rep.Counts().Errors, "error", "errors")))
	}
	return nil
}

func loadUsage(ctx context.Context, c *clicore.Context, o doctorOptions) (*analytics.Usage, error) {
	switch {
	case o.usageFile != "":
		f, err := os.Open(o.usageFile)
		if err != nil {
			return nil, fmt.Errorf("--usage-file: %w", err)
		}
		defer f.Close()
		// The window ends after today (UTC) and starts --usage-days earlier.
		end := c.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 1)
		u, err := analytics.ParseOTelJSONLWindow(f, analytics.OTelOptions{From: end.AddDate(0, 0, -o.usageDays), To: end})
		if err != nil {
			return nil, fmt.Errorf("--usage-file %s: %w", o.usageFile, err)
		}
		return u, nil
	case o.usageAPI:
		to := c.Now().UTC().Truncate(24 * time.Hour)
		u, err := analytics.Fetch(ctx, analytics.Options{
			Getenv: c.Getenv, Now: c.Now, To: to, From: to.AddDate(0, 0, -o.usageDays),
		})
		if err != nil {
			if errors.Is(err, analytics.ErrNoKey) {
				return nil, ui.Usage(fmt.Errorf("--usage-api needs an admin key: set the environment variable %s (ccshelf reads the key only from the environment), or use --usage-file with an OpenTelemetry export", analytics.DefaultKeyEnv))
			}
			return nil, fmt.Errorf("--usage-api: %w", err)
		}
		return u, nil
	}
	return nil, nil
}

// readSkillNames lists the standalone skills in dir: its subdirectories (or
// symbolic links to directories) that hold a SKILL.md. It only reads
// directory entries and stats SKILL.md; it never opens a skill file. The
// result is never nil, so "none found" differs from "not read".
func readSkillNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	if len(entries) > maxSkillEntries {
		return nil, fmt.Errorf("%s has more than %d entries", dir, maxSkillEntries)
	}
	names := []string{}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || !(e.IsDir() || e.Type()&os.ModeSymlink != 0) {
			continue
		}
		if fi, err := os.Stat(filepath.Join(dir, name, "SKILL.md")); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		names = append(names, name)
	}
	return names, nil
}

// policyProfile is a resolved profile with what it asks of the launcher.
type policyProfile struct {
	view      doctor.ProfileView
	needs     policy.Needs
	onBlocked string
}

// neededFeatures lists the capabilities a profile's needs map to, in the
// order policy.Matrix.Plan evaluates them.
func neededFeatures(n policy.Needs) []policy.FeatureID {
	var out []policy.FeatureID
	for _, x := range []struct {
		need bool
		id   policy.FeatureID
	}{
		{n.HideConnectors, policy.HideConnectors},
		{n.ExtraMCPServers, policy.AddMCPConfig},
		{n.StrictMCPConfig, policy.StrictMCPConfig},
		{n.DropUserSettingSources, policy.SettingSources},
		{n.AppendSystemPromptFile, policy.AppendSystemPromptFile},
	} {
		if x.need {
			out = append(out, x.id)
		}
	}
	return out
}

// policyFindings turns the detected policy into doctor findings.
//
// Errors (exit code 3) are a profile that includes a plugin the policy turns
// off (POL002), a profile that needs a launcher feature or an MCP server the
// policy blocks (POL005, from policy.Matrix.Plan) and a profile whose plugins
// come from a marketplace the policy blocks (POL006). A policy that exists but
// could not be read is a warning (POL001) and an error only when strict is set.
// A needed feature, server or marketplace whose state is unknown is a warning
// (POL007), never a failure.
// Masking attempts on forced plugins are warnings and notes.
func policyFindings(pol *policy.Policy, m *policy.Matrix, profs []policyProfile, strict, installed bool) []doctor.Finding {
	var out []doctor.Finding
	if pol.Unreadable {
		sev := doctor.Warning
		if strict {
			sev = doctor.Error
		}
		msg := "a managed policy source exists but could not be read, so what it restricts is not known"
		if len(pol.Unknown) > 0 {
			msg += ": " + pol.Unknown[0]
		}
		out = append(out, doctor.Finding{
			Severity: sev, Code: codePolicyUnreadable, Check: checkPolicy, Message: msg,
			Hint: "fix the file's permissions or contents. ccshelf never guesses around a policy it cannot read (--strict makes this exit 3)",
		})
	}
	for _, p := range profs {
		out = append(out, profilePolicyFindings(m, p, installed)...)
	}
	return out
}

// profilePolicyFindings is the part of policyFindings for one profile.
func profilePolicyFindings(m *policy.Matrix, p policyProfile, installed bool) []doctor.Finding {
	var out []doctor.Finding
	blocked := toSet(m.BlockedPlugins())
	forced := m.LockedPlugins()
	v := p.view
	inc := toSet(v.Plugins)
	exc := toSet(v.Exclude)
	for _, id := range v.Plugins {
		if blocked[id] {
			out = append(out, doctor.Finding{
				Severity: doctor.Error, Code: codePolicyBlocked, Check: checkPolicy, Plugin: id, Profile: v.Name,
				Message: fmt.Sprintf("profile %s includes %s, which managed policy blocks (enabledPlugins false)", v.Name, id),
				Hint:    "remove it from the profile. Policy cannot be overridden",
			})
		}
	}
	for _, id := range forced {
		switch {
		case exc[id]:
			out = append(out, doctor.Finding{
				Severity: doctor.Warning, Code: codePolicyExcluded, Check: checkPolicy, Plugin: id, Profile: v.Name,
				Message: fmt.Sprintf("profile %s excludes %s, but managed policy force-enables it, so it stays on", v.Name, id),
			})
		case !v.Abstract && !inc[id] && (v.Mode == "" || v.Mode == profile.ModeAllowOnly):
			out = append(out, doctor.Finding{
				Severity: doctor.Info, Code: codePolicyForced, Check: checkPolicy, Plugin: id, Profile: v.Name,
				Message: fmt.Sprintf("managed policy force-enables %s, so it stays on in profile %s although the profile does not list it", id, v.Name),
			})
		}
	}
	if v.Abstract {
		return out // a base profile is never launched
	}
	out = append(out, needFindings(m, p, installed)...)
	return out
}

// notLoaded says what the launcher does about a blocked server or marketplace.
func notLoaded(p policyProfile, warn string) string {
	if p.onBlocked == profile.OnBlockedFail {
		return "the launcher refuses to start the profile (policy.on_blocked = \"fail\")"
	}
	return warn
}

// needFindings checks one profile's launcher needs with Matrix.Plan.
// installed says that the command asked claude what is installed.
func needFindings(m *policy.Matrix, p policyProfile, installed bool) []doctor.Finding {
	var out []doctor.Finding
	applied, err := m.Plan(p.needs, "warn")
	if err != nil {
		return []doctor.Finding{{
			Severity: doctor.Warning, Code: codePolicyNeedUnknown, Check: checkPolicy, Profile: p.view.Name,
			Message: fmt.Sprintf("profile %s: the policy check could not be evaluated: %v", p.view.Name, err),
		}}
	}
	outcome := "the launcher drops it with a warning (policy.on_blocked = \"warn\")"
	if p.onBlocked == "fail" {
		outcome = "the launcher refuses to start the profile (policy.on_blocked = \"fail\")"
	}
	for _, id := range applied.Dropped {
		out = append(out, doctor.Finding{
			Severity: doctor.Error, Code: codePolicyNeedBlocked, Check: checkPolicy, Profile: p.view.Name,
			Message: fmt.Sprintf("profile %s needs %s, which managed policy blocks (%s), so %s", p.view.Name, id, m.Features[id].Reason, outcome),
			Hint:    "change the profile so it does not need this feature. Policy cannot be overridden",
		})
	}
	for _, v := range applied.BlockedServers {
		out = append(out, doctor.Finding{
			Severity: doctor.Error, Code: codePolicyNeedBlocked, Check: checkPolicy, Profile: p.view.Name,
			Message: fmt.Sprintf("profile %s adds MCP server %s, which managed policy blocks (%s), so %s", p.view.Name, v.Name, v.Reason, notLoaded(p, "the server does not load")),
			Hint:    "remove the server from the profile, or ask your administrator. Policy cannot be overridden",
		})
	}
	for _, v := range applied.UnknownServers {
		out = append(out, doctor.Finding{
			Severity: doctor.Warning, Code: codePolicyNeedUnknown, Check: checkPolicy, Profile: p.view.Name,
			Message: fmt.Sprintf("profile %s adds MCP server %s, which managed policy may block (state unknown): %s", p.view.Name, v.Name, v.Reason),
		})
	}
	for _, v := range applied.BlockedMarketplaces {
		out = append(out, doctor.Finding{
			Severity: doctor.Error, Code: codePolicyMarketplace, Check: checkPolicy, Profile: p.view.Name,
			Message: fmt.Sprintf("profile %s includes %s from marketplace %s, which managed policy blocks (%s), so %s", p.view.Name, strings.Join(v.Plugins, ", "), v.Name, v.Reason, notLoaded(p, "these plugins do not load")),
			Hint:    "use plugins from an allowed marketplace. Policy cannot be overridden",
		})
	}
	for _, v := range applied.UnknownMarketplaces {
		f := doctor.Finding{
			Severity: doctor.Warning, Code: codePolicyNeedUnknown, Check: checkPolicy, Profile: p.view.Name,
			Message: fmt.Sprintf("profile %s includes %s from marketplace %s, which managed policy may block (state unknown): %s", p.view.Name, strings.Join(v.Plugins, ", "), v.Name, v.Reason),
		}
		if !installed {
			f.Hint = "add --installed, so that ccshelf asks claude where the marketplace comes from"
		}
		out = append(out, f)
	}
	// Features that are unknown for the same reason share one finding.
	var reasons []string
	byReason := map[string][]string{}
	for _, id := range neededFeatures(p.needs) {
		if f := m.Features[id]; f.State == policy.Unknown {
			if _, ok := byReason[f.Reason]; !ok {
				reasons = append(reasons, f.Reason)
			}
			byReason[f.Reason] = append(byReason[f.Reason], string(id))
		}
	}
	for _, reason := range reasons {
		out = append(out, doctor.Finding{
			Severity: doctor.Warning, Code: codePolicyNeedUnknown, Check: checkPolicy, Profile: p.view.Name,
			Message: fmt.Sprintf("profile %s needs %s, which managed policy may block (state unknown): %s", p.view.Name, strings.Join(byReason[reason], ", "), reason),
		})
	}
	return out
}

func toSet(s []string) map[string]bool {
	m := make(map[string]bool, len(s))
	for _, x := range s {
		m[x] = true
	}
	return m
}

func capabilities(m *policy.Matrix) []capabilityJSON {
	var out []capabilityJSON
	for _, id := range policy.AllFeatures {
		f, ok := m.Features[id]
		if !ok {
			continue
		}
		out = append(out, capabilityJSON{ID: string(f.ID), State: string(f.State), Reason: f.Reason, Items: f.Items})
	}
	return out
}

func writeMatrix(w io.Writer, mode ui.Mode, m *policy.Matrix) error {
	var b strings.Builder
	b.WriteString("\ncapability matrix (managed policy):\n")
	rows := [][]string{}
	for _, c := range capabilities(m) {
		reason := c.Reason
		if len(c.Items) > 0 {
			reason += " (" + strings.Join(c.Items, ", ") + ")"
		}
		rows = append(rows, []string{c.ID, c.State, reason})
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return err
	}
	if err := ui.Table(w, []string{"FEATURE", "STATE", "REASON"}, rows, mode); err != nil {
		return err
	}
	b.Reset()
	for _, s := range m.Sources {
		state := "absent"
		if s.Present {
			state = "present"
			if s.Used {
				state = "in use"
			}
		}
		fmt.Fprintf(&b, "source %s: %s (%s)\n", s.Kind, ui.SanitizeLine(s.Location), state)
	}
	for _, u := range m.Unknown {
		fmt.Fprintf(&b, "unknown: %s\n", ui.SanitizeLine(u))
	}
	for _, x := range m.Warnings {
		fmt.Fprintf(&b, "warning: %s\n", ui.SanitizeLine(x))
	}
	_, err := io.WriteString(w, b.String())
	return err
}
