package gitsource

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// PrepareAside is Prepare for a command that only compares: the checkout goes
// into a private temporary folder, so the cache stays as it is. The commit
// that a later run falls back to without network access therefore does not
// change. With a commit, it is PrepareAt, and it resolves no ref.
//
// Without an error, the caller must call settle when it is done. settle(true)
// moves the checkout into the cache as the most recently used one, and
// settle(false) deletes it. Only the first call counts. Do not use s after
// that, and do not use s from several goroutines. A folder that a killed
// process left behind is removed by cache.PruneDir.
func (s *Source) PrepareAside(ctx context.Context, commit string) (settle func(keep bool), err error) {
	base, err := s.cacheBase()
	if err != nil {
		return nil, err
	}
	urlDir := filepath.Dir(CheckoutDir(base, s.opts.URL, strings.Repeat("0", 40)))
	if err := os.Mkdir(urlDir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("creating %s: %w", urlDir, err)
	}
	if fi, err := os.Lstat(urlDir); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("cache path %s is not a plain directory", urlDir)
	}
	aside, err := os.MkdirTemp(urlDir, ".tmp-")
	if err != nil {
		return nil, fmt.Errorf("creating a temporary checkout: %w", err)
	}
	discard := func() {
		_ = os.RemoveAll(aside)
		_ = os.Remove(urlDir) // only succeeds when it is empty
	}
	s.opts.CacheDir = aside
	if commit != "" {
		err = s.PrepareAt(ctx, commit)
	} else {
		err = s.Prepare(ctx)
	}
	if err != nil {
		discard()
		return nil, err
	}
	sha, settled := s.Commit(), false
	return func(keep bool) {
		if settled {
			return
		}
		settled = true
		if keep {
			final := CheckoutDir(base, s.opts.URL, sha)
			// A failure is harmless: either the commit is cached already, or
			// the next run fetches it. Every use verifies the checkout.
			_ = os.Rename(CheckoutDir(aside, s.opts.URL, sha), final)
			now := time.Now()
			_ = os.Chtimes(final, now, now)
		}
		discard()
	}, nil
}
