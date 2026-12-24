//go:build !windows

package gitsource

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestGitEndsBeforeTheInterruptArrives: Ctrl+C can end git before ccshelf sees
// the signal. That is an interruption, not a git failure.
func TestGitEndsBeforeTheInterruptArrives(t *testing.T) {
	dir := t.TempDir()
	git := filepath.Join(dir, "git")
	if err := os.WriteFile(git, []byte("#!/bin/sh\nkill -INT $$\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := &Source{opts: Options{GitPath: git}}
	for _, canceled := range []bool{true, false} {
		ctx, cancel := context.WithCancel(context.Background())
		cmdErr := make(chan error, 1)
		go func() {
			_, err := s.run(ctx, dir, "", nil, 100, "version")
			cmdErr <- err
		}()
		if canceled {
			time.Sleep(100 * time.Millisecond)
			cancel()
		}
		if err := <-cmdErr; err == nil || errors.Is(err, context.Canceled) != canceled {
			t.Errorf("canceled %v: %v", canceled, err)
		}
		cancel()
	}
}
