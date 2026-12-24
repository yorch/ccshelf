package launcher

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/profile"
	"github.com/yorch/ccshelf/internal/trust"
	"github.com/yorch/ccshelf/internal/ui"
)

type lsRow struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Owner       string   `json:"owner,omitempty"`
	Status      string   `json:"status,omitempty"`
	Kind        string   `json:"kind"`
	Source      string   `json:"source"`
	Tracks      string   `json:"tracks,omitempty"`
	Shadows     []string `json:"shadows"`
	Conflict    []string `json:"conflict"`
	Error       string   `json:"error,omitempty"`
	// Update is set by --refresh when a tag or branch now points to another
	// commit than the one the user trusted for this profile.
	Update *lsUpdate `json:"update,omitempty"`
}

// lsUpdate is an update that is not trusted yet.
type lsUpdate struct {
	Source        string `json:"source"`
	Ref           string `json:"ref"`
	TrustedCommit string `json:"trusted_commit"`
	Commit        string `json:"commit"`
}

// movedRef returns the untrusted update of a resolved profile, or nil.
func (s *session) movedRef(store *trust.Store, r *profile.Resolved) *lsUpdate {
	v := store.CheckWithProject(r, s.proj.Allowed)
	if v.State != trust.TagMoved {
		return nil
	}
	return &lsUpdate{Source: ui.SanitizeLine(v.MovedSource), Ref: ui.SanitizeLine(v.Ref), TrustedCommit: v.OldCommit, Commit: v.NewCommit}
}

// warnUpdates prints one line for each moved tag or branch, with the profiles
// that it changes.
func warnUpdates(cc *clicore.Context, rows []lsRow) {
	var order []lsUpdate
	byUpdate := map[lsUpdate][]string{}
	for _, r := range rows {
		if r.Update == nil {
			continue
		}
		if byUpdate[*r.Update] == nil {
			order = append(order, *r.Update)
		}
		byUpdate[*r.Update] = append(byUpdate[*r.Update], ui.SanitizeLine(r.Name))
	}
	for _, u := range order {
		what := "ref " + u.Ref
		if b, ok := strings.CutPrefix(u.Ref, config.BranchRefPrefix); ok {
			what = "branch " + b
		}
		warnf(cc, "%s of %s now points to commit %s (you trusted %s). This is an untrusted update of: %s. To review it, run: %s <profile>",
			what, trimLocator(u.Source), shortSHA(u.Commit), shortSHA(u.TrustedCommit), join(byUpdate[u]), commandLine(cc, "trust"))
	}
}

func (l *launcher) lsCmd() *cobra.Command {
	c := &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List the profiles of all sources",
		Long: `List the profiles of every source: your personal directory, the configured
sources and, only when trusted, the repository's .ccshelf folder. Invalid
profiles, and profiles that do not resolve (for example because a parent is
missing), are listed with their error. Use --json for a stable machine-readable form.

With --refresh, ccshelf also reports each tag or branch that now points to
another commit than the one you trusted. If it cannot refresh or read a source,
it still lists the other profiles, and then the exit code is 1. Without
--refresh, such a source is only a warning and the exit code is 0.`,
		Args: cobra.NoArgs,
	}
	var refresh bool
	c.Flags().BoolVar(&refresh, "refresh", false, "re-resolve git tags and branches on the remote instead of using the commits the trust lockfile pins")
	c.RunE = l.do(func(ctx context.Context, cc *clicore.Context, _ *cobra.Command, _ []string) error {
		s, err := l.openWith(ctx, cc, openOpts{prepare: true, refresh: refresh})
		if err != nil {
			return err
		}
		if err := s.list(cc, refresh); err != nil || !refresh {
			return err
		}
		return s.refreshError()
	})
	return c
}

// refreshError is the error of "ls --refresh" when a source could not be
// refreshed or read. The warnings already gave the reason for each one.
func (s *session) refreshError() error {
	if len(s.failed) == 0 {
		return nil
	}
	labels := make([]string, 0, len(s.failed))
	for _, f := range s.failed {
		labels = append(labels, f.label)
	}
	return ui.Failure(withHint(fmt.Errorf("ccshelf could not refresh or read %s", strings.Join(labels, ", ")),
		"correct the source, or run the command again when the source is reachable. To see the state of each source, run: %s", commandLine(s.cc, "doctor", "--setup")))
}

// list prints the profiles of the prepared sources.
func (s *session) list(cc *clicore.Context, refresh bool) error {
	list, err := profile.List(s.sources)
	if err != nil {
		return ui.Failure(err)
	}
	labels := s.sourceLabels()
	tracks := map[string]string{}
	for _, src := range s.sources {
		if tr := sourceTracks(src); tr != "" {
			tracks[src.ID()] = tr
		}
	}
	var store *trust.Store
	if refresh {
		if store, err = openTrustStore(); err != nil {
			return err
		}
	}
	rows := make([]lsRow, 0, len(list))
	for _, p := range list {
		label := labels[p.Source]
		if label == "" {
			label = p.Source
		}
		shadows := make([]string, 0, len(p.Shadows))
		for _, x := range p.Shadows {
			shadows = append(shadows, labelOr(labels, x))
		}
		conflict := make([]string, 0, len(p.Conflict))
		for _, x := range p.Conflict {
			conflict = append(conflict, labelOr(labels, x))
		}
		var update *lsUpdate
		if p.Err == "" && len(p.Conflict) == 0 {
			r, err := profile.Resolve(p.Name, s.sources, profile.ResolveOptions{AllowProject: s.proj.Allowed})
			switch {
			case err != nil:
				p.Err, p.Status = err.Error(), ""
			case store != nil:
				s.pinProtected(r)
				update = s.movedRef(store, r)
			}
		}
		rows = append(rows, lsRow{
			Name: p.Name, Description: ui.Sanitize(p.Description), Owner: ui.Sanitize(p.Owner), Status: p.Status,
			Kind: p.Kind.String(), Source: ui.Sanitize(label), Tracks: ui.Sanitize(tracks[p.Source]), Shadows: shadows, Conflict: conflict, Error: ui.Sanitize(p.Err), Update: update,
		})
	}
	if cc.Mode.JSON {
		return ui.WriteJSON(cc.Streams.Out, "profiles", rows)
	}
	if s.proj.Present && !s.proj.Allowed {
		warnf(cc, "this directory has a .ccshelf folder that is not loaded: %s", s.proj.Reason)
	}
	if len(rows) == 0 {
		return ui.EmptyState(cc.Streams.Out, "no profiles found", "create one with: ccshelf new <name>. To configure shared sources: ccshelf init --help")
	}
	table := make([][]string, 0, len(rows))
	for _, r := range rows {
		desc := r.Description
		status := r.Status
		switch {
		case r.Error != "":
			status, desc = "invalid", r.Error
		case len(r.Conflict) > 0:
			status, desc = "conflict", "name exists in: "+join(r.Conflict)
		case len(r.Shadows) > 0:
			desc += " (shadows " + join(r.Shadows) + ")"
		}
		kind := r.Kind
		if r.Tracks != "" {
			kind += " (" + r.Tracks + ")"
		}
		table = append(table, []string{r.Name, status, kind, r.Owner, desc})
	}
	if err := ui.Table(cc.Streams.Out, []string{"NAME", "STATUS", "KIND", "OWNER", "DESCRIPTION"}, table, cc.Mode); err != nil {
		return err
	}
	warnUpdates(cc, rows)
	return nil
}

func labelOr(labels map[string]string, id string) string {
	if l, ok := labels[id]; ok {
		return l
	}
	return id
}
