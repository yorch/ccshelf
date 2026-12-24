package launcher

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/ui"
)

func TestLsRefreshFailsWhenASourceIsUnavailable(t *testing.T) {
	h := newHarness(t)
	rem := newRemote(h)
	h.useFakeGit(rem)
	rem.prepareErr = errors.New("no route")
	h.writeProfile("mine", "name = \"mine\"\n")
	h.mustRun("ls")
	h.mustRun("show", "mine")
	h.mustRun("dry-run", "mine")
	if code := h.run("ls", "--refresh"); code != ui.ExitFailure || !strings.Contains(h.out.String(), "mine") {
		t.Errorf("exit %d\n%s%s", code, h.out, h.errb)
	}
	wantErrText(t, h, []string{"could not refresh or read source 1 (git " + fakeURL + ")"}, nil)
	if code := h.run("ls", "--refresh", "--json"); code != ui.ExitFailure || !json.Valid(h.out.Bytes()) {
		t.Errorf("--json: exit %d\n%s", code, h.out)
	}
	h.writeConfig("[[sources]]\ntype = \"dir\"\npath = " + tomlString(filepath.Join(t.TempDir(), "gone")) + "\n")
	if code := h.run("ls", "--refresh"); code != ui.ExitFailure {
		t.Errorf("missing folder: exit %d", code)
	}
	h.useFakeGit(newRemote(h))
	h.mustRun("ls", "--refresh")
}

func TestConfigSourceLsState(t *testing.T) {
	h := newHarness(t)
	rem := newRemote(h)
	h.useFakeGit(rem)
	broken := t.TempDir()
	testutil.WriteFile(t, filepath.Join(broken, "ccshelf.toml"), "nope = [\n")
	testutil.WriteFile(t, filepath.Join(broken, "profiles", "a.toml"), "name = \"a\"\n")
	dir := func(p string) string { return "\n[[sources]]\ntype = \"dir\"\npath = " + tomlString(p) + "\n" }
	h.writeConfig("[[sources]]\ntype = \"plugin\"\nplugin = \"p@acme\"\nmarketplace = \"acme/x\"\n" + gitConf +
		dir(filepath.Join(h.exampleOrg(), "profiles")) + dir(filepath.Join(t.TempDir(), "gone")) + dir(filepath.Join(broken, "profiles")))
	states := func() string {
		t.Helper()
		h.mustRun("config", "source", "ls", "--json")
		if h.errb.Len() != 0 {
			t.Errorf("stderr: %s", h.errb)
		}
		var doc struct{ Data []configSourceRow }
		if err := json.Unmarshal(h.out.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range doc.Data {
			out = append(out, r.State)
		}
		return strings.Join(out, " ")
	}
	if got, want := states(), "unknown not-cached ok unavailable unavailable"; got != want {
		t.Errorf("states %q, want %q", got, want)
	}
	rem.cachedList = []string{fakeSHA}
	if got, want := states(), "unknown ok ok unavailable unavailable"; got != want {
		t.Errorf("states %q, want %q", got, want)
	}
	for _, c := range rem.calls {
		if !strings.HasPrefix(c, "cached:") {
			t.Errorf("the command called %q", c)
		}
	}
}
