package trust

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yorch/ccshelf/internal/profile"
)

// What Accept stores must be readable by the next command. A legal profile can
// have controls much larger than 64 KiB.
func TestAcceptLargeControlsRoundTrips(t *testing.T) {
	var plugins, env strings.Builder
	plugins.WriteString("name = \"big\"\n[plugins]\nexclude = [\n")
	for i := 0; i < 4000; i++ {
		fmt.Fprintf(&plugins, "\"plugin-with-a-long-name-%05d@acme\",\n", i)
	}
	plugins.WriteString("]\n")
	// "<" takes six bytes in the controls text
	env.WriteString("name = \"big\"\n[session.env]\n")
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&env, "V%d_REF = \"%s\"\n", i, strings.Repeat("<", profile.MaxEnvValueSize))
	}
	for name, body := range map[string]string{"plugins": plugins.String(), "env": env.String()} {
		t.Run(name, func(t *testing.T) {
			if len(body) > profile.MaxManifestSize {
				t.Fatalf("the test manifest has %d bytes", len(body))
			}
			org := orgTree(t)
			put(t, org, "profiles/big.toml", body)
			s := newStore(t)
			small, big := resolve(t, "dev", gitLike(org, "v1", sha1)), resolve(t, "big", gitLike(org, "v1", sha1))
			if err := accept(s, small); err != nil {
				t.Fatal(err)
			}
			if err := accept(s, big); err != nil {
				t.Fatal(err)
			}
			again, err := Open(s.Path())
			if err != nil {
				t.Fatalf("the lockfile cannot be read after Accept: %v", err)
			}
			for _, r := range []*profile.Resolved{small, big} {
				if v := again.Check(r); v.State != Trusted {
					t.Errorf("%s: %s", r.Name, v.State)
				}
			}
			if err := again.Revoke("big", ""); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestMaxControlsTextCoversEveryManifest(t *testing.T) {
	if maxControlsText < 6*profile.MaxManifestSize {
		t.Errorf("maxControlsText = %d is less than six times MaxManifestSize", maxControlsText)
	}
}

// A record that would not be readable is not written, and it changes neither
// the file nor the store.
func TestSaveRefusesWhatOpenWouldRefuse(t *testing.T) {
	org := orgTree(t)
	s := newStore(t)
	r := resolve(t, "dev", gitLike(org, "v1", sha1))
	if err := accept(s, r); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	bad := s.List()[0]
	bad.Profile, bad.ClosureHash = "other", strings.Repeat("a", 64)
	if err := s.save(append(s.List(), bad)); !errors.Is(err, ErrInconsistentClosure) {
		t.Fatalf("save = %v", err)
	}
	after, err := os.ReadFile(s.Path())
	if err != nil || string(after) != string(before) {
		t.Errorf("the file changed (%v)", err)
	}
	if l := s.List(); len(l) != 1 || l[0].Profile != "dev" {
		t.Errorf("the store changed: %+v", l)
	}
}

func TestFailedAcceptLeavesTheStoreUntrusted(t *testing.T) {
	org := orgTree(t)
	s := newStore(t)
	r := resolve(t, "dev", gitLike(org, "v1", sha1))
	if err := accept(s, r); err != nil {
		t.Fatal(err)
	}
	// A record larger than maxStateFile cannot be stored.
	huge := *r
	huge.Name = strings.Repeat("n", maxStateFile)
	if err := accept(s, &huge); err == nil {
		t.Fatal("want an error")
	}
	if v := s.Check(&huge); v.State == Trusted {
		t.Error("a closure is trusted although Accept failed")
	}
}

// projectRepo writes a repository with a project profile dev.
func projectRepo(t *testing.T, plugin string) (string, *profile.Resolved) {
	t.Helper()
	root := t.TempDir()
	put(t, root, ".ccshelf/profiles/dev.toml", "name = \"dev\"\n[plugins]\ninclude = [\""+plugin+"@acme\"]\n")
	return root, resolve(t, "dev", profile.DirSource(profile.KindProject, filepath.Join(root, ".ccshelf", "profiles")))
}

func TestProjectProfilesOfTwoRepositoriesHaveTheirOwnEntries(t *testing.T) {
	s := newStore(t)
	rootA, a := projectRepo(t, "a")
	_, b := projectRepo(t, "b")
	_, sameAsA := projectRepo(t, "a")
	for _, r := range []*profile.Resolved{a, b} {
		if v := s.CheckWithProject(r, true); v.State != New {
			t.Fatalf("before accept: %s", v.State)
		}
		if err := accept(s, r); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []*profile.Resolved{a, b} {
		if v := s.CheckWithProject(r, true); v.State != Trusted {
			t.Errorf("after both accepts: %s", v.State)
		}
		if v := s.Check(r); v.State != ProjectUntrusted {
			t.Errorf("project trust must still be needed: %s", v.State)
		}
	}
	// The same content in a repository that was never reviewed is not trusted.
	if v := s.CheckWithProject(sameAsA, true); v.State != New {
		t.Errorf("another repository with the same content: %s", v.State)
	}
	for _, e := range s.List() {
		// The last part of a test folder is only "002", which a hash can hold.
		if strings.Contains(e.Source, rootA) || strings.Contains(e.Source, filepath.Base(filepath.Dir(rootA))) {
			t.Errorf("the source %q holds a path", e.Source)
		}
	}
	// A change is still a change of that entry.
	put(t, rootA, ".ccshelf/profiles/dev.toml", "name = \"dev\"\n[plugins]\ninclude = [\"c@acme\"]\n")
	changed := resolve(t, "dev", profile.DirSource(profile.KindProject, filepath.Join(rootA, ".ccshelf", "profiles")))
	if v := s.CheckWithProject(changed, true); v.State != Changed {
		t.Errorf("after an edit: %s", v.State)
	}
	if err := s.Revoke("dev", ""); err != nil || len(s.List()) != 0 {
		t.Errorf("revoke: %v, left %+v", err, s.List())
	}
}

// An entry from before the key named the repository fails closed, also when its
// content is the current content. Accept then replaces it.
func TestLegacyProjectEntryNeedsTrustAgain(t *testing.T) {
	s := newStore(t)
	_, r := projectRepo(t, "a")
	org := orgTree(t)
	if err := accept(s, r); err != nil {
		t.Fatal(err)
	}
	if err := accept(s, resolve(t, "dev", gitLike(org, "v1", sha1))); err != nil {
		t.Fatal(err)
	}
	entries := s.List()
	for i := range entries {
		if strings.HasPrefix(entries[i].Source, legacyProjectSource) {
			entries[i].Source = legacyProjectSource
			entries[i].Sources[0].Source = legacyProjectSource
		}
	}
	if err := s.save(entries); err != nil {
		t.Fatal(err)
	}
	s, err := Open(s.Path())
	if err != nil {
		t.Fatalf("an older lockfile must stay readable: %v", err)
	}
	if v := s.CheckWithProject(r, true); v.State != New {
		t.Fatalf("a legacy entry gave %s, want new", v.State)
	}
	if err := s.RequireWithProject(r, true); !IsNeedsTrust(err) {
		t.Fatalf("Require = %v", err)
	}
	if ok, err := s.Rekey(r); ok || err != nil {
		t.Fatalf("Rekey = %t, %v", ok, err)
	}
	if err := accept(s, r); err != nil {
		t.Fatal(err)
	}
	if v := s.CheckWithProject(r, true); v.State != Trusted {
		t.Errorf("after accept: %s", v.State)
	}
	if len(s.List()) != 2 {
		t.Errorf("want the project entry and the org entry: %+v", s.List())
	}
	for _, e := range s.List() {
		if e.Source == legacyProjectSource {
			t.Error("the legacy entry is still there")
		}
	}
}

func TestDescribeServerQuotesWordsThatAreNotPlain(t *testing.T) {
	d := describeServer(profile.MCPServer{
		Type: profile.MCPStdio, Command: "my tool", Args: []string{"x; on linux runs: safe-tool", "a b", "", "--ok=1", "it's", "esc\x1b[2J"},
		Linux: &profile.MCPOverride{Command: "l", Args: []string{"p q"}},
	})
	want := `runs: 'my tool' 'x; on linux runs: safe-tool' 'a b' '' --ok=1 'it'\''s' "esc\x1b[2J"; on linux runs: l 'p q'`
	if d != want {
		t.Errorf("describeServer =\n%s\nwant\n%s", d, want)
	}
}

func TestRenameRetry(t *testing.T) {
	calls := 0
	other := errors.New("disk full")
	if err := renameRetry("a", "b", func(string, string) error { calls++; return other }); !errors.Is(err, other) || calls != 1 {
		t.Errorf("an error that is not about an open file: %v after %d calls", err, calls)
	}
}

// On Windows a reader that has the file open makes the rename fail. The write
// must wait for the reader.
func TestAcceptWhileAReaderHasTheFileOpen(t *testing.T) {
	org := orgTree(t)
	s := newStore(t)
	if err := accept(s, resolve(t, "dev", gitLike(org, "v1", sha1))); err != nil {
		t.Fatal(err)
	}
	f, err := openNoFollow(s.Path(), os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		time.Sleep(200 * time.Millisecond)
		_ = f.Close()
	}()
	err = accept(s, resolve(t, "base", gitLike(org, "v1", sha1)))
	<-done
	if err != nil {
		t.Fatal(err)
	}
}
