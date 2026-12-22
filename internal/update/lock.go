package update

import (
	"errors"
	"path/filepath"

	"github.com/yorch/ccshelf/internal/filelock"
)

// LockName is the lock file in the cache directory.
const LockName = "update.lock"

// ErrLocked means another ccshelf process is updating right now.
var ErrLocked = errors.New("another ccshelf update is in progress")

// AcquireLock takes the update lock in dir, on the file LockName. It does not
// wait: a second update fails with ErrLocked. See the filelock package for how
// the lock behaves after a crash. The returned release function is idempotent.
func AcquireLock(dir string) (release func(), err error) {
	release, err = filelock.TryAcquire(filepath.Join(dir, LockName))
	if errors.Is(err, filelock.ErrLocked) {
		return nil, ErrLocked
	}
	return release, err
}
