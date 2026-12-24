package launcher

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/testutil"
)

// TestBashCompletionWithoutPackage loads the script in a bash that has no
// bash-completion package, and presses Tab as bash does: it sets the COMP_
// variables and calls the completion function.
func TestBashCompletionWithoutPackage(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("needs bash")
	}
	h := newHarness(t)
	h.mustRun("completion", "bash")
	script := filepath.Join(t.TempDir(), "completion.sh")
	testutil.WriteFile(t, script, h.out.String())

	for _, tc := range []struct {
		name, line, words string
		// asked is what the script asks ccshelf to complete.
		asked, reply string
	}{
		{"word", "ccshelf run mi", "ccshelf run mi", "__complete run mi", "mine"},
		{"empty word", "ccshelf run ", "ccshelf run ''", "__complete run ", "mine work"},
		{"flag with a value", "ccshelf --account=wo", "ccshelf --account = wo", "__complete --account=wo", "work"},
		{"flag without a value", "ccshelf --account=", "ccshelf --account =", "__complete --account=", "mine work"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// compopt works only inside a real completion, so it is a stub.
			prog := `
. "$1"
compopt() { :; }
ccshelf() { printf '%s' "$*" >"` + script + `.asked"; printf 'mine\nwork\n:4\n'; }
COMP_WORDS=(` + tc.words + `) COMP_CWORD=$((${#COMP_WORDS[@]} - 1)) COMP_LINE="$2" COMP_POINT=${#2} COMP_TYPE=9
__start_ccshelf
echo "${COMPREPLY[*]}"
`
			cmd := exec.Command(bash, "--noprofile", "--norc", "-c", prog, "bash", script, tc.line)
			var out, errb bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &errb
			if err := cmd.Run(); err != nil || errb.Len() > 0 {
				t.Fatalf("%v, stderr %q", err, errb.String())
			}
			if got := strings.TrimSpace(out.String()); got != tc.reply {
				t.Errorf("reply %q, want %q", got, tc.reply)
			}
			if got := mustRead(t, script+".asked"); got != tc.asked {
				t.Errorf("asked %q, want %q", got, tc.asked)
			}
		})
	}
}
