package gitsource

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestPrepareAsideLeavesTheCacheAlone(t *testing.T) {
	f := newFixture(t)
	first := f.seed()
	f.git("tag", "v1")
	f.write("ccshelf.toml", "[protect]\nplugins = [\"audit@acme\"]\n")
	second := f.commit("two")
	f.git("tag", "v2")
	ctx := context.Background()

	cached := func() []string {
		t.Helper()
		c, err := f.source("v1", "").CachedCommits()
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	aside := func(ref, commit string) (*Source, func(bool)) {
		t.Helper()
		s := f.source(ref, "")
		settle, err := s.PrepareAside(ctx, commit)
		if err != nil {
			t.Fatal(err)
		}
		return s, settle
	}
	leftovers := func() []string {
		t.Helper()
		m, err := filepath.Glob(filepath.Join(f.cache, "*", ".tmp-*"))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}

	if err := f.source("v1", "").Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	// The cached checkout is old, so any use would show.
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(CheckoutDir(f.cache, f.url(), first), past, past); err != nil {
		t.Fatal(err)
	}

	s, settle := aside("v2", "")
	if oc, found := s.OrgConfig(); s.Commit() != second || !found || !slices.Equal(oc.Protect.Plugins, []string{"audit@acme"}) {
		t.Errorf("commit %s, org config %v %v", s.Commit(), oc, found)
	}
	if got := cached(); !slices.Equal(got, []string{first}) {
		t.Errorf("cached during the comparison: %v", got)
	}
	settle(false)
	settle(true) // only the first call counts
	if got := cached(); !slices.Equal(got, []string{first}) || len(leftovers()) != 0 {
		t.Errorf("cached after a refusal: %v, left over %v", got, leftovers())
	}

	_, settle = aside("v2", "")
	settle(true)
	if got := cached(); !slices.Equal(got, []string{second, first}) || len(leftovers()) != 0 {
		t.Errorf("cached after a write: %v, left over %v", got, leftovers())
	}
	// The kept checkout passes the verification with no network, and one that
	// is cached already is no problem.
	if err := f.source("v2", "").PrepareCached(ctx, second); err != nil {
		t.Error(err)
	}
	_, settle = aside("v1", first)
	settle(true)
	if got := cached(); !slices.Equal(got, []string{first, second}) {
		t.Errorf("cached: %v", got)
	}
}

func TestPeekKeepsTheLastUse(t *testing.T) {
	f := newFixture(t)
	sha := f.seed()
	f.git("tag", "v1")
	s := f.source("v1", "")
	if err := s.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	dir := CheckoutDir(f.cache, f.url(), sha)
	past := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(dir, past, past); err != nil {
		t.Fatal(err)
	}
	s.opts.Peek = true
	if err := s.PrepareCached(context.Background(), sha); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(dir); err != nil || !fi.ModTime().Equal(past) {
		t.Errorf("the last use changed: %v %v", fi.ModTime(), err)
	}
}

func TestMissingRefDiffersFromAnUnreachableRemote(t *testing.T) {
	f := newFixture(t)
	f.seed()
	f.git("tag", "v1")
	sources := map[string]func() *Source{
		"tag":    func() *Source { return f.source("v9.9.9", "") },
		"commit": func() *Source { return f.source("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "") },
		"branch": func() *Source { return f.branchSource("nope") },
	}
	for name, src := range sources {
		if _, err := src().PrepareAside(context.Background(), ""); !errors.Is(err, ErrRefNotFound) {
			t.Errorf("%s: %v, want ErrRefNotFound", name, err)
		}
	}
	if err := os.Rename(f.origin, f.origin+"-gone"); err != nil {
		t.Fatal(err)
	}
	for name, src := range sources {
		if _, err := src().PrepareAside(context.Background(), ""); err == nil || errors.Is(err, ErrRefNotFound) {
			t.Errorf("%s with the remote gone: %v", name, err)
		}
	}
}
