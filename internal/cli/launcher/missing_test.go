package launcher

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/ui"
)

// marketplacesAre makes the fake claude list these marketplaces.
func marketplacesAre(t *testing.T, list string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "mk.json")
	testutil.WriteFile(t, p, list)
	t.Setenv("FAKE_CLAUDE_MARKETPLACES", p)
}

func wantErrText(t *testing.T, h *harness, want, not []string) {
	t.Helper()
	e := h.errb.String()
	for _, w := range want {
		if !strings.Contains(e, w) {
			t.Errorf("stderr lacks %q:\n%s", w, e)
		}
	}
	for _, n := range not {
		if strings.Contains(e, n) {
			t.Errorf("stderr has %q:\n%s", n, e)
		}
	}
}

func TestMissingPluginNamesInstallMissing(t *testing.T) {
	h := newHarness(t)
	h.writeProfile("mine", ghostProfile)
	h.mustRun("run", "--yes", "mine")
	wantErrText(t, h, []string{"plugin ghost@acme is in the profile but not installed", "ccshelf run --install-missing mine", "/plugin install ghost@acme"},
		[]string{"marketplace add"})
}

func TestMissingMarketplaceGivesTheRealURLThenTheCommand(t *testing.T) {
	for _, args := range [][]string{{"run", "--yes", "mine"}, {"run", "--install-missing", "--yes", "mine"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			h := newHarness(t)
			h.useFakeGit(newRemote(h))
			h.writeProfile("mine", strings.Replace(ghostProfile, `"ghost@acme"`, `"ghost@acme", "phantom@acme"`, 1))
			marketplacesAre(t, "[]")
			h.mustRun(args...)
			wantErrText(t, h, []string{
				"plugins ghost@acme, phantom@acme are in the profile but not installed, and marketplace acme is not added",
				"/plugin marketplace add " + fakeURL + ". Then run: ccshelf run --install-missing mine",
			}, []string{"/plugin install ", "<source>"})
			if n := strings.Count(h.errb.String(), "marketplace add"); n != 1 {
				t.Errorf("%d messages about the marketplace, want 1:\n%s", n, h.errb)
			}
			if len(h.spawned) != 0 {
				t.Errorf("ccshelf ran %v: it must never add a marketplace", h.spawned)
			}
		})
	}
}

// The URL is printed only when the marketplace file at the root of the source
// has the name of the marketplace.
func TestMissingMarketplaceWithUnknownSourceSaysToAsk(t *testing.T) {
	t.Run("no source", func(t *testing.T) {
		h := newHarness(t)
		h.writeProfile("mine", ghostProfile)
		marketplacesAre(t, "[]")
		h.mustRun("run", "--yes", "mine")
		wantErrText(t, h, []string{"Ask the owner of the profile for the source of marketplace acme", "/plugin marketplace add <source>. Then run: ccshelf run --install-missing mine"}, nil)
	})
	t.Run("another name", func(t *testing.T) {
		h := newHarness(t)
		rem := newRemote(h)
		h.useFakeGit(rem)
		f := filepath.Join(rem.org, ".claude-plugin", "marketplace.json")
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		testutil.WriteFile(t, f, strings.Replace(string(b), `"name": "acme"`, `"name": "other"`, 1))
		h.writeProfile("mine", ghostProfile)
		marketplacesAre(t, "[]")
		h.mustRun("run", "--yes", "mine")
		wantErrText(t, h, []string{"/plugin marketplace add <source>"}, []string{"marketplace add " + fakeURL})
	})
}

func TestMissingPluginWhenTheMarketplaceListFails(t *testing.T) {
	h := newHarness(t)
	h.writeProfile("mine", ghostProfile)
	t.Setenv("FAKE_CLAUDE_MARKETPLACES_FAIL", "1")
	h.mustRun("run", "--yes", "mine")
	wantErrText(t, h, []string{"cannot tell whether marketplace acme is added", "ccshelf run --install-missing mine"}, []string{"acme is not added"})
}

func TestNextCommandAfterInitSourceAddAndTrust(t *testing.T) {
	src := []string{"--git-url", fakeURL, "--ref", "v1.0.0"}
	next := []string{"ccshelf ls", "ccshelf trust <profile>"}

	h := newHarness(t)
	h.mustRun(append([]string{"--no-interactive", "init"}, src...)...)
	wantErrText(t, h, next, nil)

	h = newHarness(t)
	h.mustRun("--no-interactive", "init")
	wantErrText(t, h, nil, []string{"Next, "}) // no source, nothing to trust
	h.mustRun(append([]string{"--no-interactive", "config", "source", "add"}, src...)...)
	wantErrText(t, h, next, nil)

	h = newHarness(t)
	h.mustRun("--no-interactive", "init")
	h.mustRun(append([]string{"--json", "config", "source", "add"}, src...)...)
	if all := h.out.String() + h.errb.String(); strings.Contains(all, "Next, ") {
		t.Errorf("--json prints the next command:\n%s", all)
	}

	h = newHarness(t)
	h.useFakeGit(newRemote(h))
	trustSeo(t, h)
	wantErrText(t, h, []string{"ccshelf run seo"}, nil)
	h.mustRun("trust", "seo") // already trusted
	wantErrText(t, h, []string{"ccshelf run seo"}, nil)
	h.mustRun("trust", "seo", "--revoke")
	h.prompt = ui.NewScripted("yes")
	h.mustRun("trust", "seo")
	wantErrText(t, h, []string{"ccshelf run seo"}, nil)
}
