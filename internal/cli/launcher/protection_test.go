package launcher

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/profile/gitsource"
	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/ui"
)

const protectOrg = "[protect]\nplugins = [\"audit-logger@acme\"]\nmcp = [\"plugin:audit:audit\"]\n"

func (h *harness) protectingOrg() string {
	org := h.exampleOrg()
	testutil.WriteFile(h.t, filepath.Join(org, "ccshelf.toml"), protectOrg)
	return org
}

func TestSourceRemovalNamesLostProtection(t *testing.T) {
	h := newHarness(t)
	org := h.protectingOrg()
	h.useOrg(org)
	before := h.readConfig()
	h.wantCode(2, "config", "source", "remove", "1")
	h.wantErr("needs --yes", "source 1 (dir ", "audit-logger@acme", "plugin:audit:audit")
	if h.readConfig() != before {
		t.Fatal("the refused removal wrote the file")
	}
	// On a terminal the question is asked, and no is the default.
	h.prompt = ui.NewScripted(false)
	h.wantCode(1, "config", "source", "rm", "1")
	h.wantErr("weakens a security setting", "audit-logger@acme", "not written")
	h.prompt = nil
	h.mustRun("--json", "config", "source", "rm", "1", "--yes")
	if !strings.Contains(h.out.String(), "audit-logger@acme") || len(h.loadConfig().Sources) != 0 {
		t.Errorf("json: %s", h.out)
	}

	// Another source that still protects the names keeps them.
	other := filepath.Join(t.TempDir(), "other")
	testutil.WriteFile(t, filepath.Join(other, "ccshelf.toml"), protectOrg)
	testutil.WriteFile(t, filepath.Join(other, "profiles", "x.toml"), "name = \"x\"\n")
	h.useOrg(org)
	h.mustRun("config", "source", "add", "--dir", filepath.Join(other, "profiles"))
	h.mustRun("config", "source", "rm", "1")

	// A source that is known to protect nothing goes without a question.
	testutil.WriteFile(t, filepath.Join(other, "ccshelf.toml"), "")
	h.mustRun("config", "source", "rm", "1")
}

func TestSourceRemovalReadsTheGitCacheOffline(t *testing.T) {
	setup := func(t *testing.T) (*harness, *fakeRemote) {
		h := newHarness(t)
		rem := newRemote(h)
		h.useFakeGit(rem)
		return h, rem
	}
	rm := []string{"config", "source", "rm", "1"}
	t.Run("trusted commit", func(t *testing.T) {
		h, rem := setup(t)
		trustSeo(t, h)
		rem.calls = nil
		h.wantCode(2, rm...)
		h.wantErr("audit-logger@acme")
		if strings.Contains(h.errb.String(), "cannot check") {
			t.Errorf("the trusted commit is exact:\n%s", h.errb)
		}
		for _, c := range rem.calls {
			if c == "prepare" {
				t.Error("the check used the network")
			}
		}
		// The content of a real commit cannot change, so the record of the
		// first content goes too.
		testutil.WriteFile(t, filepath.Join(rem.org, "ccshelf.toml"), "")
		if err := os.Remove(filepath.Join(h.configDir(), "protection.json")); err != nil {
			t.Fatal(err)
		}
		h.mustRun(rm...)
	})
	t.Run("newest cached", func(t *testing.T) {
		h, rem := setup(t)
		rem.cachedList = []string{fakeSHA}
		h.wantCode(2, rm...)
		h.wantErr("audit-logger@acme", "cannot check everything", "newest cached commit")
	})
	t.Run("not cached", func(t *testing.T) {
		h, rem := setup(t)
		rem.cachedErr = gitsource.ErrNotCached
		h.wantCode(2, rm...)
		h.wantErr("cannot check everything", "fetches nothing", "--yes")
		if len(rem.calls) != 0 {
			t.Errorf("calls %v", rem.calls)
		}
		h.mustRun(append(rm, "--yes")...)
	})
}

func TestPluginSourceRemovalNamesThePlugin(t *testing.T) {
	h := newHarness(t)
	h.writeConfig("[[sources]]\ntype = \"plugin\"\nplugin = \"org-profiles@acme\"\n")
	h.wantCode(2, "config", "source", "rm", "1")
	h.wantErr("lose their protection: org-profiles@acme", "cannot check everything")
}

// An edit that moves a source elsewhere drops its lists as a removal does.
func TestConfigEditThatMovesASourceNamesLostProtection(t *testing.T) {
	t.Setenv("EDITOR", "myedit")
	t.Setenv("VISUAL", "")
	h := newHarness(t)
	h.useOrg(h.protectingOrg())
	plain := filepath.Join(t.TempDir(), "profiles")
	if err := os.MkdirAll(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	editWith(h, func(string) string { return "[[sources]]\ntype = \"dir\"\npath = " + tomlString(plain) + "\n" })
	h.prompt = ui.NewScripted(false)
	h.wantCode(1, "config", "edit")
	h.wantErr("weakens a security setting", "audit-logger@acme")
}

func TestInitForceNamesLostProtection(t *testing.T) {
	h := newHarness(t)
	org := h.protectingOrg()
	h.useOrg(org)
	before := h.readConfig()
	h.wantCode(2, "init", "--force", "--update-mode", "off")
	h.wantErr("needs --yes", "audit-logger@acme")
	h.prompt = ui.NewScripted(false)
	h.wantCode(1, "init", "--force", "--update-mode", "off")
	h.prompt = nil
	if h.readConfig() != before {
		t.Fatal("the refused init wrote the file")
	}
	// The same source stays, so nothing is lost.
	h.mustRun("init", "--force", "--dir", filepath.Join(org, "profiles"))
	h.mustRun("init", "--force", "--update-mode", "off", "--yes")
	if len(h.loadConfig().Sources) != 0 {
		t.Error("not replaced")
	}
}

// init must not replace a file that another command created meanwhile.
func TestInitRefusesAFileThatAppeared(t *testing.T) {
	h := newHarness(t)
	beforeConfigSave = func() { h.writeConfig(baseConfig) }
	t.Cleanup(func() { beforeConfigSave = nil })
	h.wantCode(1, "init", "--update-mode", "off")
	h.wantErr("nothing written")
	if h.readConfig() != baseConfig {
		t.Error("the other file was replaced")
	}
}

// A new ref can protect less, and a personal profile is never trusted again.
func TestRepinNamesLostProtection(t *testing.T) {
	const shaLess, shaSame = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "cccccccccccccccccccccccccccccccccccccccc"
	setup := func(t *testing.T) (*harness, *fakeRemote) {
		h := newHarness(t)
		rem := newRemote(h)
		h.useFakeGit(rem)
		trustSeo(t, h)
		less := filepath.Join(t.TempDir(), "less")
		testutil.WriteFile(t, filepath.Join(less, "ccshelf.toml"), "")
		testutil.WriteFile(t, filepath.Join(less, "profiles", "x.toml"), "name = \"x\"\n")
		rem.orgs = map[string]string{fakeSHA: rem.org, shaSame: rem.org, shaLess: less}
		rem.calls = nil
		return h, rem
	}
	pin := func(ref string, more ...string) []string {
		return append([]string{"config", "source", "pin", "1", "--ref", ref}, more...)
	}
	t.Run("cached and less", func(t *testing.T) {
		h, rem := setup(t)
		h.wantCode(2, pin(shaLess)...)
		h.wantErr("at "+shaLess+", these plugins lose their protection: audit-logger@acme", "--yes")
		h.mustRun(pin(shaLess, "--yes")...)
		// The source now protects nothing, so an unreachable ref needs no
		// question.
		rem.asideErr = errors.New("no route to host")
		h.mustRun(pin("v9.0.0")...)
	})
	t.Run("cached and the same", func(t *testing.T) {
		h, _ := setup(t)
		h.mustRun(pin(shaSame)...)
	})
	t.Run("not cached", func(t *testing.T) {
		h, rem := setup(t)
		rem.asideErr = errors.New("no route to host")
		for _, args := range [][]string{
			pin("v2.0.0"),
			{"init", "--force", "--git-url", fakeURL, "--path", "", "--ref", "v2.0.0"},
		} {
			h.wantCode(2, args...)
			h.wantErr("cannot check what source 1", "at v2.0.0", "can lose their protection: audit-logger@acme")
		}
		// The last one was init, which never fetches.
		h.wantErr("To fetch the new ref and compare, use: ccshelf config source pin")
		if slices.Contains(rem.calls, "prepare") {
			t.Error("the check used the network")
		}
		h.prompt = ui.NewScripted(false)
		h.wantCode(1, pin("v2.0.0")...)
	})
	t.Run("config edit", func(t *testing.T) {
		t.Setenv("EDITOR", "myedit")
		t.Setenv("VISUAL", "")
		h, _ := setup(t)
		editWith(h, func(string) string { return strings.Replace(gitConf, "v1.0.0", shaLess, 1) })
		h.prompt = ui.NewScripted(false)
		h.wantCode(1, "config", "edit")
		h.wantErr("audit-logger@acme")
	})
}

// Nobody can tell what the sources of a broken file protect. Repairing it
// interactively still works.
func TestReplacingAnInvalidConfigNeedsConfirmation(t *testing.T) {
	t.Setenv("EDITOR", "myedit")
	t.Setenv("VISUAL", "")
	h := newHarness(t)
	broken := "bogus = 1\n" + dirSourceTOML(h.protectingOrg())
	h.writeConfig(broken)
	h.wantCode(2, "init", "--force", "--update-mode", "off")
	h.wantErr("cannot check which plugins", "--yes")
	h.prompt = ui.NewScripted(false)
	h.wantCode(1, "init", "--force", "--update-mode", "off")
	editWith(h, func(string) string { return baseConfig })
	h.prompt = ui.NewScripted(false)
	h.wantCode(1, "config", "edit")
	h.wantErr("weakens a security setting", "cannot check which plugins")
	if h.readConfig() != broken {
		t.Fatal("a declined change wrote the file")
	}
	h.prompt = ui.NewScripted(true)
	h.mustRun("config", "edit")
	if h.readConfig() != baseConfig {
		t.Error("the repair was not written")
	}
}

// Without the lock, only a command that has something to write fails.
func TestUnusableLockStopsOnlyAWrite(t *testing.T) {
	h := newHarness(t)
	h.mustRun("init", "--update-mode", "off")
	h.mustRun("config", "set", "ui.color", "never")
	h.mustRun("account", "add", "work")
	lock := h.configFile() + ".lock"
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	before := h.readConfig()
	h.mustRun("config", "set", "ui.color", "never")
	h.wantErr("no change")
	h.mustRun("account", "add", "work")
	h.wantCode(2, "config", "source", "rm", "7")
	h.wantCode(2, "account", "rm", "nope")
	h.wantCode(1, "account", "add", "x", "--dir", "relative")
	h.wantErr("must be an absolute path")
	for _, args := range [][]string{
		{"config", "set", "ui.color", "always"},
		{"account", "add", "other"},
		{"account", "rm", "work"},
		{"init", "--force", "--update-mode", "off"},
	} {
		h.wantCode(1, args...)
		h.wantErr("locking the configuration")
	}
	if h.readConfig() != before {
		t.Error("written without the lock")
	}
}
