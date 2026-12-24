package launcher

import (
	"context"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/ui"
)

// noConfirm fails the test when a command asks a yes or no question.
type noConfirm struct {
	*ui.Scripted
	t *testing.T
}

func (p noConfirm) Confirm(_ context.Context, text string, _ bool) (bool, error) {
	p.t.Errorf("the command asked %q", text)
	return false, nil
}

func TestDryRunDoesNotAskWhetherToStart(t *testing.T) {
	h := newHarness(t)
	h.writeProfile("mine", ghostProfile)
	h.prompt = noConfirm{ui.NewScripted(), t}
	h.mustRun("dry-run", "mine")
	if !strings.Contains(h.out.String(), "--settings") {
		t.Errorf("no command in %q", h.out)
	}
	wantErrText(t, h, []string{"plugin ghost@acme is in the profile but not installed"}, nil)
}
