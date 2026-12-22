//go:build windows

package claude

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/yorch/ccshelf/internal/testutil"
)

// TestDetachedHelper is the child (starts a detached grandchild and exits) and
// the grandchild (writes the file after the child ended) of the test below.
func TestDetachedHelper(t *testing.T) {
	file := os.Getenv("CCSHELF_DETACHED_FILE")
	switch os.Getenv("CCSHELF_DETACHED_ROLE") {
	case "child":
		cmd := exec.Command(os.Args[0], "-test.run=^TestDetachedHelper$")
		cmd.Env = testutil.Environ(map[string]string{"CCSHELF_DETACHED_ROLE": "grandchild"})
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
	case "grandchild":
		time.Sleep(2 * time.Second)
		if err := os.WriteFile(file, []byte("ok"), 0o600); err != nil {
			t.Fatal(err)
		}
	default:
		t.Skip("helper for TestDetachedProcessOutlivesClaude")
	}
}

// A process that claude left running survives the end of the launcher's job,
// as it does under plain claude.
func TestDetachedProcessOutlivesClaude(t *testing.T) {
	file := filepath.Join(t.TempDir(), "done")
	env := testutil.Environ(map[string]string{"CCSHELF_DETACHED_ROLE": "child", "CCSHELF_DETACHED_FILE": file})
	if code, err := spawnForeground(os.Args[0], []string{"-test.run=^TestDetachedHelper$"}, env); err != nil || code != 0 {
		t.Fatalf("%d %v", code, err)
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(file); err == nil {
			return
		}
	}
	t.Fatal("the detached process was killed when claude ended")
}
