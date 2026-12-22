// Package filelock serializes ccshelf processes that change the same file. It
// takes an exclusive operating-system lock (flock on Unix, LockFileEx on
// Windows) on a separate lock file, which is created with mode 0600 and never
// deleted. The kernel drops the lock when the holder exits for any reason.
// Thus a crash leaves nothing to expire, two processes can never both take
// over a stale lock, and a release can never remove a newer holder's lock.
package filelock

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"sync"
	"time"
)

// ErrLocked means that another holder has the lock.
var ErrLocked = errors.New("the lock is held by another process")

// pollInterval is the time between two attempts of Acquire.
const pollInterval = 10 * time.Millisecond

// TryAcquire takes the lock on the file at path without waiting. It returns
// ErrLocked when another holder has it. It refuses a symlink at path. The
// directory of path must exist. The returned release function is idempotent.
func TryAcquire(path string) (release func(), err error) {
	fi, serr := os.Lstat(path) //nolint:gosec // the caller names its own lock file
	if serr == nil && !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("the lock file %s is not a regular file", path)
	} else if serr != nil && !errors.Is(serr, fs.ErrNotExist) {
		return nil, fmt.Errorf("inspecting the lock file %s: %w", path, serr)
	}
	f, err := openLockFile(path)
	if err != nil {
		return nil, fmt.Errorf("opening the lock file %s: %w", path, err)
	}
	if err := lockFile(f); err != nil {
		_ = f.Close()
		if errors.Is(err, errWouldBlock) {
			return nil, ErrLocked
		}
		return nil, fmt.Errorf("locking %s: %w", path, err)
	}
	// The PID is best-effort diagnostic metadata; the kernel lock is authoritative.
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = unlockFile(f)
			_ = f.Close()
		})
	}, nil
}

// Acquire is TryAcquire that waits up to wait for another holder. It returns
// ErrLocked when the time is over, and the error of ctx when ctx ends first.
func Acquire(ctx context.Context, path string, wait time.Duration) (release func(), err error) {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	tick := time.NewTicker(pollInterval)
	defer tick.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		release, err := TryAcquire(path)
		if !errors.Is(err, ErrLocked) {
			return release, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return nil, ErrLocked
		case <-tick.C:
		}
	}
}

// renameWait is how long Rename retries while a file is open elsewhere.
const renameWait = 2 * time.Second

// Rename is os.Rename that tries again for a short time while another process
// has a file open. Readers take no lock, and Windows refuses to replace a file
// that a reader has open.
func Rename(from, to string) error {
	deadline := time.Now().Add(renameWait)
	for {
		err := os.Rename(from, to)
		if err == nil || !renameBusy(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(pollInterval)
	}
}
