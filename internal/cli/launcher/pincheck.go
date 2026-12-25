package launcher

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/orgconfig"
	"github.com/yorch/ccshelf/internal/profile/gitsource"
	"github.com/yorch/ccshelf/internal/ui"
)

// asidePreparer is implemented by git sources that can be fetched without a
// change to the cache (gitsource.Source).
type asidePreparer interface {
	PrepareAside(ctx context.Context, commit string) (settle func(keep bool), err error)
}

// pinState is what a git source protects at one ref or branch.
type pinState struct {
	protect orgconfig.Protect
	// commit is the commit that protect was read from, when err is nil.
	commit string
	// err says why protect can be incomplete.
	err error
	// fetchFailed is true when the network was tried without success.
	fetchFailed bool
	// unreachable is true when fetchFailed has a cause that can go away, such
	// as the network. A broken org config is not one.
	unreachable bool
}

// fetchCause is a git error as one short cause. The lines that git and ssh
// print after the cause are general advice.
func fetchCause(err error) string {
	msg := ui.SanitizeLine(err.Error())
	head, detail, ok := strings.Cut(msg, " failed: ")
	if !ok {
		return msg
	}
	parts := strings.Split(detail, " | ")
	cause := parts[0]
	for _, p := range parts {
		// ssh can print warnings, such as a new host key, before the cause.
		if !strings.HasPrefix(strings.ToLower(p), "warning:") {
			cause = p
			break
		}
	}
	return head + " failed: " + strings.TrimSuffix(cause, ".")
}

// pinCheck is what "config source pin" learned about the source that it
// changes, before it takes the configuration lock.
type pinCheck struct {
	index     int
	old, next pinState
	// network is true when the check tried to use the network.
	network bool
	// settle keeps or deletes the fetched checkout of the new ref. It is nil
	// when nothing was fetched.
	settle func(keep bool)
}

// covers reports whether the check holds the lists of source i.
func (c *pinCheck) covers(i int) bool { return c != nil && c.index == i }

// done keeps the fetched checkout after a write, and deletes it otherwise.
func (c *pinCheck) done(written bool) {
	if c != nil && c.settle != nil {
		c.settle(written)
		c.settle = nil
	}
}

// The values of "protection" in the JSON output of "config source pin".
const (
	protectionKept    = "kept"
	protectionLost    = "lost"
	protectionUnknown = "unknown"
)

// result names the outcome, given the reasons that compareProtection found.
func (c *pinCheck) result(lost []string) string {
	switch {
	case len(lost) == 0:
		return protectionKept
	case c.old.err != nil || c.next.err != nil:
		return protectionUnknown
	}
	return protectionLost
}

// checkPin reads what git source idx protects before and after a new pin. It
// uses the commit that a run would use: a full commit id or a trusted commit
// comes from the cache with no network. For anything else it asks the remote
// and fetches, unless offline is set. It records no trust, and it leaves the
// cache as it is until the caller calls done.
//
// A ref that does not exist on the remote is an error. Any other problem with
// the remote is a warning, and the lists are then what the cache holds.
func (l *launcher) checkPin(ctx context.Context, cc *clicore.Context, before, after *config.Config, idx int, offline bool) (*pinCheck, error) {
	c := &pinCheck{index: idx}
	was, from := l.offlineSession(cc, before), before.Sources[idx]
	c.old = was.cachedState(ctx, from)
	// One limit for both fetches.
	fctx, cancel := context.WithTimeout(ctx, gitsource.DefaultTimeout)
	defer cancel()
	if err := l.checkNext(ctx, fctx, cc, after, c, offline); err != nil {
		return nil, err
	}
	// Without the new lists there is nothing to compare, so the names in the
	// cache are enough for the question.
	if c.old.err != nil && c.next.err == nil && !offline {
		c.network = true
		st, settle, err := was.fetchState(fctx, from)
		if settle != nil {
			settle(false)
		}
		if ctx.Err() != nil {
			c.done(false)
			return nil, ctx.Err()
		}
		if err == nil {
			c.old = st
		} else {
			c.old.err = fmt.Errorf("ccshelf could not fetch and read %s: %w", pinLabel(from), err)
		}
	}
	return c, nil
}

// checkNext sets c.next, what the source protects with the configuration after.
// fctx is ctx with the time limit of a fetch.
func (l *launcher) checkNext(ctx, fctx context.Context, cc *clicore.Context, after *config.Config, c *pinCheck, offline bool) error {
	now, to := l.offlineSession(cc, after), after.Sources[c.index]
	c.next = now.cachedState(ctx, to)
	if c.next.err != nil && !offline {
		c.network = true
		label := fmt.Sprintf("%s of source %d (git %s)", ui.SanitizeLine(pinLabel(to)), c.index+1, ui.SanitizeLine(to.URL))
		if !cc.Mode.JSON {
			fmt.Fprintf(cc.Streams.Err, "Fetching %s to compare what it protects...\n", label)
		}
		st, settle, err := now.fetchState(fctx, to)
		switch {
		case ctx.Err() != nil:
			if settle != nil {
				settle(false)
			}
			return ctx.Err()
		case errors.Is(err, gitsource.ErrRefNotFound):
			return ui.Failure(withHint(fmt.Errorf("%w. The configuration is not changed", err),
				"check the tag, commit id or branch name in the repository, and run the command again"))
		case err != nil:
			c.next.fetchFailed, c.next.unreachable = true, !errors.Is(err, orgconfig.ErrInvalid)
			warnf(cc, "ccshelf could not fetch and read %s: %s. It uses only local files for the comparison", label, fetchCause(err))
		default:
			c.next, c.settle = st, settle
		}
	}
	return nil
}

// cachedState is cachedProtection with the commit.
func (s *session) cachedState(ctx context.Context, sc config.SourceConfig) pinState {
	p, err := s.cachedProtection(ctx, sc)
	st := pinState{protect: p, err: err}
	if err == nil {
		st.commit = s.runCommit(sc)
	}
	return st
}

// fetchState reads what sc protects at the commit that a run would use now,
// from the remote. With a nil error, the caller must call settle.
func (s *session) fetchState(ctx context.Context, sc config.SourceConfig) (pinState, func(bool), error) {
	newGit := s.l.opt.NewGit
	if newGit == nil {
		newGit = defaultGit
	}
	g, err := newGit(gitOptions(sc, s.cfg.Trust.RequirePin))
	if err != nil {
		return pinState{}, nil, err
	}
	ap, ok := g.(asidePreparer)
	if !ok {
		return pinState{}, nil, errors.New("the source cannot be fetched for a comparison")
	}
	commit := ""
	if sc.Branch != "" {
		// A branch source stays on its trusted commit (see prepareGit).
		commit = s.lockedCommit(sc)
	}
	settle, err := ap.PrepareAside(ctx, commit)
	if err != nil {
		return pinState{}, nil, err
	}
	oc, _, err := orgConfigOf(g)
	if err != nil {
		settle(false)
		return pinState{}, nil, err
	}
	st := pinState{protect: oc.Protect}
	if v, ok := g.(interface{ Commit() string }); ok {
		st.commit = v.Commit()
	}
	return st, settle, nil
}
