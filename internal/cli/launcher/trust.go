package launcher

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/trust"
	"github.com/yorch/ccshelf/internal/ui"
)

func (l *launcher) trustCmd() *cobra.Command {
	var accept string
	var revoke, project, full bool
	c := &cobra.Command{
		Use:   "trust [profile]",
		Short: "Review and trust a shared profile (or a project folder)",
		Long: `Show what a profile's closure runs (MCP servers, prompts, plugins, environment
names) and record it as trusted. The review starts with a summary. It shows the
text of each prompt and instructions file, or the difference from the text that
you trusted before. It says where it cuts a long text. --full cuts nothing, and
also lists what you trust already through another profile.

In a terminal, the command asks you to confirm what it shows. For scripts, name
exactly what you accept:

  ccshelf trust <profile> --accept <closure-hash>

"ccshelf trust <profile>" and "ccshelf show <profile>" print the hash.
You can give it with or without the "sha256:" prefix.
--yes does not exist here: trust is never accepted by default.

--project reviews the repository's .ccshelf folder (loaded only when
trust.trust_project_profiles is true). It lists the files and the profiles of
the folder. With --project, --accept takes the folder hash.
--revoke removes the records of a profile (or of the project folder). It reads
no source and does not use the network.`,
		Args: cobra.MaximumNArgs(1),
	}
	c.Flags().StringVar(&accept, "accept", "", "closure hash (or, with --project, folder hash) you accept, with or without the sha256: prefix")
	c.Flags().BoolVar(&revoke, "revoke", false, "remove the trust records instead")
	c.Flags().BoolVar(&project, "project", false, "act on the repository's .ccshelf folder")
	c.Flags().BoolVar(&full, "full", false, "show every text in full, and also what you trust already through another profile")
	c.RunE = l.do(func(ctx context.Context, cc *clicore.Context, _ *cobra.Command, args []string) error {
		accept = bareHash(accept)
		if revoke && accept != "" {
			return ui.Usage(errors.New("give --accept or --revoke, not both"))
		}
		if full && (project || revoke) {
			return ui.Usage(errors.New("--full applies only to the review of a profile"))
		}
		if project {
			if len(args) > 0 {
				return ui.Usage(withHint(fmt.Errorf("--project takes no profile name, got %q", ui.SanitizeLine(args[0])),
					"trust the folder first with: ccshelf trust --project. Then trust the profile with: ccshelf trust <profile>"))
			}
			return l.trustProject(ctx, cc, accept, revoke)
		}
		if revoke {
			return revokeProfile(ctx, cc, first(args))
		}
		return l.trustProfile(ctx, cc, first(args), accept, full)
	})
	return c
}

var prefixedHash = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// bareHash removes the "sha256:" that "ccshelf show" prints before a full
// hash. It returns any other value unchanged, so the exact comparison later
// refuses it.
func bareHash(s string) string {
	if prefixedHash.MatchString(s) {
		return strings.TrimPrefix(s, "sha256:")
	}
	return s
}

func (l *launcher) trustProfile(ctx context.Context, cc *clicore.Context, name, accept string, full bool) error {
	// Reviewing re-resolves the git tags on the remote, so a tag that moved
	// since the last acceptance is seen (a run uses the pinned commit).
	s, err := l.openWith(ctx, cc, openOpts{prepare: true, refresh: true})
	if err != nil {
		return err
	}
	name, picked, err := pickProfile(ctx, cc, name, "trust", s.profileOptions)
	if err != nil {
		return err
	}
	store, err := openTrustStore()
	if err != nil {
		return err
	}
	r, err := s.resolve(name)
	if err != nil {
		return err
	}
	v := store.CheckWithProject(r, s.proj.Allowed)
	if v.State == trust.Trusted {
		if accept != "" && accept != v.Hash {
			mismatch := ui.TrustRequired(withHint(fmt.Errorf("%w: expected %s, the profile resolves to %s", trust.ErrHashMismatch, ui.SanitizeLine(accept), v.Hash),
				"%s is already trusted at closure %s, and nothing changed", ui.SanitizeLine(name), v.Hash))
			if !cc.Mode.JSON {
				return mismatch
			}
			shown := newReviewText(cc)
			s.review(ctx, shown, v, full)
			return dataError{mismatch, map[string]any{"profile": r.Name, "closure_hash": v.Hash, "review": shown.text()}}
		}
		okf(cc, "%s is already trusted (closure %s)", name, v.Hash)
		printNext(cc, "start it", commandLine(cc, "run", name))
		return writeResult(cc, "trust", trustResult{Profile: r.Name, ClosureHash: v.Hash, AlreadyTrusted: true})
	}
	if v.Problem != "" {
		// An inconsistent closure is a bug or tampering: exit 1, not exit 4.
		return ui.Failure(withHint(fmt.Errorf("profile %s: %w: %s", ui.SanitizeLine(r.Name), trust.ErrInconsistentClosure, ui.SanitizeLine(v.Problem)),
			"the closure cannot be trusted. This is a bug or a tampered file"))
	}
	if v.State == trust.ProjectUntrusted {
		return ui.TrustRequired(withHint(&trust.NeedsTrustError{Profile: r.Name, Verdict: v},
			"project profiles need: ccshelf trust --project (then trust the profile)"))
	}
	shown := newReviewText(cc)
	fmt.Fprintf(shown, "Profile %s needs trust (%s). Closure: %s\n", ui.Sanitize(r.Name), v.State, v.Hash)
	recap := s.review(ctx, shown, v, full)
	s.reviewLosses(shown, r, v)
	withReview := func(err error) error {
		return dataError{err, map[string]any{"profile": r.Name, "closure_hash": v.Hash, "review": shown.text()}}
	}
	if accept != "" {
		if err := store.Accept(r, accept); err != nil {
			if errors.Is(err, trust.ErrHashMismatch) {
				return withReview(ui.TrustRequired(withHint(err, "the closure is now %s. Review it above, and pass that hash if you accept it", v.Hash)))
			}
			return ui.Failure(fmt.Errorf("recording trust: %w", err))
		}
		s.acceptLosses(r)
		okf(cc, "trusted %s (closure %s)", name, v.Hash)
		printNext(cc, "start it", commandLine(cc, "run", name))
		return writeResult(cc, "trust", trustResult{Profile: r.Name, ClosureHash: v.Hash, Review: shown.text()})
	}
	if !canPrompt(cc) {
		return withReview(ui.Usage(ui.MissingFlags("review the closure above, then name what you accept", "--accept "+v.Hash)))
	}
	recap()
	ok, err := ui.ConfirmRisky(ctx, cc.Prompt, fmt.Sprintf("Trust profile %s as shown?", ui.Sanitize(name)))
	if err != nil {
		return err
	}
	if !ok {
		return ui.TrustRequired(errors.New("not trusted"))
	}
	// Accept what was shown (v.Hash), not whatever the closure is by now.
	if err := store.Accept(r, v.Hash); err != nil {
		return ui.Failure(fmt.Errorf("recording trust: %w", err))
	}
	s.acceptLosses(r)
	okf(cc, "trusted %s (closure %s)", name, v.Hash)
	if picked {
		rec := ui.NewRecorder("trust", name)
		rec.Flag("--accept", v.Hash)
		printEquivalent(cc, rec)
	}
	printNext(cc, "start it", commandLine(cc, "run", name))
	return nil
}

func openTrustStore() (*trust.Store, error) {
	lock, err := config.LockfilePath()
	if err != nil {
		return nil, ui.Failure(fmt.Errorf("trust lockfile location: %w", err))
	}
	store, err := trust.Open(lock)
	if err != nil {
		return nil, ui.Failure(fmt.Errorf("trust lockfile: %w", err))
	}
	return store, nil
}

// revokeProfile removes the trust records of a profile. It needs only the
// lockfile, so it works when no source can be read.
func revokeProfile(ctx context.Context, cc *clicore.Context, name string) error {
	store, err := openTrustStore()
	if err != nil {
		return err
	}
	if name == "" && canPrompt(cc) && len(store.List()) == 0 {
		return ui.Failure(errors.New("there are no trust records"))
	}
	name, picked, err := pickProfile(ctx, cc, name, "trust --revoke", func() ([]ui.Option, error) {
		var opts []ui.Option
		seen := map[string]bool{}
		for _, e := range store.List() {
			if !seen[e.Profile] {
				seen[e.Profile] = true
				opts = append(opts, ui.Option{Label: e.Profile, Value: e.Profile})
			}
		}
		return opts, nil
	})
	if err != nil {
		return err
	}
	if err := store.Revoke(name, ""); err != nil {
		if errors.Is(err, trust.ErrNotFound) {
			return ui.Failure(fmt.Errorf("no trust record for %q", ui.Sanitize(name)))
		}
		return ui.Failure(err)
	}
	okf(cc, "trust for %s removed", name)
	if picked {
		rec := ui.NewRecorder("trust", name)
		rec.Bool("--revoke")
		printEquivalent(cc, rec)
	}
	return writeResult(cc, "trust-revoke", trustRevokeResult{Profile: name})
}

func (l *launcher) trustProject(ctx context.Context, cc *clicore.Context, accept string, revoke bool) error {
	cfg, _, err := loadConfig(cc)
	if err != nil {
		return err
	}
	cwd, err := cc.Getwd()
	if err != nil {
		return fmt.Errorf("working directory: %w", err)
	}
	root := findProject(cwd, cc.GOOS)
	if root == "" {
		return ui.Usage(errors.New("no .ccshelf folder in this directory or its parents"))
	}
	pp, err := config.ProjectTrustPath()
	if err != nil {
		return ui.Failure(err)
	}
	ps, err := trust.OpenProjects(pp)
	if err != nil {
		return ui.Failure(fmt.Errorf("project trust file: %w", err))
	}
	if real, err := evalSymlinks(root); err == nil {
		root = real
	}
	if revoke {
		if err := ps.Revoke(root); err != nil {
			return ui.Failure(err)
		}
		okf(cc, "project trust removed")
		return writeResult(cc, "trust-revoke", trustRevokeResult{ProjectPath: root})
	}
	hash, files, err := trust.ReadProjectFolder(root)
	if err != nil {
		return ui.Failure(fmt.Errorf("reading the .ccshelf folder: %w", err))
	}
	if !cfg.Trust.TrustProjectProfiles {
		warnf(cc, "trust.trust_project_profiles is false: project profiles stay off even when the folder is trusted")
	}
	shown := newReviewText(cc)
	fmt.Fprintf(shown, "Project folder %s (content hash %s)\n", ui.SanitizeLine(root), hash)
	reviewProjectFiles(shown, cc.Mode.Width, ps, root, hash, files)
	already := slices.ContainsFunc(ps.List(), func(p trust.ProjectRecord) bool { return p.Path == root && p.ContentHash == hash })
	withReview := func(err error) error {
		return dataError{err, map[string]any{"path": root, "folder_hash": hash, "review": shown.text()}}
	}
	if accept != "" {
		if accept != hash {
			return withReview(ui.TrustRequired(fmt.Errorf("the folder hash is %s, not the one you accepted", hash)))
		}
	} else {
		if !canPrompt(cc) {
			return withReview(ui.Usage(ui.MissingFlags("review the folder, then name its hash", "--accept "+hash)))
		}
		ok, err := ui.ConfirmRisky(ctx, cc.Prompt, "Trust this project's .ccshelf folder as it is now?")
		if err != nil {
			return err
		}
		if !ok {
			return ui.TrustRequired(errors.New("not trusted"))
		}
	}
	// Accept what was shown (hash), not whatever the folder holds by now.
	if err := ps.Accept(root, hash); err != nil {
		if errors.Is(err, trust.ErrHashMismatch) {
			return ui.TrustRequired(withHint(errors.New("the .ccshelf folder changed after its hash was shown, so nothing was trusted"),
				"review the folder again, then run: ccshelf trust --project"))
		}
		return ui.Failure(fmt.Errorf("recording project trust: %w", err))
	}
	saveProjectSnapshot(hash, files, cc.Now())
	okf(cc, "trusted the project folder (hash %s)", hash)
	if accept == "" {
		rec := ui.NewRecorder("trust")
		rec.Bool("--project")
		rec.Flag("--accept", hash)
		printEquivalent(cc, rec)
	}
	if cfg.Trust.TrustProjectProfiles {
		printNext(cc, "review a profile of the folder before you run it", commandLine(cc, "trust")+" <profile>")
	}
	return writeResult(cc, "trust-project", trustProjectResult{
		Path: root, FolderHash: hash, AlreadyTrusted: already, Enabled: cfg.Trust.TrustProjectProfiles, Review: shown.text(),
	})
}
