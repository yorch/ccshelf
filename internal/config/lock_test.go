package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestLockIsBoundedAndExclusive(t *testing.T) {
	old := lockWait
	lockWait = 30 * time.Millisecond
	t.Cleanup(func() { lockWait = old })
	// The directory does not exist yet, as before the first account add.
	path := filepath.Join(t.TempDir(), "new", "config.toml")
	rel, err := Lock(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(context.Background(), path); !errors.Is(err, ErrLocked) {
		t.Fatalf("second lock: %v, want ErrLocked", err)
	}
	rel()
	rel, err = Lock(context.Background(), path)
	if err != nil {
		t.Fatalf("after the release: %v", err)
	}
	rel()
}

// A linked configuration is never replaced, so no lock file appears next to
// the link or its target.
func TestLockLeavesALinkedFileAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating links needs privileges on Windows")
	}
	target := filepath.Join(t.TempDir(), "real.toml")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "config.toml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	rel, err := Lock(context.Background(), link)
	if err != nil {
		t.Fatal(err)
	}
	rel()
	for _, p := range []string{LockPath(link), LockPath(target)} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s was created", p)
		}
	}
}
