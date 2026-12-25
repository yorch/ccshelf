package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/trust"
	"github.com/yorch/ccshelf/internal/ui"
)

const (
	movedSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	moreSHA  = "dddddddddddddddddddddddddddddddddddddddd"
	lessText = "protects less at commit bbbbbbbbbbbb (v1.0.0) than at commit aaaaaaaaaaaa (v1.0.0)"
	keptText = "ccshelf still protects: plugin seo-tools@acme, MCP server audit"
	sameCmd  = "ccshelf config source pin 1 --ref v1.0.0"
)

// tagHarness has a git source at the tag v1.0.0. The commit fakeSHA protects
// seo-tools@acme and the MCP server audit, movedSHA protects nothing, and
// moreSHA protects one more plugin than fakeSHA. The user trusts nothing, and
// the personal profile mine masks what is not protected.
func tagHarness(t *testing.T) (*harness, *fakeRemote) {
	t.Helper()
	h := newHarness(t)
	rem := newRemote(h)
	h.useFakeGit(rem)
	h.writeProfile("mine", personalMine)
	const list = "[protect]\nplugins = [\"seo-tools@acme\"]\nmcp = [\"audit\"]\n"
	org := func(text string) string {
		dir := h.exampleOrg()
		testutil.WriteFile(t, filepath.Join(dir, "ccshelf.toml"), text)
		return dir
	}
	rem.follow = true
	rem.orgs = map[string]string{
		fakeSHA: org(list), movedSHA: org(""), moreSHA: org(strings.Replace(list, "[\"seo", "[\"new@acme\", \"seo", 1)),
	}
	rem.refs = map[string]string{"v1.0.0": fakeSHA}
	return h, rem
}

func (h *harness) recordPath() string { return filepath.Join(h.configDir(), "protection.json") }

func (h *harness) record() trust.Protection {
	h.t.Helper()
	all, err := trust.ReadProtection(h.recordPath())
	if err != nil {
		h.t.Fatal(err)
	}
	return all[h.loadConfig().Sources[0].GitIdentity()]
}

func (h *harness) wantProtected(want bool) {
	h.t.Helper()
	h.mustRun("run", "mine")
	if got := !h.pluginWritten("seo-tools@acme"); got != want {
		h.t.Errorf("protected = %v, want %v\n%s", got, want, h.errb)
	}
}

// trustShown trusts the closure that "ccshelf trust" shows, which can be newer
// than the one that "ccshelf show" prints.
func (h *harness) trustShown(name string) {
	h.t.Helper()
	h.run("trust", name)
	h.mustRun("trust", name, "--accept", closureHashFromOutput(h.t, h.out.String()))
}

func (h *harness) wantNoErr(bad string) {
	h.t.Helper()
	if strings.Contains(h.errb.String(), bad) {
		h.t.Errorf("stderr has %q:\n%s", bad, h.errb)
	}
}

func TestMovedTagKeepsProtection(t *testing.T) {
	h, rem := tagHarness(t)
	h.wantProtected(true)
	h.wantNoErr("protection")
	if got := h.record(); got.Commit != fakeSHA || got.Ref != "v1.0.0" || !slices.Equal(got.Plugins, []string{"seo-tools@acme"}) || !slices.Equal(got.MCP, []string{"audit"}) {
		t.Fatalf("record %+v", got)
	}
	rem.refs["v1.0.0"] = movedSHA
	for range 2 {
		h.wantProtected(true)
		h.wantErr(lessText, keptText, sameCmd)
		if n := strings.Count(h.errb.String(), "protects less"); n != 1 {
			t.Errorf("%d warnings:\n%s", n, h.errb)
		}
	}
	if got := h.record(); got.Commit != fakeSHA || len(got.Plugins) != 1 {
		t.Errorf("the record shrank: %+v", got)
	}
	h.mustRun("--json", "dry-run", "mine")
	if !strings.Contains(h.out.String(), "protects less") {
		t.Errorf("no structured warning:\n%s", h.out)
	}

	// A pin that somebody edited by hand is compared too.
	rem.refs["v2.0.0"] = movedSHA
	h.writeConfig(strings.Replace(strings.Replace(gitConf, "v1.0.0", "v2.0.0", 1), ".git\"", "\"", 1))
	h.wantProtected(true)
	h.wantErr("(v2.0.0) than at commit aaaaaaaaaaaa (v1.0.0)")
}

func TestMoreProtectionIsRecordedWithoutAMessage(t *testing.T) {
	h, rem := tagHarness(t)
	h.wantProtected(true)
	rem.refs["v1.0.0"] = moreSHA
	h.mustRun("ls")
	h.wantNoErr("warn")
	if got := h.record(); got.Commit != moreSHA || len(got.Plugins) != 2 {
		t.Errorf("record %+v", got)
	}
}

func TestLossDoesNotChangeTheClosure(t *testing.T) {
	hash := func(h *harness) string {
		h.mustRun("--json", "show", "seo")
		return regexp.MustCompile(`[0-9a-f]{64}`).FindString(h.out.String())
	}
	h, rem := tagHarness(t)
	h.mustRun("ls")
	rem.refs["v1.0.0"] = movedSHA
	with := hash(h)
	h.wantErr("protects less")
	if err := os.Remove(h.recordPath()); err != nil {
		t.Fatal(err)
	}
	if without := hash(h); with == "" || with != without {
		t.Errorf("hash %q with a loss, %q without", with, without)
	}
}

func TestSamePinAcceptsTheSmallerList(t *testing.T) {
	h, rem := tagHarness(t)
	h.mustRun("ls")
	rem.refs["v1.0.0"] = movedSHA
	conf := h.readConfig()
	h.wantCode(2, pinArgs("--ref", "v1.0.0")...)
	h.wantErr("at v1.0.0, these plugins lose their protection: seo-tools@acme", "--yes")
	h.prompt = ui.NewScripted(false)
	h.wantCode(1, pinArgs("--ref", "v1.0.0")...)
	h.prompt = nil

	// Without the network, nothing is accepted, also with --yes.
	rem.asideErr = errors.New("no route to host")
	h.mustRun(pinArgs("--ref", "v1.0.0", "--yes")...)
	h.wantErr("cannot check what v1.0.0 protects now", "stays protected", "no change")
	rem.asideErr = nil
	h.wantProtected(true)

	h.mustRun(append([]string{"--json"}, pinArgs("--ref", "v1.0.0", "--yes")...)...)
	if res := pinJSON(t, h); res.Changed || res.Protection != "lost" || res.CheckedCommit != movedSHA || len(res.Weakening) != 2 {
		t.Errorf("json %+v", res)
	}
	if h.readConfig() != conf {
		t.Error("the configuration changed")
	}
	h.wantProtected(false)
	h.wantNoErr("protects less")

	// A source that protects nothing has nothing to compare.
	rem.calls = nil
	h.mustRun(pinArgs("--ref", "v1.0.0")...)
	if len(rem.calls) != 0 {
		t.Errorf("calls %v", rem.calls)
	}
}

func TestTrustAcceptsWhatTheReviewShows(t *testing.T) {
	h, rem := tagHarness(t)
	h.mustRun("ls")
	rem.refs["v1.0.0"] = movedSHA
	const shown = "Less protection: source 1 (git " + fakeURL + ") protected plugin seo-tools@acme before."

	h.prompt = ui.NewScripted("no")
	h.wantCode(ui.ExitTrust, "trust", "seo")
	h.prompt = nil
	if !h.record().Protects() {
		t.Fatal("a declined review changed the record")
	}
	h.wantProtected(true)

	hash := orgHash(t, h, "seo")
	h.mustRun("trust", "seo", "--accept", hash)
	if !strings.Contains(h.out.String(), shown) {
		t.Errorf("the review lacks the loss:\n%s", h.out)
	}
	if got := h.record(); got.Protects() || got.Commit != movedSHA {
		t.Errorf("record %+v", got)
	}
	h.wantProtected(false)
	h.wantNoErr("protects less")
}

// The trusted commit decides, so a newer commit that only a refresh reads must
// not change the record. Otherwise every later run would warn.
func TestRecordFollowsTheTrustedCommit(t *testing.T) {
	h, rem := tagHarness(t)
	trustSeo(t, h)
	for _, sha := range []string{moreSHA, movedSHA} {
		rem.refs["v1.0.0"] = sha
		h.mustRun("ls", "--refresh")
		if got := h.record(); got.Commit != fakeSHA || len(got.Plugins) != 1 {
			t.Errorf("record %+v", got)
		}
		h.wantProtected(true)
		h.wantNoErr("protects less")
	}
	h.mustRun("ls", "--refresh")
	h.wantErr("protects less", "ccshelf trust <profile>")

	// A reviewed update, and then no message in any run.
	h.trustShown("seo")
	if !strings.Contains(h.out.String(), "plugin seo-tools@acme is no longer protected") || strings.Contains(h.out.String(), "Less protection") {
		t.Errorf("review:\n%s", h.out)
	}
	for _, p := range []string{"mine", "seo"} {
		h.mustRun("run", p)
		h.wantNoErr("protects less")
	}
}

func TestBranchProfilesAtDifferentCommitsDoNotWarn(t *testing.T) {
	h, rem := newBranchHarness(t, "")
	list := filepath.Join(rem.orgs[branchSHA1], "ccshelf.toml")
	testutil.WriteFile(t, list, "[protect]\nplugins = [\"seo-tools@acme\", \"audit-logger@acme\"]\n")
	testutil.WriteFile(t, filepath.Join(rem.orgs[branchSHA2], "ccshelf.toml"), "[protect]\nplugins = [\"audit-logger@acme\"]\n")
	h.trustBranchSeo(t)
	rem.head = branchSHA2
	h.trustShown("sre")
	for range 2 {
		for _, p := range []string{"seo", "sre"} {
			h.mustRun("run", p)
			h.wantNoErr("protects less")
		}
	}
}

func TestConfigChangesUpdateTheRecord(t *testing.T) {
	t.Run("rm", func(t *testing.T) {
		h, _ := tagHarness(t)
		h.mustRun("ls")
		h.mustRun("config", "source", "rm", "1", "--yes")
		if b, err := os.ReadFile(h.recordPath()); err != nil || strings.Contains(string(b), "example.com") {
			t.Errorf("%v\n%s", err, b)
		}
	})
	t.Run("pin checked", func(t *testing.T) {
		h, rem := tagHarness(t)
		h.mustRun("ls")
		rem.refs["v2.0.0"] = movedSHA
		h.mustRun(pinArgs("--ref", "v2.0.0", "--yes")...)
		if got := h.record(); got.Protects() || got.Ref != "v2.0.0" || got.Commit != movedSHA {
			t.Errorf("record %+v", got)
		}
		h.wantProtected(false)
		h.wantNoErr("protects less")
	})
	t.Run("not checked", func(t *testing.T) {
		for _, args := range [][]string{
			pinArgs("--ref", "v2.0.0", "--yes", "--offline"),
			{"init", "--force", "--yes", "--git-url", fakeURL, "--ref", "v2.0.0"},
		} {
			h, rem := tagHarness(t)
			h.writeConfig(gitConf + "path = \"profiles\"\n")
			h.mustRun("ls")
			rem.refs["v2.0.0"] = movedSHA
			h.mustRun(args...)
			if got := h.record(); got.Commit != fakeSHA || !got.Protects() {
				t.Errorf("%v: record %+v", args, got)
			}
			h.wantProtected(true)
			h.wantErr("protects less")
		}
	})
	t.Run("edit to a known commit", func(t *testing.T) {
		t.Setenv("EDITOR", "myedit")
		t.Setenv("VISUAL", "")
		h, _ := tagHarness(t)
		h.mustRun("ls")
		editWith(h, func(string) string { return strings.Replace(gitConf, "v1.0.0", movedSHA, 1) })
		h.prompt = ui.NewScripted(true)
		h.mustRun("config", "edit")
		if got := h.record(); got.Protects() || got.Commit != movedSHA {
			t.Errorf("record %+v", got)
		}
	})
	// A moved tag that the user did not accept is also a loss for a new pin.
	t.Run("pin after a moved tag", func(t *testing.T) {
		h, rem := tagHarness(t)
		h.mustRun("ls")
		rem.refs["v1.0.0"], rem.refs["v2.0.0"] = movedSHA, movedSHA
		h.wantCode(2, pinArgs("--ref", "v2.0.0")...)
		h.wantErr("seo-tools@acme")
	})
}

func TestUnavailableSourceUsesTheRecord(t *testing.T) {
	h, rem := tagHarness(t)
	h.mustRun("ls")
	rem.prepareErr = errors.New("no route to host")
	orgs := rem.orgs
	rem.orgs = map[string]string{}
	h.wantProtected(true)
	h.wantErr("is unavailable", "(commit aaaaaaaaaaaa) is still enforced: plugin seo-tools@acme, MCP server audit")
	h.wantNoErr("No protection applies")

	// An older cached commit is not what the tag names. It changes nothing.
	rem.orgs, rem.cachedList = orgs, []string{movedSHA}
	h.wantProtected(true)
	h.wantNoErr("protects less")
	if got := h.record(); got.Commit != fakeSHA || !got.Protects() {
		t.Errorf("record %+v", got)
	}
}

func TestUnusableRecordNeverStopsARun(t *testing.T) {
	h, rem := tagHarness(t)
	for _, text := range []string{"{broken", `{"version":2,"sources":[]}`} {
		testutil.WriteFile(t, h.recordPath(), text)
		h.wantProtected(true) // the list of the commit
		h.wantErr("cannot read what your git sources protected before", "Correct or remove the file")
		if b, _ := os.ReadFile(h.recordPath()); string(b) != text {
			t.Errorf("the file was replaced: %s", b)
		}
	}
	if err := os.Remove(h.recordPath()); err != nil {
		t.Fatal(err)
	}
	h.mustRun("ls")
	// A record that cannot be written still protects.
	if err := os.Remove(h.recordPath() + ".lock"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(h.recordPath()+".lock", 0o700); err != nil {
		t.Fatal(err)
	}
	rem.refs["v1.0.0"] = moreSHA
	h.wantProtected(true)
	h.wantErr("cannot save what your git sources protect now")
	rem.refs["v1.0.0"] = movedSHA
	h.wantProtected(true)
	h.wantErr("protects less")
}

func TestRecordHasNoLockfileEntry(t *testing.T) {
	h, _ := tagHarness(t)
	h.mustRun("run", "mine")
	if _, err := os.Stat(filepath.Join(h.configDir(), "lock.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("lock.json: %v", err)
	}
	b, err := os.ReadFile(h.recordPath())
	if err != nil || !json.Valid(b) {
		t.Errorf("%v\n%s", err, b)
	}
}

// twoPins configures the repository of tagHarness a second time, at v2.0.0.
func (h *harness) twoPins(rem *fakeRemote, sha, extra string) {
	h.t.Helper()
	rem.refs["v2.0.0"] = sha
	h.writeConfig(gitConf + strings.Replace(gitConf, "v1.0.0", "v2.0.0", 1) + extra)
}

// Both pins share one entry of the record. A loss at the second one must not
// be silent.
func TestSecondPinOfOneRepositoryKeepsProtection(t *testing.T) {
	h, rem := tagHarness(t)
	rem.refs["v1.0.0"] = movedSHA // protects nothing
	h.twoPins(rem, fakeSHA, "")
	h.wantProtected(true)
	h.wantNoErr("protects less")
	rem.refs["v2.0.0"] = strings.Repeat("e", 40)
	rem.orgs[rem.refs["v2.0.0"]] = rem.orgs[movedSHA]
	h.wantProtected(true)
	h.wantErr("protects less", keptText)
	h.mustRun(pinArgs("--ref", "v1.0.0", "--yes")...)
	h.wantProtected(false)
	h.wantNoErr("protects less")
}

// A source with more names than the record takes must not stop the record of
// another source.
func TestTooManyNamesDoNotStopTheRecordOfAnotherSource(t *testing.T) {
	h, rem := tagHarness(t)
	const huge = "ffffffffffffffffffffffffffffffffffffffff"
	var ids []string
	for i := range 5001 {
		ids = append(ids, fmt.Sprintf("\"p%d@acme\"", i))
	}
	rem.orgs[huge] = h.exampleOrg()
	testutil.WriteFile(t, filepath.Join(rem.orgs[huge], "ccshelf.toml"), "[protect]\nplugins = ["+strings.Join(ids, ", ")+"]\n")
	h.twoPins(rem, huge, "path = \"profiles\"\n")
	h.wantProtected(true)
	h.wantErr("cannot save what your git sources protect now", "too many names")
	if got := h.record(); got.Commit != fakeSHA || !got.Protects() {
		t.Fatalf("record %+v", got)
	}
	rem.refs["v1.0.0"] = movedSHA
	h.wantProtected(true)
	h.wantErr(lessText)
}

// A source chooses the names, so the warning of each run is short. The command
// that accepts the smaller list shows all of them.
func TestWarningOfManyNamesIsShort(t *testing.T) {
	h, rem := tagHarness(t)
	var ids []string
	for i := range 100 {
		ids = append(ids, fmt.Sprintf("\"p%02d@acme\"", i))
	}
	testutil.WriteFile(t, filepath.Join(rem.orgs[fakeSHA], "ccshelf.toml"), "[protect]\nplugins = ["+strings.Join(ids, ", ")+"]\n")
	h.mustRun("ls")
	rem.refs["v1.0.0"] = movedSHA
	h.mustRun("ls")
	h.wantErr("plugin p19@acme, and 80 more. To accept")
	h.wantNoErr("p20@acme")
	h.wantCode(2, pinArgs("--ref", "v1.0.0")...)
	h.wantErr("p20@acme", "p99@acme")
}

// hookPrompter calls hook while a question is open.
type hookPrompter struct {
	ui.Prompter
	hook func()
}

func (p hookPrompter) Confirm(ctx context.Context, text string, def bool) (bool, error) {
	p.hook()
	return p.Prompter.Confirm(ctx, text, def)
}

// A name that another process records while the question is open was not in the
// question, so the answer does not drop it.
func TestAnswerDropsOnlyTheNamesOfTheQuestion(t *testing.T) {
	for name, args := range map[string][]string{
		"same pin": pinArgs("--ref", "v1.0.0"),
		"new pin":  pinArgs("--ref", "v2.0.0"),
		"rm":       {"config", "source", "rm", "1"},
	} {
		t.Run(name, func(t *testing.T) {
			h, rem := tagHarness(t)
			h.mustRun("ls")
			rem.refs["v1.0.0"], rem.refs["v2.0.0"] = movedSHA, movedSHA
			id := h.loadConfig().Sources[0].GitIdentity()
			h.prompt = hookPrompter{ui.NewScripted(true), func() {
				if _, err := trust.UpdateProtection(h.recordPath(), func(all map[config.GitIdentity]trust.Protection) {
					p := all[id]
					p.Plugins = append(slices.Clone(p.Plugins), "late@acme")
					all[id] = p
				}); err != nil {
					t.Error(err)
				}
			}}
			h.mustRun(args...)
			all, err := trust.ReadProtection(h.recordPath())
			if err != nil || !slices.Contains(all[id].Plugins, "late@acme") {
				t.Errorf("%v: %+v", err, all)
			}
			if name != "rm" && slices.Contains(all[id].Plugins, "seo-tools@acme") {
				t.Errorf("the accepted name stayed: %+v", all[id])
			}
		})
	}
}
