package orgcmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/ui"
)

// TestLintGitHubPaths: GitHub finds the file of an annotation from the root of
// the checkout, so a root below it needs its folder in the path.
func TestLintGitHubPaths(t *testing.T) {
	top := filepath.Dir(copyExample(t)) // holds org/
	write(t, top, "org/profiles/bad.toml", "name = \"bad\"\nnope = 1\n")
	root := filepath.Join(top, "org")
	for _, tc := range []struct {
		name, root, workspace, cwd, want string
	}{
		{"workspace above the root", root, top, t.TempDir(), "file=org/profiles/bad.toml"},
		{"workspace is the root", root, root, top, "file=profiles/bad.toml"},
		{"working directory of the Action", "", top, root, "file=org/profiles/bad.toml"},
		{"no workspace", root, "", top, "file=org/profiles/bad.toml"},
		{"workspace elsewhere", root, t.TempDir(), top, "file=org/profiles/bad.toml"},
		{"neither contains the root", root, "", filepath.Join(root, "mcp"), "file=profiles/bad.toml"},
		// The base contains the file but not the root (S5).
		{"working directory below the root", root, "", filepath.Join(root, "profiles"), "file=profiles/bad.toml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, tc.root)
			h.cwd = tc.cwd
			h.env.Getenv = func(k string) string {
				if k == "GITHUB_WORKSPACE" {
					return tc.workspace
				}
				return ""
			}
			r := h.run("lint", "--format", "github")
			if r.code != ui.ExitFailure || !strings.Contains(r.out, "::error "+tc.want+",") {
				t.Errorf("exit %d, want %s in\n%s", r.code, tc.want, r.out)
			}
			// The other formats name the path in the org data repo.
			if r := h.run("lint"); !strings.Contains(r.out, "profiles/bad.toml") || strings.Contains(r.out, "org/profiles/bad.toml") {
				t.Errorf("text format:\n%s", r.out)
			}
		})
	}
}
