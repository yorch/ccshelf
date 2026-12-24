package orgcmd

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/testutil"
)

func TestCatalogInitRepinFlow(t *testing.T) {
	h := newHarness(t, "")
	dir := filepath.Join(h.cwd, "org")
	args := []string{"catalog", "init", dir, "--marketplace-name", "acme", "--platform-owners", "@acme/platform", "--yes"}
	if r := h.run(args...); r.code != 0 {
		t.Fatalf("%d\n%s", r.code, r.err)
	}
	r := h.run(args...)
	if strings.Contains(r.out, "everything is already set up") || !strings.Contains(r.out, "todo:") || !strings.Contains(r.out, "validate.yml") {
		t.Errorf("unpinned re-run:\n%s", r.out)
	}
	pinned := append(args[:len(args):len(args)], "--ccshelf-ref", testSHA, "--ccshelf-version", "v0.1.0")
	r = h.run(append(pinned[:len(pinned):len(pinned)], "--dry-run")...)
	if !strings.Contains(r.out, "overwrite") || !strings.Contains(read(t, dir, ".github/workflows/validate.yml"), "Refuse to run") {
		t.Errorf("dry run:\n%s", r.out)
	}
	r = h.run(pinned...)
	if r.code != 0 || strings.Contains(read(t, dir, ".github/workflows/validate.yml"), "Refuse to run") {
		t.Errorf("re-pin: %d\n%s\n%s", r.code, r.out, r.err)
	}
}

func TestCatalogInitMovesAPin(t *testing.T) {
	h := newHarness(t, "")
	dir := filepath.Join(h.cwd, "org")
	pin := func(sha, version string) result {
		return h.run("catalog", "init", dir, "--marketplace-name", "acme", "--platform-owners", "@acme/platform", "--yes", "--ccshelf-ref", sha, "--ccshelf-version", version)
	}
	pin(testSHA, "v0.1.0")
	next := strings.Repeat("d", 40)
	r := pin(next, "v0.2.0")
	wf := read(t, dir, ".github/workflows/validate.yml")
	if r.code != 0 || strings.Contains(r.out, "nothing to do") || !strings.Contains(wf, next) {
		t.Fatalf("%d\n%s\n%s", r.code, r.out, r.err)
	}
	for _, f := range []string{"validate", "catalog"} {
		p := filepath.Join(dir, ".github", "workflows", f+".yml")
		if err := os.WriteFile(p, []byte(read(t, dir, ".github/workflows/"+f+".yml")+"# mine\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r = pin(testSHA, "v0.3.0")
	if r.code != 0 || strings.Contains(r.out, "nothing to do") || !strings.Contains(r.out, "the ccshelf pin was NOT changed in .github/workflows/validate.yml and .github/workflows/catalog.yml") {
		t.Errorf("%d\n%s\n%s", r.code, r.out, r.err)
	}
	if r = pin(next, "v0.2.0"); !strings.Contains(r.out, "nothing to do") {
		t.Errorf("the requested pin is there already:\n%s", r.out)
	}
}

func TestCatalogInitUnpinnedStepsDoNotRepeat(t *testing.T) {
	h := newHarness(t, "")
	r := h.run("catalog", "init", filepath.Join(h.cwd, "org"), "--profiles-only", "--platform-owners", "@acme/platform", "--yes")
	_, steps, _ := strings.Cut(r.out, "next steps:")
	if r.code != 0 || strings.Count(steps, "validate.yml") != 1 {
		t.Errorf("%d\n%s", r.code, r.out)
	}
}

func TestCatalogInitMissingFlagsMessage(t *testing.T) {
	h := newHarness(t, "")
	r := h.run("catalog", "init", filepath.Join(h.cwd, "org"))
	for _, want := range []string{"missing required flags ", "--marketplace-name: ", "--platform-owners: ", "--yes: "} {
		if r.code != 2 || !strings.Contains(r.err, want) {
			t.Errorf("no %q in %d %s", want, r.code, r.err)
		}
	}
}

func TestCatalogInitNotesASubdirectory(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	h := newHarness(t, "")
	if out, err := exec.CommandContext(context.Background(), "git", "-C", h.cwd, "init", "-q").CombinedOutput(); err != nil { //nolint:gosec // a test repository
		t.Fatalf("%v %s", err, out)
	}
	dir := filepath.Join(h.cwd, "tools", "claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if r := h.run(initArgs(dir, "--dry-run")...); !strings.Contains(r.out, "GitHub ignores") {
		t.Errorf("no note:\n%s", r.out)
	}
	if r := h.run(initArgs(h.cwd, "--dry-run")...); strings.Contains(r.out, "GitHub ignores") {
		t.Errorf("note at the root:\n%s", r.out)
	}
}

func TestSearchNamesTheUntrustedSource(t *testing.T) {
	org := copyExample(t)
	h := newHarness(t, "")
	h.catalog = func(context.Context, *clicore.Context) (*clicore.CatalogData, error) {
		return &clicore.CatalogData{Root: org, Source: "git https://example.com/acme/data.git at 1a2b3c4d5e6f", Untrusted: true}, nil
	}
	for _, args := range [][]string{{"search", "kit"}, {"recommend", "--dir", project(t)}} {
		r := h.run(args...)
		if r.code != 0 || !strings.Contains(r.err, "you trust nothing from this source") || !strings.Contains(r.err, "ccshelf trust <profile>") {
			t.Errorf("%v: %d %s", args, r.code, r.err)
		}
		j := h.run(append([]string{"--json"}, args...)...)
		if _, data := decode(t, j.out); data["untrusted"] != true || strings.Contains(j.err, "note:") {
			t.Errorf("%v --json: %v\n%s", args, data, j.err)
		}
	}
}

func TestDoctorInstalledBundleIsListed(t *testing.T) {
	root := copyExample(t)
	h := newHarness(t, root)
	h.g.ClaudePath = testutil.BuildFakeClaude(t)
	plugins := testutil.PluginsFile(t, "profile-frontend@acme")
	h.env.Environ = func() []string { return []string{"FAKE_CLAUDE_PLUGINS=" + plugins, "PATH=" + os.Getenv("PATH")} }
	r := h.run("doctor", "--installed")
	if r.code != 0 || strings.Contains(r.out, "no longer lists") {
		t.Errorf("%d\n%s\n%s", r.code, r.out, r.err)
	}
}
