package launcher

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// cancelGit is a git source during which the user presses Ctrl+C.
type cancelGit struct {
	*fakeGit
	cancel func()
}

func (g cancelGit) Prepare(context.Context) error {
	g.cancel()
	return errors.New("git ls-remote failed")
}

func (g cancelGit) PrepareCached(context.Context, string) error {
	g.cancel()
	return errors.New("git cat-file failed")
}

func TestInterruptWhileReadingSources(t *testing.T) {
	for _, args := range [][]string{
		{"ls"}, {"ls", "--json"}, {"ls", "--refresh"}, {"show", "mine"}, {"dry-run", "mine"}, {"run", "mine"}, {"diff", "mine", "mine"}, {"trust", "mine"}, {"doctor", "--setup"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			h := newHarness(t)
			h.writeProfile("mine", "name = \"mine\"\n")
			rem := newRemote(h)
			rem.cachedList = []string{fakeSHA}
			h.useFakeGit(rem)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			h.ctx = ctx
			h.newGit = func(o gitOpts) (PreparedSource, error) {
				return cancelGit{&fakeGit{rem: rem, inner: dirSourceFor(rem.org), opts: o}, cancel}, nil
			}
			h.run(args...)
			if !errors.Is(h.lastErr, context.Canceled) {
				t.Errorf("error %v", h.lastErr)
			}
			if h.out.Len() != 0 || h.started != 0 {
				t.Errorf("stdout %q, started %d", h.out, h.started)
			}
			wantErrText(t, h, nil, []string{"No protection applies", "is unavailable"})
		})
	}
}
