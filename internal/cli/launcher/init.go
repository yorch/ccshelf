package launcher

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/yorch/ccshelf/internal/account"
	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/profile"
	"github.com/yorch/ccshelf/internal/ui"
)

type initFlags struct {
	gitURL, ref, branch, path, dir string
	accountName, accountDir        string
	updateMode                     string
	force, yes, ifMissing          bool
}

func (l *launcher) initCmd() *cobra.Command {
	var f initFlags
	c := &cobra.Command{
		Use:   "init",
		Short: "Create the configuration file, optionally from an org data repo",
		Long: `Create config.toml and your personal profiles directory. With --git-url the org
data repo becomes a profile source. Pin it with --ref (a tag or a full commit
id), or track a branch with --branch. A branch can move: ccshelf runs the
commit you trusted, and every new commit on the branch needs your trust again.
With --dir another local profiles directory becomes a source. In a
terminal, running without source, account or update values starts the full
setup wizard. It shows a summary and asks before writing (default no). Partial
flag runs do not prompt. --yes confirms writing only, never trust. The wizard
prints an equivalent flag command at the end. Nothing is fetched here. ccshelf
fetches profiles from a shared source when you first use them, and they need
your trust then.

An existing configuration file is an error. With --if-missing it is a success
when it has what the other flags name. ccshelf then writes nothing.

Automatic updates are off unless you turn them on:
  - --update-mode notify checks for a newer release once a day and prints one
    line when there is one.
  - --update-mode install also installs it (same major version only).
The full wizard asks once.`,
		Example: `  ccshelf init
  ccshelf init --git-url git@ghe.example.com:acme/claude-marketplace.git --ref v2026.10.1
  ccshelf init --git-url git@ghe.example.com:acme/claude-marketplace.git --branch main
  ccshelf init --account-name work`,
		Args: cobra.NoArgs,
	}
	c.Flags().StringVar(&f.gitURL, "git-url", "", "org data repo URL to add as a git source")
	c.Flags().StringVar(&f.ref, "ref", "", "tag or full commit id the git source is pinned to")
	c.Flags().StringVar(&f.branch, "branch", "", "branch the git source tracks, instead of --ref (every new commit needs trust again)")
	c.Flags().StringVar(&f.path, "path", "profiles", "folder inside the repo that holds the profiles")
	c.Flags().StringVar(&f.dir, "dir", "", "absolute directory of profiles to add as a dir source")
	c.Flags().StringVar(&f.accountName, "account-name", "", "also create an account with this name (see: ccshelf account add)")
	c.Flags().StringVar(&f.accountDir, "account-dir", "", "directory of that account (default ~/.claude-<name>)")
	c.Flags().StringVar(&f.updateMode, "update-mode", "", "automatic update mode: off, notify or install (default: asked in the full wizard, otherwise off)")
	c.Flags().BoolVar(&f.force, "force", false, "replace an existing configuration file (the previous file is kept as config.toml.bak)")
	c.Flags().BoolVar(&f.ifMissing, "if-missing", false, "succeed without a write when the configuration file already exists and has what the other flags name")
	c.Flags().BoolVar(&f.yes, "yes", false, "confirm the write in the full wizard, and with --force a change that can drop protected plugins (never accepts trust)")
	c.RunE = l.do(func(ctx context.Context, cc *clicore.Context, cmd *cobra.Command, _ []string) error {
		return l.initConfig(ctx, cc, &f, cmd.Flags().Changed("path"))
	})
	return c
}

func (l *launcher) initConfig(ctx context.Context, cc *clicore.Context, f *initFlags, pathGiven bool) error {
	path, err := configPath(cc)
	if err != nil {
		return err
	}
	_, statErr := os.Lstat(path)
	exists := statErr == nil
	if f.force && f.ifMissing {
		return ui.Usage(errors.New("give --force or --if-missing, not both"))
	}
	if exists && !f.force && !f.ifMissing {
		return ui.Failure(withHint(fmt.Errorf("%s already exists", path), "%s", existsHint(cc, f)))
	}
	if f.updateMode != "" && !validUpdateMode(f.updateMode) {
		return ui.Usage(withHint(fmt.Errorf("--update-mode %q is not one of %s", ui.Sanitize(f.updateMode), strings.Join(config.UpdateModes(), ", ")),
			"off never checks, notify prints one line when a release exists, and install also installs it"))
	}
	// An [update] section of the file being replaced is kept, and is never asked
	// about again: init asks once.
	var keptUpdate config.Update
	var updateErr error // set when the file is not valid and neither is [update]
	var oldRaw []byte
	var old *config.Config // nil when there is no valid file to replace
	if exists {
		if oldRaw, err = config.ReadFile(path); err != nil {
			return ui.Failure(err)
		}
		if old, err = config.ParseUnexpanded(oldRaw, path); err == nil {
			keptUpdate = old.Update
		} else if keptUpdate, updateErr = config.ParseUpdate(oldRaw, path); updateErr != nil {
			keptUpdate = config.Update{}
		}
	}
	if exists && f.ifMissing && old == nil {
		_, err := config.ParseUnexpanded(oldRaw, path)
		return ui.Failure(withHint(err, "correct the file with: ccshelf config edit"))
	}
	asked := false
	if canPrompt(cc) && !(exists && f.ifMissing) && f.gitURL == "" && f.ref == "" && f.branch == "" && f.dir == "" && f.accountName == "" && f.updateMode == "" {
		var err error
		if asked, err = askInit(ctx, cc, f, pathGiven, !keptUpdate.Present()); err != nil {
			return err
		}
	}
	// The wizard asks for the value that these flags belong to, so there the
	// user chose to skip it. Without the wizard it is a mistake.
	for _, o := range []struct {
		orphan bool
		msg    string
	}{
		{pathGiven && f.gitURL == "", "--path needs --git-url"},
		{f.accountDir != "" && f.accountName == "", "--account-dir needs --account-name"},
	} {
		switch {
		case o.orphan && asked:
			warnf(cc, "%s, so ccshelf ignores it", o.msg)
		case o.orphan:
			return ui.Usage(errors.New(o.msg))
		}
	}
	if f.ref != "" && f.branch != "" {
		return ui.Usage(errors.New("give --ref or --branch, not both"))
	}
	if f.ref != "" && f.gitURL == "" {
		return ui.Usage(errors.New("--ref needs --git-url"))
	}
	if f.branch != "" && f.gitURL == "" {
		return ui.Usage(errors.New("--branch needs --git-url"))
	}
	if f.gitURL != "" {
		if err := config.ValidateGitURL(f.gitURL); err != nil {
			return ui.Usage(withHint(fmt.Errorf("--git-url: %w", err),
				"use a remote URL (https://, ssh:// or git@host:path). For a local folder of profiles, use --dir <absolute path>"))
		}
	}
	cfg := config.Default()
	cfg.Update = keptUpdate
	if f.updateMode != "" {
		cfg.Update.Mode = f.updateMode
	}
	if f.gitURL != "" {
		cfg.Sources = append(cfg.Sources, config.SourceConfig{Type: config.SourceGit, URL: f.gitURL, Ref: f.ref, Branch: f.branch, Path: f.path})
	}
	if f.dir != "" {
		cfg.Sources = append(cfg.Sources, config.SourceConfig{Type: config.SourceDir, Path: f.dir})
	}
	for i, src := range cfg.Sources {
		if err := checkSource(cfg, src, i+1); err != nil {
			return err
		}
	}
	if err := cfg.Validate(); err != nil {
		return ui.Usage(fmt.Errorf("configuration: %w", err))
	}
	// A branch can move. init only warns: its --yes keeps its meaning (it
	// confirms the write in the full wizard), and trust is still per commit.
	for i, src := range cfg.Sources {
		warnDirSource(cc, i+1, src)
		if src.Type == config.SourceGit && src.Branch != "" {
			warnf(cc, "this configuration weakens a security setting: %s", config.BranchWarning(src))
		}
	}
	dir, err := profile.PersonalDir()
	if err != nil {
		return fmt.Errorf("personal profiles directory: %w", err)
	}
	accountDir := ""
	if f.accountName != "" {
		if !config.ValidAccountName(f.accountName) {
			return ui.Usage(fmt.Errorf("invalid --account-name %q", ui.SanitizeLine(f.accountName)))
		}
		d := f.accountDir
		if d == "" {
			d = "~/.claude-" + f.accountName
		}
		accountDir, err = config.ExpandPath(d)
		if err != nil {
			return ui.Usage(fmt.Errorf("--account-dir: %w", err))
		}
	}
	if exists && f.ifMissing {
		if differs := absentFrom(old, cfg, f, accountDir); len(differs) > 0 {
			return ui.Failure(withHint(fmt.Errorf("%s already exists, but these values are absent or different: %s", path, strings.Join(differs, ", ")), "%s", existsHint(cc, f)))
		}
		okf(cc, "%s already exists and has this, so nothing is written", path)
		return writeResult(cc, "init", initResult{Path: path, ProfilesDir: dir, Sources: sourceRows(old), UpdateMode: old.Update.EffectiveMode()})
	}
	switch {
	case exists && old == nil && updateErr != nil:
		warnf(cc, "%s is invalid, so ccshelf cannot list the settings that this replaces. It cannot read the [update] section, so this drops that section too", path)
	case exists && old == nil:
		warnf(cc, "%s is invalid, so ccshelf cannot list the settings that this replaces. It keeps only the [update] section", path)
	case exists:
		if lost := droppedBy(old, cfg, f.accountName); len(lost) > 0 {
			warnf(cc, "this replaces the whole file and drops: %s", strings.Join(lost, ", "))
		}
	}
	if exists {
		var lost []string
		if old == nil {
			lost = []string{invalidConfigReason(path)}
		} else if lost, err = l.lostProtection(ctx, cc, old, cfg); err != nil {
			return err
		}
		if len(lost) > 0 && !f.yes && !canPrompt(cc) {
			return ui.Usage(weakeningNeedsYes(lost))
		}
		warnWeakening(cc, lost)
		if len(lost) > 0 && !f.yes && !asked {
			// The wizard asks its own confirmation below.
			if err := confirmConfigWrite(ctx, cc); err != nil {
				return err
			}
		}
	}
	if asked {
		printInitSummary(cc, path, dir, accountDir, cfg, f)
		if !f.yes {
			if err := confirmConfigWrite(ctx, cc); err != nil {
				return err
			}
		}
	}
	// Cancellation must be checked after the final prompt and before any writes,
	// even if a custom prompter returns success after its context was canceled.
	if err := ctx.Err(); err != nil {
		return err
	}
	backup, changed := "", true
	save := func(c *config.Config) error {
		conflict := func() error {
			return withHint(fmt.Errorf("%s changed since it was read, nothing written", path), "run the command again to start from the current file")
		}
		// An identical file is not written, so that a repeated command does not
		// replace the backup of the original file.
		if exists {
			if data, err := config.Encode(c); err == nil && bytes.Equal(data, oldRaw) {
				changed = false
				return nil
			}
		}
		release, err := lockConfig(ctx, path)
		if err != nil {
			return err
		}
		defer release()
		if beforeConfigSave != nil {
			beforeConfigSave()
		}
		if !exists {
			data, err := config.Encode(c)
			if err != nil {
				return err
			}
			if err := config.CreateNew(path, data); err != nil {
				if errors.Is(err, fs.ErrExist) {
					return conflict()
				}
				return err
			}
			return nil
		}
		b, err := config.SaveChecked(path, c, oldRaw)
		if errors.Is(err, config.ErrChangedWhileEditing) {
			return conflict()
		}
		backup = b
		return err
	}
	// The account is checked before anything is written, and its entry goes into
	// the same write: a refused account leaves no half-finished setup.
	var plan *account.Plan
	var steps []string
	if f.accountName != "" {
		if plan, err = account.Add(ctx, cfg, f.accountName, accountDir, account.Options{Persist: true, ConfigPath: path, Save: save}); err != nil {
			return ui.Failure(fmt.Errorf("adding account %s: %w", f.accountName, err))
		}
		if steps, err = plan.Lines(shell(cc)); err != nil {
			return ui.Failure(fmt.Errorf("rendering the account steps: %w", err))
		}
	} else if err := save(cfg); err != nil {
		return ui.Failure(fmt.Errorf("writing the configuration: %w", err))
	}
	if old != nil {
		l.recordChangeOrWarn(ctx, cc, old, cfg, nil)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ui.Failure(fmt.Errorf("creating %s: %w", dir, err))
	}
	okf(cc, "wrote %s", path)
	if backup != "" {
		okf(cc, "the previous file is kept as %s", backup)
	}
	okf(cc, "personal profiles go in %s", dir)

	if plan != nil && !cc.Mode.JSON {
		printAccountSteps(cc, plan, steps)
	}
	if asked {
		rec := ui.NewRecorder("init")
		if f.gitURL != "" {
			rec.Flag("--git-url", f.gitURL)
			if f.branch != "" {
				rec.Flag("--branch", f.branch)
			} else {
				rec.Flag("--ref", f.ref)
			}
			if f.path != "profiles" {
				rec.Flag("--path", f.path)
			}
		}
		if f.dir != "" {
			rec.Flag("--dir", f.dir)
		}
		if f.accountName != "" {
			rec.Flag("--account-name", f.accountName)
			if f.accountDir != "" {
				rec.Flag("--account-dir", f.accountDir)
			}
		}
		// Record the effective mode even when kept or off: this makes a wizard
		// with no optional source/account values replay without starting it again.
		rec.Flag("--update-mode", cfg.Update.EffectiveMode())
		rec.Bool("--yes")
		if f.force {
			rec.Bool("--force")
		}
		printEquivalent(cc, rec)
	}
	if len(cfg.Sources) > 0 {
		printNextSource(cc)
	} else if asked {
		printNext(cc, "create a profile", commandLine(cc, "new")+" <name>")
	}
	res := initResult{
		Path: path, Created: !exists, Changed: changed, Backup: backup, ProfilesDir: dir,
		Sources: sourceRows(cfg), UpdateMode: cfg.Update.EffectiveMode(),
	}
	if plan != nil {
		res.Account = &initAccount{Name: plan.Name, Dir: plan.Dir, Created: plan.Created, Steps: steps}
	}
	return writeResult(cc, "init", res)
}

// absentFrom lists the flags of init whose values the configuration old does
// not have. want holds the sources that the flags name.
func absentFrom(old, want *config.Config, f *initFlags, accountDir string) []string {
	var out []string
	for _, src := range want.Sources {
		if !slices.ContainsFunc(old.Sources, func(o config.SourceConfig) bool { return config.IdenticalSource(o, src) }) {
			out = append(out, map[string]string{config.SourceGit: "--git-url", config.SourceDir: "--dir"}[src.Type])
		}
	}
	if f.accountName != "" {
		a, ok := old.Accounts[f.accountName]
		have, err := config.ExpandPath(a.ConfigDir)
		if !ok || err != nil || filepath.Clean(have) != filepath.Clean(accountDir) {
			out = append(out, "--account-name")
		}
	}
	if f.updateMode != "" && old.Update.EffectiveMode() != f.updateMode {
		out = append(out, "--update-mode")
	}
	return out
}

// existsHint says how to add what the flags name to an existing file, and how
// to replace the file.
func existsHint(cc *clicore.Context, f *initFlags) string {
	command := func(rec *ui.Recorder) (string, error) {
		if cc.G.ConfigPath != "" {
			rec.Flag("--config", cc.G.ConfigPath)
		}
		return ui.Join(shell(cc), append([]string{"ccshelf"}, rec.Args()...))
	}
	var cmds []string
	add := func(rec *ui.Recorder) {
		if line, err := command(rec); err == nil {
			cmds = append(cmds, line)
		}
	}
	// A refused URL may hold a credential, so it is not printed again.
	if f.gitURL != "" && config.ValidateGitURL(f.gitURL) == nil {
		rec := ui.NewRecorder("config", "source", "add")
		rec.Flag("--git-url", f.gitURL)
		if f.ref != "" {
			rec.Flag("--ref", f.ref)
		}
		if f.branch != "" {
			rec.Flag("--branch", f.branch)
		}
		if f.path != "profiles" {
			rec.Flag("--path", f.path)
		}
		add(rec)
	}
	if f.dir != "" {
		rec := ui.NewRecorder("config", "source", "add")
		rec.Flag("--dir", f.dir)
		add(rec)
	}
	if f.accountName != "" {
		rec := ui.NewRecorder("account", "add", f.accountName)
		if f.accountDir != "" {
			rec.Flag("--dir", f.accountDir)
		}
		add(rec)
	}
	hint := "to change it, use: ccshelf config, or ccshelf account add"
	if len(cmds) > 0 {
		hint = "to add this to it, run: " + strings.Join(cmds, ", and then: ")
	}
	force := ui.NewRecorder("init")
	force.Bool("--force")
	replace, err := command(force)
	if err != nil {
		return hint
	}
	return hint + ". To replace the whole file, run: " + replace + " (it drops the other settings and keeps the previous file as config.toml.bak)"
}

// droppedBy lists what the old configuration has and next, which replaces it,
// does not. The [update] section is not listed, because init keeps it. account
// is the account that init adds to next later.
func droppedBy(old, next *config.Config, account string) []string {
	var out []string
	sources := 0
	for _, a := range old.Sources {
		kept := false
		for _, b := range next.Sources {
			kept = kept || config.SameSource(a, b)
		}
		if !kept {
			sources++
		}
	}
	if sources > 0 {
		out = append(out, fmt.Sprintf("profile sources (%d)", sources))
	}
	var names []string
	for n := range old.Accounts {
		if n != account {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	if len(names) > 0 {
		out = append(out, "accounts ("+strings.Join(names, ", ")+")")
	}
	for _, k := range config.SettingKeys() {
		if _, set := old.GetSetting(k); set && !strings.HasPrefix(k, "update.") {
			out = append(out, k)
		}
	}
	if old.Claude.Path != "" {
		out = append(out, "claude.path")
	}
	return out
}

// printInitSummary writes only single-line sanitized values to the prompt stream.
func printInitSummary(cc *clicore.Context, path, personalDir, accountDir string, cfg *config.Config, f *initFlags) {
	line := func(label, value string) { fmt.Fprintf(cc.Streams.Err, "  %s: %s\n", label, ui.SanitizeLine(value)) }
	fmt.Fprintln(cc.Streams.Err, "Configuration summary (nothing has been written):")
	line("Config file", path)
	if f.force {
		line("Existing config", "replace (--force)")
	}
	line("Personal profiles", personalDir)
	if len(cfg.Sources) == 0 {
		line("Additional profile sources", "none")
	}
	for _, src := range cfg.Sources {
		if src.Type == config.SourceGit {
			line("Org data repo", src.URL)
			if src.Branch != "" {
				line("Tracked branch", src.Branch+" (the branch can move, and every new commit needs your trust before it runs)")
			} else {
				line("Pinned ref", src.Ref)
			}
			line("Profiles folder", src.Path)
		} else {
			line("Local profiles", src.Path)
		}
	}
	if f.accountName != "" {
		line("New account", f.accountName)
		line("Account directory", accountDir)
	} else {
		line("New account", "none (existing Claude account unchanged)")
	}
	line("Automatic updates", cfg.Update.EffectiveMode())
	fmt.Fprintln(cc.Streams.Err, "  No sources are fetched or trusted. Shared profiles need separate trust.")
}

// askInit is the init wizard. It reports whether it asked anything.
func askInit(ctx context.Context, cc *clicore.Context, f *initFlags, pathGiven, askUpdate bool) (bool, error) {
	fmt.Fprintln(cc.Streams.Err, "This setup is optional. If you use ccshelf without an organization, press Enter to skip each question.")
	url, err := cc.Prompt.Input(ctx, "Org data repo URL (optional, Enter to skip, nothing is fetched or trusted here)", "", func(s string) error {
		if s == "" {
			return nil
		}
		return config.ValidateGitURL(s)
	})
	if err != nil {
		return false, err
	}
	if url = strings.TrimSpace(url); url != "" {
		f.gitURL = url
		pin, err := cc.Prompt.Input(ctx, pinPrompt("Tag or full commit id to pin it to"), "", validatePinOrBranch(config.ValidatePin))
		if err != nil {
			return false, err
		}
		f.ref, f.branch = splitPinInput(pin)
		if !pathGiven {
			p, err := cc.Prompt.Input(ctx, "Folder inside the repo that holds the profiles", f.path, nil)
			if err != nil {
				return false, err
			}
			f.path = p
		}
	}
	dir, err := cc.Prompt.Input(ctx, "Another local profiles directory (absolute, empty to skip)", "", func(s string) error {
		if s = strings.TrimSpace(s); s == "" {
			return nil
		}
		return config.Default().ValidateSource(config.SourceConfig{Type: config.SourceDir, Path: s})
	})
	if err != nil {
		return false, err
	}
	f.dir = strings.TrimSpace(dir)
	name, err := cc.Prompt.Input(ctx, "Separate Claude account name (optional, Enter to keep your existing account)", "", func(s string) error {
		if s == "" || config.ValidAccountName(s) {
			return nil
		}
		return errors.New("use lower-case letters, digits and hyphens, at most 32 characters")
	})
	if err != nil {
		return false, err
	}
	f.accountName = strings.TrimSpace(name)
	if askUpdate {
		// Default no; the answer is written either way so that it is asked once.
		yes, err := cc.Prompt.Confirm(ctx, "Check for updates once a day and tell me when one exists?", false)
		if err != nil {
			return false, err
		}
		f.updateMode = config.UpdateOff
		if yes {
			f.updateMode = config.UpdateNotify
		}
	}
	return true, nil
}

// validUpdateMode reports whether m is an accepted --update-mode value.
func validUpdateMode(m string) bool {
	for _, x := range config.UpdateModes() {
		if m == x {
			return true
		}
	}
	return false
}

// pinPrompt adds the way to track a branch to a prompt for a tag or commit.
func pinPrompt(base string) string {
	return base + " (or " + config.BranchRefPrefix + "NAME to track a branch)"
}

// splitPinInput turns the answer of a pin prompt into a ref or a branch: the
// text "branch:NAME" names a branch (no tag name holds a colon).
func splitPinInput(s string) (ref, branch string) {
	if name, ok := strings.CutPrefix(strings.TrimSpace(s), config.BranchRefPrefix); ok {
		return "", name
	}
	return strings.TrimSpace(s), ""
}

// validatePinOrBranch validates the answer of a pin prompt: a ref by validate,
// or "branch:NAME" by config.ValidateBranch.
func validatePinOrBranch(validate func(string) error) func(string) error {
	return func(s string) error {
		ref, branch := splitPinInput(s)
		if branch != "" || strings.HasPrefix(strings.TrimSpace(s), config.BranchRefPrefix) {
			return config.ValidateBranch(branch)
		}
		return validate(ref)
	}
}
