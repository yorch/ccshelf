package launcher

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/ui"
)

// TestIfMissing: a setup script can run twice. The second run succeeds only
// when the request already holds, and never changes a file.
func TestIfMissing(t *testing.T) {
	h := newHarness(t)
	shared := filepath.Join(t.TempDir(), "p")
	cfg := h.configFile()
	mine := filepath.Join(h.configDir(), "profiles", "mine.toml")
	initArgs := []string{"init", "--git-url", fakeURL, "--ref", "v1.0.0", "--dir", shared, "--account-name", "work", "--update-mode", "notify"}
	newArgs := []string{"new", "mine", "--description", "d", "--skill-off", "a", "--model", "opus"}
	add := []string{"config", "source", "add", "--dir", shared + "2"}
	for _, args := range [][]string{initArgs, newArgs, add} {
		args = append([]string{"--no-interactive"}, append(args, "--if-missing")...)
		h.mustRun(args...)
		h.mustRun(args...) // the same request again
		if !strings.Contains(h.errb.String(), "nothing is written") {
			t.Errorf("%q: %s", args, h.errb)
		}
		h.mustRun(append([]string{"--json"}, args...)...)
		if out := h.out.String(); strings.Contains(out, `"created": true`) || strings.Contains(out, `"changed": true`) || !strings.Contains(out, `"version": 1`) {
			t.Errorf("%q: %s", args, out)
		}
	}
	// Comments and layout do not matter, and the bare forms only need the file.
	testutil.WriteFile(t, mine, "# note\n"+mustRead(t, mine))
	h.mustRun(append(newArgs, "--if-missing")...)
	h.mustRun("--no-interactive", "init", "--if-missing")
	h.mustRun("--no-interactive", "new", "mine", "--if-missing")
	h.mustRun("--no-interactive", "config", "source", "add", "--git-url", strings.TrimSuffix(fakeURL, ".git"), "--ref", "v1.0.0", "--if-missing")

	before := mustRead(t, cfg) + mustRead(t, mine)
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"init", "--git-url", fakeURL, "--ref", "v2.0.0"}, ui.ExitFailure, "different: --git-url"},
		{[]string{"init", "--account-name", "other", "--update-mode", "off"}, ui.ExitFailure, "different: --account-name, --update-mode"},
		{[]string{"init", "--force"}, ui.ExitUsage, "not both"},
		{[]string{"new", "mine", "--description", "other"}, ui.ExitFailure, "already exists with other values"},
		{[]string{"config", "source", "add", "--git-url", fakeURL, "--ref", "v2.0.0"}, ui.ExitUsage, "already is git"},
	} {
		if code := h.run(append(append([]string{"--no-interactive"}, tc.args...), "--if-missing")...); code != tc.code || !strings.Contains(h.errb.String(), tc.want) {
			t.Errorf("%q: exit %d %s", tc.args, code, h.errb)
		}
	}
	if mustRead(t, cfg)+mustRead(t, mine) != before {
		t.Error("a refused command changed a file")
	}
	testutil.WriteFile(t, cfg, "nonsense")
	if code := h.run("--no-interactive", "init", "--if-missing"); code != ui.ExitFailure {
		t.Errorf("invalid file: exit %d", code)
	}
}
