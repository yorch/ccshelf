package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/ui"
)

const (
	pinSameSHA = "cccccccccccccccccccccccccccccccccccccccc"
	pinLessSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// pinHarness has a trusted source at v1.0.0. On the remote, v1.1.0 and the
// branch main protect the same as before, and v2.0.0 protects nothing.
func pinHarness(t *testing.T) (*harness, *fakeRemote) {
	t.Helper()
	h := newHarness(t)
	rem := newRemote(h)
	h.useFakeGit(rem)
	trustSeo(t, h)
	less := filepath.Join(t.TempDir(), "less")
	testutil.WriteFile(t, filepath.Join(less, "ccshelf.toml"), "")
	testutil.WriteFile(t, filepath.Join(less, "profiles", "x.toml"), "name = \"x\"\n")
	rem.orgs = map[string]string{fakeSHA: rem.org}
	rem.remoteOrgs = map[string]string{fakeSHA: rem.org, pinSameSHA: rem.org, pinLessSHA: less}
	rem.refs = map[string]string{"v1.0.0": fakeSHA, "v1.1.0": pinSameSHA, "v2.0.0": pinLessSHA, "branch:main": pinSameSHA}
	rem.calls = nil
	return h, rem
}

func pinArgs(more ...string) []string {
	return append([]string{"config", "source", "pin", "1"}, more...)
}

func (r *fakeRemote) fetched() []string {
	return slices.DeleteFunc(slices.Clone(r.calls), func(c string) bool { return strings.HasPrefix(c, "cached:") })
}

func TestPinKeepsProtectionWithoutAQuestion(t *testing.T) {
	h, rem := pinHarness(t)
	h.mustRun(pinArgs("--ref", "v1.1.0")...)
	h.wantErr("Checked v1.1.0 at commit cccccccccccc", "No plugin or MCP server loses its protection", "ccshelf trust <profile>")
	if strings.Contains(h.errb.String(), "weakens") {
		t.Errorf("a kept protection warned:\n%s", h.errb)
	}
	if got := rem.fetched(); !slices.Equal(got, []string{"aside:v1.1.0"}) {
		t.Errorf("network calls %v", got)
	}
	if !slices.Equal(rem.settled, []string{"keep:" + pinSameSHA}) {
		t.Errorf("settled %v", rem.settled)
	}
	if got := h.loadConfig().Sources[0].Ref; got != "v1.1.0" {
		t.Errorf("ref %q", got)
	}

	// The same pin again compares the tag with the record (D-90).
	rem.calls = nil
	h.mustRun(pinArgs("--ref", "v1.1.0")...)
	h.wantErr("no change")
	if got := rem.fetched(); !slices.Equal(got, []string{"aside:v1.1.0"}) {
		t.Errorf("network calls %v", got)
	}
}

func TestPinNamesARealLoss(t *testing.T) {
	h, rem := pinHarness(t)
	before := h.readConfig()
	h.wantCode(2, pinArgs("--ref", "v2.0.0")...)
	h.wantErr("at v2.0.0, these plugins lose their protection: audit-logger@acme", "--yes")
	h.prompt = ui.NewScripted(false)
	h.wantCode(1, pinArgs("--ref", "v2.0.0")...)
	h.wantErr("audit-logger@acme", "bbbbbbbbbbbb", "not written")
	h.prompt = nil
	if h.readConfig() != before {
		t.Fatal("a refused pin wrote the file")
	}
	drop := "drop:" + pinLessSHA
	if !slices.Equal(rem.settled, []string{drop, drop}) {
		t.Errorf("a refused pin kept the checkout: %v", rem.settled)
	}
	h.mustRun(append([]string{"--json"}, pinArgs("--ref", "v2.0.0", "--yes")...)...)
	res := pinJSON(t, h)
	if res.CheckedCommit != pinLessSHA || res.Protection != "lost" || res.NothingFetched || len(res.Weakening) != 1 {
		t.Errorf("json %+v", res)
	}
}

func pinJSON(t *testing.T, h *harness) changeResult {
	t.Helper()
	var env struct {
		Data changeResult `json:"data"`
	}
	if err := json.Unmarshal(h.out.Bytes(), &env); err != nil {
		t.Fatalf("%v\n%s", err, h.out)
	}
	return env.Data
}

func TestPinRefusesAMissingRefAlsoWithYes(t *testing.T) {
	h, rem := pinHarness(t)
	before := h.readConfig()
	for _, args := range [][]string{pinArgs("--ref", "v9.9.9", "--yes"), pinArgs("--branch", "nope", "--yes")} {
		h.wantCode(1, args...)
		h.wantErr("does not exist on the remote", "The configuration is not changed")
	}
	// Also for a source that protects nothing.
	testutil.WriteFile(t, filepath.Join(rem.org, "ccshelf.toml"), "")
	h.wantCode(1, pinArgs("--ref", "v9.9.9", "--yes")...)
	if h.readConfig() != before {
		t.Error("the file changed")
	}
}

func TestPinFallsBackWhenTheRemoteFails(t *testing.T) {
	h, rem := pinHarness(t)
	rem.asideErr = errors.New("could not resolve host")
	h.wantCode(2, pinArgs("--ref", "v1.1.0")...)
	h.wantErr("could not fetch and read v1.1.0", "could not resolve host", "cannot check what source 1", "can lose their protection: audit-logger@acme", "--yes")
	h.mustRun(append([]string{"--json"}, pinArgs("--ref", "v1.1.0", "--yes")...)...)
	if res := pinJSON(t, h); res.CheckedCommit != "" || res.Protection != "unknown" || res.NothingFetched {
		t.Errorf("json %+v", res)
	}
}

func TestPinOfflineUsesNoNetwork(t *testing.T) {
	h, rem := pinHarness(t)
	h.wantCode(2, pinArgs("--ref", "v1.1.0", "--offline")...)
	h.wantErr("cannot check what source 1", "--yes")
	h.prompt = ui.NewScripted("v9.9.9", true)
	h.mustRun(pinArgs("--offline")...)
	h.wantErr("Equivalent: ccshelf config source pin 1 --ref v9.9.9 --offline --yes")
	h.prompt = nil
	if got := rem.fetched(); len(got) != 0 {
		t.Errorf("network calls %v", got)
	}
}

func TestPinUsesTheCacheForAKnownCommit(t *testing.T) {
	h, rem := pinHarness(t)
	rem.orgs[pinSameSHA] = rem.org
	h.mustRun(append([]string{"--json"}, pinArgs("--ref", pinSameSHA)...)...)
	if res := pinJSON(t, h); res.CheckedCommit != pinSameSHA || res.Protection != "kept" || !res.NothingFetched {
		t.Errorf("json %+v", res)
	}
	// v1.0.0 is a tag with a trusted commit in the cache.
	h.mustRun(pinArgs("--ref", "v1.0.0")...)
	if got := rem.fetched(); len(got) != 0 {
		t.Errorf("network calls %v", got)
	}
}

// Without a trusted commit in the cache, the old lists come from the remote
// too. Otherwise each update of such a source asks.
func TestPinFetchesTheOldRefWhenItIsNotCached(t *testing.T) {
	h, rem := pinHarness(t)
	rem.orgs = map[string]string{}
	h.mustRun(pinArgs("--ref", "v1.1.0")...)
	if got := rem.fetched(); !slices.Equal(got, []string{"aside:v1.1.0", "aside:v1.0.0"}) {
		t.Errorf("network calls %v", got)
	}
	if want := []string{"drop:" + fakeSHA, "keep:" + pinSameSHA}; !slices.Equal(rem.settled, want) {
		t.Errorf("settled %v, want %v", rem.settled, want)
	}
	h.wantCode(2, pinArgs("--ref", "v2.0.0")...)
	h.wantErr("lose their protection: audit-logger@acme")
}

func TestPinToABranchComparesItsHead(t *testing.T) {
	h, rem := pinHarness(t)
	// The branch itself weakens, but no protection is lost.
	h.wantCode(2, pinArgs("--branch", "main")...)
	h.wantErr("branch", "--yes")
	if strings.Contains(h.errb.String(), "protect") && strings.Contains(h.errb.String(), "cannot check") {
		t.Errorf("the head was not compared:\n%s", h.errb)
	}
	h.mustRun(pinArgs("--branch", "main", "--yes")...)
	h.wantErr("Checked branch main at commit cccccccccccc")
	if !slices.Contains(rem.fetched(), "aside:branch:main") {
		t.Errorf("calls %v", rem.calls)
	}
}

func TestPinDoesNotHoldTheLockDuringTheFetch(t *testing.T) {
	h, rem := pinHarness(t)
	fetches := 0
	rem.onAside = func() {
		fetches++
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		release, err := config.Lock(ctx, h.configFile())
		if err != nil {
			t.Fatalf("the lock is held during the fetch: %v", err)
		}
		// Another command that changes something else meanwhile.
		h.writeConfig(gitConf + "\n[ui]\ncolor = \"never\"\n")
		release()
	}
	h.mustRun(pinArgs("--ref", "v1.1.0")...)
	if cfg := h.loadConfig(); fetches != 1 || cfg.Sources[0].Ref != "v1.1.0" || cfg.UI.Color != "never" {
		t.Errorf("fetches %d, config %+v", fetches, cfg)
	}

	// Another command that changes the source itself.
	other := strings.Replace(gitConf, "v1.0.0", "v3.0.0", 1)
	rem.onAside = func() { h.writeConfig(other) }
	h.wantCode(1, pinArgs("--ref", "v2.0.0", "--yes")...)
	h.wantErr("changed while ccshelf checked", "nothing written")
	if h.readConfig() != other {
		t.Error("the other change was overwritten")
	}

	// In a terminal, the file must not change before the write either.
	h.writeConfig(gitConf)
	rem.onAside = func() { h.writeConfig(gitConf + "\n[ui]\ncolor = \"never\"\n") }
	h.prompt = ui.NewScripted(true)
	h.wantCode(1, pinArgs("--ref", "v1.1.0")...)
	h.wantErr("changed while editing")
}

func TestPinStopsWhenInterrupted(t *testing.T) {
	h, rem := pinHarness(t)
	before := h.readConfig()
	ctx, cancel := context.WithCancel(context.Background())
	h.ctx = ctx
	rem.onAside = cancel
	if code := h.run(pinArgs("--ref", "v1.1.0", "--yes")...); code == 0 || !errors.Is(h.lastErr, context.Canceled) {
		t.Errorf("code %d, err %v", code, h.lastErr)
	}
	if h.readConfig() != before {
		t.Error("an interrupted pin wrote the file")
	}
}
