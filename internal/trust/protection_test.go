package trust

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/yorch/ccshelf/internal/config"
)

func prot(url, commit string, plugins ...string) Protection {
	return Protection{
		Source: config.SourceConfig{Type: config.SourceGit, URL: url, Path: "profiles"}.GitIdentity(),
		Ref:    "v1", Commit: strings.Repeat(commit, 40), Plugins: plugins,
	}
}

func TestProtectionMerge(t *testing.T) {
	old := prot("https://h.example/o/r", "a", "a@m", "b@m")
	old.MCP = []string{"x"}
	now := prot("https://h.example/o/r", "b", "b@m", "c@m")
	got := old.Merge(now, Protection{})
	if got.Commit != old.Commit || !slices.Equal(got.Plugins, []string{"a@m", "b@m", "c@m"}) || !slices.Equal(got.MCP, []string{"x"}) {
		t.Errorf("a missing name must stay: %+v", got)
	}
	if got = old.Merge(now, Protection{Plugins: []string{"a@m"}}); got.Commit != old.Commit || len(got.MCP) != 1 || slices.Contains(got.Plugins, "a@m") {
		t.Errorf("only the accepted name goes: %+v", got)
	}
	if got = old.Merge(now, Protection{Plugins: []string{"a@m"}, MCP: []string{"x"}}); !got.Equal(now) {
		t.Errorf("all accepted: %+v", got)
	}
}

// Parallel writers lose no source and no name.
func TestUpdateProtectionInParallel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cfg", "protection.json")
	const n = 24
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			one := prot("https://h.example/o/shared", "a", fmt.Sprintf("p%d@m", i))
			own := prot(fmt.Sprintf("https://h.example/o/r%d", i), "b", "x@m")
			if _, err := UpdateProtection(path, func(all map[config.GitIdentity]Protection) {
				next := one
				if old, ok := all[one.Source]; ok {
					next = old.Merge(one, Protection{})
				}
				all[one.Source], all[own.Source] = next, own
			}); err != nil {
				t.Error(err)
			}
			if _, err := ReadProtection(path); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	all, err := ReadProtection(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(all[prot("https://h.example/o/shared", "a").Source].Plugins); len(all) != n+1 || got != n {
		t.Errorf("%d sources and %d names, want %d and %d", len(all), got, n+1, n)
	}
	if fi, err := os.Stat(path); runtime.GOOS != "windows" && (err != nil || fi.Mode().Perm() != 0o600) {
		t.Errorf("mode %v %v", fi.Mode(), err)
	}
}

func TestProtectionRefusesBadContent(t *testing.T) {
	entry := func(commit, plugin string) string {
		return `{"url":"https:h/o/r","folder":"/profiles","ref":"v1","commit":"` + commit + `","plugins":["` + plugin + `"],"mcp":[]}`
	}
	sha := strings.Repeat("a", 40)
	good := entry(sha, "a@m")
	path := filepath.Join(t.TempDir(), "protection.json")
	for text, ok := range map[string]bool{
		`{"version":1,"sources":[` + good + `]}`:                                     true,
		`{"version":2,"sources":[]}`:                                                 false,
		`{"version":1,"sources":[],"more":1}`:                                        false,
		`{"version":1,"sources":[` + good + `,` + good + `]}`:                        false,
		`{"version":1,"sources":[` + entry("abc", "a@m") + `]}`:                      false,
		`{"version":1,"sources":[` + entry(sha, "no-marketplace") + `]}`:             false,
		`{"version":1,"sources":[` + entry(sha, `a@m\u001b[2J`) + `]}`:               false,
		`{"version":1,"sources":[` + strings.Repeat(good+",", 1000) + good + `]}`:    false,
		`{"version":1,"sources":[` + good + `]}` + strings.Repeat(" ", maxStateFile): false,
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadProtection(path); (err == nil) != ok {
			t.Errorf("%.90s: %v", text, err)
		}
		if ok {
			continue
		}
		_, err := UpdateProtection(path, func(all map[config.GitIdentity]Protection) { clear(all) })
		if b, _ := os.ReadFile(path); err == nil || string(b) != text {
			t.Errorf("%.90s: replaced (%v)", text, err)
		}
	}
	// Content that a later read refuses is never written.
	path = filepath.Join(t.TempDir(), "protection.json")
	bad := prot("https://h.example/o/r", "a", "no-marketplace")
	if _, err := UpdateProtection(path, func(all map[config.GitIdentity]Protection) { all[bad.Source] = bad }); err == nil {
		t.Error("invalid content was accepted")
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("invalid content was written")
	}
}

func TestProtectionDoesNotFollowASymlink(t *testing.T) {
	dir := t.TempDir()
	real, link := filepath.Join(dir, "real.json"), filepath.Join(dir, "protection.json")
	if err := os.WriteFile(real, []byte(`{"version":1,"sources":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	if _, err := ReadProtection(link); err == nil {
		t.Error("read through a symlink")
	}
}

func TestGitIdentityHasNoCredentials(t *testing.T) {
	id := prot("https://user:secret@h.example/o/r.git", "a").Source
	if strings.Contains(id.URL, "secret") || strings.Contains(id.URL, "user") {
		t.Errorf("identity %+v", id)
	}
	if id != prot("https://H.example/o/r/", "a").Source {
		t.Errorf("identity %+v is not normalized", id)
	}
}
