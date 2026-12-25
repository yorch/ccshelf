package trust

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// maxStateFile bounds the lockfile and the project trust file.
const maxStateFile = 4 << 20

// readStateFile reads a small regular file without following a symlink. A
// missing file returns an error that satisfies errors.Is(err, fs.ErrNotExist).
func readStateFile(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	// The directory must be ours and closed to others, like the file below
	// (SR4). A missing directory means a missing file, handled above.
	if di, derr := os.Stat(filepath.Dir(path)); derr == nil {
		if err := checkDirOwner(di); err != nil {
			return nil, fmt.Errorf("directory %s: %w", filepath.Dir(path), err)
		}
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a symlink, so ccshelf refuses to follow it", path)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	f, err := openNoFollow(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if err := checkFileOwner(st); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxStateFile+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxStateFile {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, maxStateFile)
	}
	return b, nil
}

// ensureStateDir creates dir with mode 0700 and checks it is a directory that
// only the user can write to. A symlinked directory (a dotfiles manager) is
// accepted; the state file itself is never followed.
func ensureStateDir(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", filepath.Dir(dir), err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("inspecting %s: %w", dir, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	if err := checkDirOwner(fi); err != nil {
		return fmt.Errorf("directory %s: %w", dir, err)
	}
	return nil
}

// writeStateFile atomically replaces path with data (mode 0600, directory
// 0700): exclusive-create temporary file in the same directory, fsync, rename.
func writeStateFile(path string, data []byte) error {
	if len(data) > maxStateFile {
		return fmt.Errorf("refusing to write %d bytes to %s", len(data), path)
	}
	dir := filepath.Dir(path)
	if err := ensureStateDir(dir); err != nil {
		return err
	}
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symlink, so ccshelf refuses to write through it", path)
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", path)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return fmt.Errorf("generating a temporary name: %w", err)
	}
	tmp := filepath.Join(dir, "."+filepath.Base(path)+"."+hex.EncodeToString(rnd[:])+".tmp")
	f, err := openNoFollow(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("creating a temporary file: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("writing %s: %w", tmp, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("syncing %s: %w", tmp, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("closing %s: %w", tmp, err)
	}
	if err := renameRetry(tmp, path, os.Rename); err != nil {
		return fmt.Errorf("replacing %s: %w", path, err)
	}
	ok = true
	return nil
}

// renameWait is how long renameRetry tries.
const renameWait = 2 * time.Second

// renameRetry calls rename again for a short time while the error says that
// another process has a file open (renameBusy). Readers of a state file take
// no lock, and Windows refuses to replace a file that a reader has open.
func renameRetry(from, to string, rename func(from, to string) error) error {
	deadline := time.Now().Add(renameWait)
	for {
		err := rename(from, to)
		if err == nil || !renameBusy(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// lockWait is how long lockState waits for another process.
const lockWait = 15 * time.Second

// errLocked is returned by tryLock when another holder has the lock.
var errLocked = errors.New("lock is held")

// lockState takes an exclusive advisory lock next to path (path + ".lock",
// mode 0600, never removed) so that two ccshelf processes cannot interleave
// reload, modify and rename on the same state file. The lock is an operating
// system lock (flock, or LockFileEx on Windows), so a crashed holder never
// leaves a stale lock behind. The returned function releases it.
func lockState(path string) (func(), error) { return lockStateFor(path, lockWait) }

// lockStateFor is lockState with another time limit.
func lockStateFor(path string, wait time.Duration) (func(), error) {
	if err := ensureStateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	lp := path + ".lock"
	f, err := openNoFollow(lp, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening lock file %s: %w", lp, err)
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("lock file %s is not a regular file", lp)
	}
	if err := checkFileOwner(st); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock file %s: %w", lp, err)
	}
	deadline := time.Now().Add(wait)
	for {
		err := tryLock(f)
		if err == nil {
			break
		}
		if !errors.Is(err, errLocked) {
			_ = f.Close()
			return nil, fmt.Errorf("locking %s: %w", lp, err)
		}
		if time.Now().After(deadline) {
			_ = f.Close()
			return nil, fmt.Errorf("another ccshelf process holds %s. Try again", lp)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return func() {
		_ = unlock(f)
		_ = f.Close()
	}, nil
}
