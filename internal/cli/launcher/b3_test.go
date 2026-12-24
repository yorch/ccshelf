package launcher

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/profile"
	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/ui"
)

// TestUnknownMCPHint: the hint names the full path of the personal registry,
// and its examples are valid registry files.
func TestUnknownMCPHint(t *testing.T) {
	for _, server := range []string{"linear", "my.server"} {
		h := newHarness(t)
		reg := filepath.Join(h.configDir(), "mcp", "registry.toml")
		if code := h.run("new", "w", "--mcp", server); code != ui.ExitFailure {
			t.Fatalf("exit %d %s", code, h.errb)
		}
		msg := h.errb.String()
		if !strings.Contains(msg, "hint: create "+reg+" with a line") {
			t.Fatalf("no path in the hint: %s", msg)
		}
		examples := regexp.MustCompile(`servers\.\S+ = \{.*?\}`).FindAllString(msg, -1)
		if len(examples) != 2 {
			t.Fatalf("examples %q in %s", examples, msg)
		}
		for i, ex := range examples {
			got, err := profile.ParseRegistry([]byte(ex+"\n"), "example")
			if err != nil || len(got) != 1 {
				t.Errorf("the example %q is not a valid registry: %v", ex, err)
			}
			testutil.WriteFile(t, reg, ex+"\n")
			h.mustRun("new", []string{"cmd", "url"}[i], "--mcp", server)
		}
		if code := h.run("new", "other", "--mcp", "nope"); code != ui.ExitFailure || !strings.Contains(h.errb.String(), "add a table [servers.nope] to "+reg) {
			t.Errorf("exit %d %s", code, h.errb)
		}
	}
	// A run gives the same hint. A shared profile gets none, because its
	// registry is not the user's to write.
	h := newHarness(t)
	h.writeProfile("w", "name = \"w\"\n[mcp]\nservers = [\"linear\"]\n")
	if code := h.run("run", "w"); code != ui.ExitFailure || !strings.Contains(h.errb.String(), "hint: create ") {
		t.Errorf("run: exit %d %s", code, h.errb)
	}
	h = newHarness(t)
	org := t.TempDir()
	testutil.WriteFile(t, filepath.Join(org, "profiles", "s.toml"), "name = \"s\"\n[mcp]\nservers = [\"linear\"]\n")
	h.useOrg(org)
	if code := h.run("run", "s"); code != ui.ExitFailure || strings.Contains(h.errb.String(), "hint: create ") {
		t.Errorf("shared: exit %d %s", code, h.errb)
	}
}

// TestLeavingAPromptIsNoError: "no" and Esc are choices of the user, so the
// message has no "error:". The exit codes stay 1 and 130.
func TestLeavingAPromptIsNoError(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		answers []any
		code    int
		want    string
	}{
		{"init declined", []string{"init"}, []any{"", "", "", false, false}, ui.ExitFailure, "\nconfiguration not written"},
		{"init aborted", []string{"init"}, []any{ui.ErrAborted}, ui.ExitInterrupted, "\ncanceled\n"},
		{"picker aborted", []string{"run"}, []any{ui.ErrAborted}, ui.ExitInterrupted, "canceled\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			if tc.args[0] == "run" {
				h.writeProfile("w", "name = \"w\"\n")
			}
			h.prompt = ui.NewScripted(tc.answers...)
			if code := h.run(tc.args...); code != tc.code {
				t.Errorf("exit %d %s", code, h.errb)
			}
			if msg := h.errb.String(); strings.Contains(msg, "error:") || !strings.Contains(msg, tc.want) {
				t.Errorf("stderr %q, want %q", msg, tc.want)
			}
		})
	}
}

func TestInitWizardForASoloUser(t *testing.T) {
	h := newHarness(t)
	h.prompt = ui.NewScripted("", "", "", false, true)
	h.mustRun("init")
	msg := h.errb.String()
	if !strings.HasPrefix(msg, "This setup is optional.") || !strings.Contains(msg, "Next, create a profile: ccshelf new <name>\n") {
		t.Errorf("stderr %s", msg)
	}
	h.mustRun("--no-interactive", "new", "w")
	if !strings.Contains(h.errb.String(), "Next, start it: ccshelf run w\n") {
		t.Errorf("stderr %s", h.errb)
	}
}

func TestClaudeFlagBeforeTheProfileName(t *testing.T) {
	h := newHarness(t)
	h.writeProfile("w", "name = \"w\"\n")
	for _, tc := range [][]string{
		{"run", "--model", "opus", "w"}, {"dry-run", "--model=opus", "w"}, {"run", "-p", "hi"},
	} {
		if code := h.run(tc...); code != ui.ExitUsage {
			t.Errorf("%q: exit %d", tc, code)
		}
		flag, _, _ := strings.Cut(tc[1], "=")
		if want := "hint: a flag of claude goes after the profile name: ccshelf " + tc[0] + " <profile> " + flag + ". "; !strings.Contains(h.errb.String(), want) {
			t.Errorf("%q: %s", tc, h.errb)
		}
	}
}
