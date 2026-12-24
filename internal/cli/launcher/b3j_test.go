package launcher

import (
	"errors"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/ui"
)

func TestEmptyNameAtThePrompt(t *testing.T) {
	for _, args := range [][]string{{"new"}, {"account", "add"}} {
		h := newHarness(t)
		h.in = "\n"
		h.prompt = ui.NewTTY(ui.Streams{In: strings.NewReader("\n"), Err: h.errb}, ui.Mode{})
		if code := h.run(args...); code != ui.ExitInterrupted {
			t.Errorf("%q: exit %d", args, code)
		}
		wantErrText(t, h, []string{"a name is necessary"}, []string{"lower-case"})
	}
}

func TestNewDisableSkillNamesSkillOff(t *testing.T) {
	h := newHarness(t)
	h.run("new", "w", "--disable-skill", "x")
	wantErrText(t, h, []string{"unknown flag: --disable-skill", "--skill-off <name>"}, nil)
}

func TestAccountAddAgainAndRmYes(t *testing.T) {
	h := newHarness(t)
	h.mustRun("account", "add", "work")
	h.mustRun("account", "add", "work")
	if o := h.out.String(); strings.Contains(o, "One-time steps") || !strings.Contains(o, "CLAUDE_CONFIG_DIR=") {
		t.Errorf("stdout %q", o)
	}
	wantErrText(t, h, []string{"account work already uses"}, nil)
	h.mustRun("account", "add", "work", "--plugin", "a@acme")
	if o := h.out.String(); !strings.Contains(o, "/plugin install a@acme") {
		t.Errorf("stdout %q", o)
	}
	h.mustRun("account", "rm", "work", "--yes")
}

func TestTrustAcceptMismatchOnATrustedProfileHasData(t *testing.T) {
	h := newHarness(t)
	h.useFakeGit(newRemote(h))
	trustSeo(t, h)
	if code := h.run("trust", "seo", "--accept", strings.Repeat("0", 64), "--json"); code != ui.ExitTrust {
		t.Fatalf("exit %d", code)
	}
	var ed interface{ ErrorData() map[string]any }
	if !errors.As(h.lastErr, &ed) {
		t.Fatalf("no data in %v", h.lastErr)
	}
	for _, k := range []string{"profile", "closure_hash", "review"} {
		if v, _ := ed.ErrorData()[k].(string); v == "" {
			t.Errorf("data lacks %s: %v", k, ed.ErrorData())
		}
	}
}
