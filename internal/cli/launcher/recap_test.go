package launcher

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/ui"
)

// The recap is the last thing before the question, and only when there is one.
func TestRecapStandsBeforeTheQuestion(t *testing.T) {
	h := newHarness(t)
	h.useOrg(h.exampleOrg())
	h.prompt = ui.NewScripted("no")
	h.run("trust", "sre")
	out := h.out.String()
	i := strings.Index(out, "\nIn short:\n")
	if i < 0 || !strings.Contains(out[i:], "Texts for the model: ") {
		t.Fatalf("no recap:\n%s", out)
	}
	if n := strings.Count(strings.TrimSpace(out[i:]), "\n") + 1; n > 7 {
		t.Errorf("the end of the review has %d lines:\n%s", n, out[i:])
	}
	h.prompt = ui.NewScripted("no")
	h.run("run", "sre")
	if !strings.Contains(h.errb.String(), "\nIn short:\n") {
		t.Errorf("run has no recap:\n%s", h.errb)
	}
	h.prompt = nil
	h.run("trust", "sre")
	if strings.Contains(h.out.String(), "In short:") {
		t.Errorf("a recap without a question:\n%s", h.out)
	}
}

// The command in a hint must read the same configuration file.
func TestReviewHintKeepsConfig(t *testing.T) {
	h := newHarness(t)
	org := h.exampleOrg()
	testutil.WriteFile(t, filepath.Join(org, "prompts", "frontend.md"), strings.Repeat("a line\n", 60))
	h.useOrg(org)
	file := h.configFile()
	word, err := ui.QuotePOSIX(file) // the harness has a POSIX shell on every system
	if err != nil {
		t.Fatal(err)
	}
	h.run("--config", file, "trust", "frontend")
	if got := strings.Join(strings.Fields(h.out.String()), ""); !strings.Contains(got, "ccshelf--config"+word+"trustfrontend--full") {
		t.Errorf("the hint lacks --config:\n%s", h.out)
	}
}

func TestProjectFileNamesCannotForgeLines(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(h.cwd, ".ccshelf")
	testutil.WriteFile(t, filepath.Join(dir, "profiles", "a, trusted"+strings.Repeat(" ", 60)+"ok.toml"), "name = \"a\"\n")
	h.prompt = ui.NewScripted("no")
	h.run("trust", "--project")
	if out := h.out.String(); strings.Contains(out, " ok") || !strings.Contains(out, "\"a,\u2423trusted") || !strings.Contains(out, "\"profiles/a,\u2423trusted") {
		t.Errorf("the name is not quoted:\n%s", out)
	}
}
