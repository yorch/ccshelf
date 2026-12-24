package launcher

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/cache"
	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/ui"
)

func edit(t *testing.T, path string, pairs ...string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(s, pairs[i]) {
			t.Fatalf("%s lacks %q", path, pairs[i])
		}
		s = strings.ReplaceAll(s, pairs[i], pairs[i+1])
	}
	if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The old values of an update come from the cached checkout of the trusted
// commit, without the network, and nothing is trusted by reading them.
func TestTrustUpdateShowsOldValuesFromTheCache(t *testing.T) {
	h, rem := newBranchHarness(t, "")
	h.mustRun("trust", "frontend", "--accept", orgHash(t, h, "frontend"))
	org := rem.orgs[branchSHA2]
	edit(t, filepath.Join(org, "mcp", "registry.toml"), "figma-mcp@1.0.0", "figma-mcp@2.0.0")
	edit(t, filepath.Join(org, "prompts", "frontend.md"), "Keep changes small", "Keep changes big")
	edit(t, filepath.Join(org, "profiles", "frontend.toml"), `"opus"`, `"sonnet"`)
	rem.head = branchSHA2
	rem.reset()
	h.prompt = ui.NewScripted("no")
	if code := h.run("trust", "frontend"); code != ui.ExitTrust {
		t.Fatalf("code %d\n%s", code, h.errb)
	}
	for _, want := range []string{
		"      was: npx -y @acme-example/figma-mcp@1.0.0\n      now: npx -y @acme-example/figma-mcp@2.0.0\n",
		"| - Keep changes small", "| + Keep changes big", "* session.model: opus -> sonnet",
	} {
		if !strings.Contains(h.out.String(), want) {
			t.Errorf("lacks %q:\n%s", want, h.out)
		}
	}
	if len(rem.prepares) != 1 || len(rem.atFetched) != 0 {
		t.Errorf("network use: prepares %v, fetched %v. Want only the new head", rem.prepares, rem.atFetched)
	}
	if got := recordedCommit(t, "frontend"); got != branchSHA1 {
		t.Errorf("the record moved to %s", got)
	}
	// Without the old checkout the review says so.
	delete(rem.cached, branchSHA1)
	h.prompt = ui.NewScripted("no")
	h.run("trust", "frontend")
	for _, want := range []string{"was: not available", "The old text is not available on this machine"} {
		if !strings.Contains(h.out.String(), want) {
			t.Errorf("lacks %q:\n%s", want, h.out)
		}
	}
}

// A directory source has no commit, but a run left the old prompt in the cache.
func TestRunReviewDiffsAPromptFromTheCache(t *testing.T) {
	h := newHarness(t)
	org := h.exampleOrg()
	h.useOrg(org)
	h.prompt = ui.NewScripted("yes", true)
	h.mustRun("run", "frontend")
	if !strings.Contains(h.errb.String(), "      | # Frontend profile guidance\n") {
		t.Errorf("the first review lacks the prompt text:\n%s", h.errb)
	}
	edit(t, filepath.Join(org, "prompts", "frontend.md"), "Keep changes small", "Keep changes big")
	h.prompt = ui.NewScripted("no")
	if code := h.run("run", "frontend"); code != ui.ExitTrust {
		t.Fatalf("code %d", code)
	}
	for _, want := range []string{"| - Keep changes small", "| + Keep changes big"} {
		if !strings.Contains(h.errb.String(), want) {
			t.Errorf("lacks %q:\n%s", want, h.errb)
		}
	}
}

func TestTrustFullShowsTheWholeText(t *testing.T) {
	h := newHarness(t)
	org := h.exampleOrg()
	testutil.WriteFile(t, filepath.Join(org, "prompts", "frontend.md"), strings.Repeat("a line\n", 60)+"the last line\n")
	h.useOrg(org)
	h.run("trust", "frontend")
	for _, want := range []string{"CUT HERE", "ccshelf trust frontend --full", "Full text: "} {
		if !strings.Contains(h.out.String(), want) {
			t.Errorf("lacks %q:\n%s", want, h.out)
		}
	}
	h.run("trust", "frontend", "--full")
	if !strings.Contains(h.out.String(), "| the last line\n") || strings.Contains(h.out.String(), "CUT HERE") {
		t.Errorf("--full cut the text:\n%s", h.out)
	}
	if code := h.run("trust", "--project", "--full"); code != ui.ExitUsage {
		t.Errorf("--project --full: code %d", code)
	}
}

func TestTrustProjectListsFilesAndChanges(t *testing.T) {
	h := newHarness(t)
	h.writeConfig("[trust]\ntrust_project_profiles = true\n")
	dir := filepath.Join(h.cwd, ".ccshelf")
	team := "name = \"team\"\ndescription = \"d\"\n"
	testutil.WriteFile(t, filepath.Join(dir, "profiles", "team.toml"), team)
	testutil.WriteFile(t, filepath.Join(dir, "profiles", "old.toml"), strings.Replace(team, "team", "old", 1))
	testutil.WriteFile(t, filepath.Join(dir, "notes.md"), "n\n")
	h.prompt = ui.NewScripted("yes")
	h.mustRun("trust", "--project")
	for _, want := range []string{"Profiles: old, team\n", "Files:\n", "  profiles/team.toml (", "  notes.md (2 bytes)"} {
		if !strings.Contains(h.out.String(), want) {
			t.Errorf("lacks %q:\n%s", want, h.out)
		}
	}
	testutil.WriteFile(t, filepath.Join(dir, "profiles", "team.toml"), team+"owner = \"me\"\n")
	testutil.WriteFile(t, filepath.Join(dir, "profiles", "web.toml"), strings.Replace(team, "team", "web", 1))
	if err := os.Rename(filepath.Join(dir, "profiles", "old.toml"), filepath.Join(t.TempDir(), "old.toml")); err != nil {
		t.Fatal(err)
	}
	h.prompt = ui.NewScripted("no")
	if code := h.run("trust", "--project"); code != ui.ExitTrust {
		t.Fatalf("code %d", code)
	}
	for _, want := range []string{"  changed   profiles/team.toml", "  new       profiles/web.toml", "  removed   profiles/old.toml", "  unchanged notes.md"} {
		if !strings.Contains(h.out.String(), want) {
			t.Errorf("lacks %q:\n%s", want, h.out)
		}
	}
	// The list is a cache: without it, the review says what it does not know.
	cdir, err := cache.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.WriteState(cdir, projectFilesName, []byte("broken")); err != nil {
		t.Fatal(err)
	}
	h.prompt = ui.NewScripted("no")
	h.run("trust", "--project")
	if !strings.Contains(h.out.String(), "The earlier file list is not available") || !strings.Contains(h.out.String(), "  profiles/web.toml") {
		t.Errorf("%s", h.out)
	}
}

func TestTrustProjectSanitizesFileNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not allow these file names")
	}
	h := newHarness(t)
	h.writeConfig("[trust]\ntrust_project_profiles = true\n")
	testutil.WriteFile(t, filepath.Join(h.cwd, ".ccshelf", "a\nok: trusted\x1b[2J"+strings.Repeat("z", 120)), "x")
	h.run("trust", "--project")
	if s := h.out.String(); strings.Contains(s, "\nok:") || strings.Contains(s, "\x1b") || strings.Contains(s, "\nz") {
		t.Errorf("a file name forged output: %q", s)
	}
}
