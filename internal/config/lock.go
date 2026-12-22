package config

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/yorch/ccshelf/internal/filelock"
)

// lockWait is how long Lock waits for another process. It is a variable so
// that tests do not wait.
var lockWait = 15 * time.Second

// ErrLocked is the error of Lock when another ccshelf process holds the lock
// for longer than the wait.
var ErrLocked = errors.New("another ccshelf process is changing the configuration file")

// LockPath returns the name of the lock file kept next to path.
func LockPath(path string) string { return path + ".lock" }

// Lock takes the exclusive lock that every ccshelf command holds while it
// replaces the configuration file at path. A command that asks nothing takes
// it before it reads the file, so that parallel commands build on each other.
// A command that prompts takes it only for the write, and SaveChecked then
// finds a change made while the prompt was open. Never hold it across a prompt.
//
// The lock is advisory: an editor does not take it. Lock waits a bounded time
// and stops when ctx ends. It creates the directory of path. When path is a
// symlink or not a regular file, Lock takes no lock and creates nothing,
// because SaveChecked, SaveRawChecked and CreateNew never replace such a file.
func Lock(ctx context.Context, path string) (release func(), err error) {
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		return func() {}, nil
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("checking %s: %w", path, err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("creating %s: %w", dir, err)
	}
	release, err = filelock.Acquire(ctx, LockPath(path), lockWait)
	if errors.Is(err, filelock.ErrLocked) {
		return nil, fmt.Errorf("%w (%s)", ErrLocked, path)
	}
	return release, err
}
