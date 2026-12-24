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
