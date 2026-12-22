package scaffold

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestReleaseTagSkipsGaps runs the script of release.yml with a fake gh: the
// next tag follows the highest one, also when an earlier tag was deleted.
func TestReleaseTagSkipsGaps(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the script runs on the Linux or macOS runner")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	plan, err := Build(Empty(), baseParams())
	if err != nil {
		t.Fatal(err)
	}
	_, script, ok := strings.Cut(string(entryOf(t, plan, ".github/workflows/release.yml").Content), "run: |\n")
	if !ok {
		t.Fatal("no run block")
	}
	script = strings.ReplaceAll(script, "\n          ", "\n")
	for _, tc := range []struct{ name, suffixes, want string }{
		{"no tag", "", "1"},
		{"gap", "2", "3"},
		{"two digits", "9 10 1", "11"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			gh := "#!/bin/sh\ncase \"$*\" in *matching-refs*) p=${3##*/tags/}; for n in " + tc.suffixes + "; do echo \"refs/tags/$p$n\"; done ;; esac\n"
			if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(gh), 0o700); err != nil { //nolint:gosec // a test double
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-c", script) //nolint:gosec // the generated script
			cmd.Env = []string{"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"), "SERVER_URL=https://example.invalid", "REPO=o/r", "COMMIT=abc"}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if !strings.Contains(string(out), "."+tc.want+" at abc") {
				t.Errorf("got %s, want suffix %s", out, tc.want)
			}
		})
	}
}
