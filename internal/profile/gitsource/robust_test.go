package gitsource

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// gitScript writes a shell script to use as Options.GitPath.
func gitScript(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	p := filepath.Join(t.TempDir(), "git-script")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil { //nolint:gosec // a test script
		t.Fatal(err)
	}
	return p
}

// A helper that git started (git-remote-https, ssh) holds the output pipes. It
// must not keep a call blocked after the context has ended.
func TestGitCallIsBoundedWhenAHelperHoldsThePipes(t *testing.T) {
	s, err := New(Options{URL: "https://h/r", Ref: "v1", CacheDir: t.TempDir(), GitPath: gitScript(t, "sleep 15 &\nwait\n")})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = s.git(ctx, t.TempDir(), "", "ls-remote")
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("the call took %s with a 200ms context", d)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want a deadline error", err)
	}
}

// git that succeeds and leaves a helper behind (an ssh master connection) has
// given all of its output, so the call succeeds.
func TestGitCallSucceedsWhenAHelperStays(t *testing.T) {
	s, err := New(Options{URL: "https://h/r", Ref: "v1", CacheDir: t.TempDir(), GitPath: gitScript(t, "sleep 15 &\necho answer\n")})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out, err := s.git(context.Background(), t.TempDir(), "", "ls-remote")
	if err != nil || out != "answer\n" {
		t.Errorf("out = %q, err = %v", out, err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("the call took %s", d)
	}
}

// The script stands for two gits at once: one whose default object format is
// SHA-256 unless the setting says otherwise (Git 3.0, or the user's
// init.defaultObjectFormat), and one older than 2.29, which stops on
// --object-format.
func TestSHA1CommitWithAnotherDefaultObjectFormat(t *testing.T) {
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	f := newFixture(t)
	sha := f.seed()
	if len(sha) != 40 {
		t.Skip("the test repository is not SHA-1")
	}
	gp := gitScript(t, `init=; pinned=
for a in "$@"; do
  case "$a" in
    init) init=1 ;;
    init.defaultObjectFormat=sha1) pinned=1 ;;
    --object-format=*) echo "error: unknown option $a" >&2; exit 129 ;;
  esac
done
if [ -n "$init" ] && [ -z "$pinned" ]; then GIT_DEFAULT_HASH=sha256; export GIT_DEFAULT_HASH; fi
exec '`+real+`' "$@"
`)
	s, err := New(Options{URL: f.url(), Ref: sha, CacheDir: f.cache, RequirePin: true, AllowLocal: true, GitPath: gp})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// The settings must be on every platform, also where the script cannot run.
func TestHardeningPinsTheRepositoryFormat(t *testing.T) {
	s, err := New(Options{URL: "https://h/r", Ref: "v1", CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"init.defaultObjectFormat=sha1", "init.defaultRefFormat=files"} {
		if !slices.Contains(s.hardening(), want) {
			t.Errorf("no %s in %v", want, s.hardening())
		}
	}
}

func TestBadComponentRefusesWindowsNamesOfDotGit(t *testing.T) {
	for _, c := range []string{".git", ".GIT", ".git.", ".git ", ".git. .", "git~1", "GIT~1", "git~12", "git~1.", "...", ".. "} {
		if !badComponent(c) {
			t.Errorf("%q was accepted", c)
		}
	}
	for _, c := range []string{".gitignore", ".github", "git", "git~", "git~1a", "agit~1", "a.git", "x.", "...a"} {
		if badComponent(c) {
			t.Errorf("%q was refused", c)
		}
	}
}

func TestPrepareRefusesAShortNameOfDotGit(t *testing.T) {
	f := newFixture(t)
	f.write("profiles/base.toml", baseProfile)
	f.write("git~2/commondir", "../elsewhere\n")
	sha := f.commit("short name")
	err := f.source(sha, "").Prepare(context.Background())
	if !errors.Is(err, ErrHygiene) || !strings.Contains(err.Error(), "git~2") {
		t.Fatalf("err = %v, want a hygiene error", err)
	}
}
