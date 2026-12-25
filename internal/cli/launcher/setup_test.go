package launcher

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yorch/ccshelf/internal/cache"
	"github.com/yorch/ccshelf/internal/profile/gitsource"
	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/ui"
	upd "github.com/yorch/ccshelf/internal/update"
	"github.com/yorch/ccshelf/internal/version"
)

type setupOut struct {
	Mode     string `json:"mode"`
	Findings []struct{ Severity, Code, Profile, Message, Hint string }
	Skipped  []struct{ Code, Reason string }
	Setup    struct {
		Areas    []struct{ Name, Status, Detail string }
		Sources  []struct{ State, Follows, Commit string }
		Profiles []struct {
			Name, State string
			RunRefused  bool `json:"run_refused"`
		}
	}
}

// doctorJSON runs doctor --json and decodes its data.
func (h *harness) doctorJSON(wantCode int, args ...string) setupOut {
	h.t.Helper()
	if code := h.run(append([]string{"--json", "doctor"}, args...)...); code != wantCode {
		h.t.Fatalf("doctor exited %d, want %d\n%s%s", code, wantCode, h.out, h.errb)
	}
	var env struct{ Data setupOut }
	if err := json.Unmarshal(h.out.Bytes(), &env); err != nil {
		h.t.Fatalf("%v\n%s", err, h.out)
	}
	if env.Data.Mode != "setup" {
		h.t.Fatalf("mode = %q", env.Data.Mode)
	}
	return env.Data
}

func (o setupOut) codes() []string {
	var out []string
	for _, f := range o.Findings {
		out = append(out, f.Code)
	}
	return out
}

func (o setupOut) hint(code string) string {
	for _, f := range o.Findings {
		if f.Code == code {
			return f.Severity + ": " + f.Hint
		}
	}
	return ""
}

func (o setupOut) area(name string) string {
	for _, a := range o.Setup.Areas {
		if a.Name == name {
			return a.Status
		}
	}
	return ""
}

func (o setupOut) profile(name string) string {
	for _, p := range o.Setup.Profiles {
		if p.Name == name {
			return p.State
		}
	}
	return ""
}

// tree lists every path under the isolated home with its size and time.
func (h *harness) tree() map[string]string {
	h.t.Helper()
	out := map[string]string{}
	for _, d := range h.dirs {
		err := filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			fi, err := e.Info()
			if err != nil {
				return err
			}
			out[p] = fi.Mode().String() + fi.ModTime().String()
			return nil
		})
		if err != nil {
			h.t.Fatal(err)
		}
	}
	return out
}

func TestDoctorSetupAgreesWithRunAboutPolicy(t *testing.T) {
	h := newHarness(t)
	h.useOrg(h.exampleOrg())
	h.writeManaged(`{"deniedMcpServers":[{"serverName":"pagerduty-ro"}]}`)

	// Not trusted yet: run asks for trust first, so this is only a warning.
	o := h.doctorJSON(0)
	if o.profile("sre") != "needs-trust" || o.area("policy") != "warn" {
		t.Errorf("untrusted: %+v", o)
	}
	h.mustRun("trust", "sre", "--accept", orgHash(t, h, "sre"))
	if code := h.run("run", "sre"); code != ui.ExitPolicy {
		t.Fatalf("run exited %d\n%s", code, h.errb)
	}
	o = h.doctorJSON(ui.ExitPolicy)
	if o.area("policy") != "error" || !slices.Contains(o.codes(), "POL005") {
		t.Errorf("trusted: %+v", o)
	}
	for _, p := range o.Setup.Profiles {
		if p.RunRefused != (p.Name == "sre") {
			t.Errorf("%s: run_refused = %v", p.Name, p.RunRefused)
		}
	}
	h.run("doctor", "--policy")
	if !strings.HasPrefix(h.out.String(), "Checking the setup of this machine") || !strings.Contains(h.out.String(), "capability matrix") {
		t.Errorf("text:\n%s", h.out)
	}
}

func TestDoctorSetupWritesNothing(t *testing.T) {
	h := newHarness(t)
	h.useOrg(h.exampleOrg())
	h.writeProfile("mine", "name = \"mine\"\n[plugins]\ninclude = [\"ghost@acme\"]\n")
	check := func(when string) {
		t.Helper()
		before := h.tree()
		h.doctorJSON(0)
		after := h.tree()
		for p, v := range after {
			if before[p] != v {
				t.Errorf("%s: doctor wrote %s", when, p)
			}
		}
		if len(after) != len(before) {
			t.Errorf("%s: %d paths before, %d after", when, len(before), len(after))
		}
	}
	check("first use")
	h.mustRun("trust", "sre", "--accept", orgHash(t, h, "sre"))
	check("after trust")
	if len(h.spawned) != 0 || h.started != 0 {
		t.Errorf("doctor started an install or claude: %v", h.spawned)
	}
}

func TestDoctorSetupTrustStates(t *testing.T) {
	h := newHarness(t)
	org := h.exampleOrg()
	h.useOrg(org)
	h.mustRun("trust", "sre", "--accept", orgHash(t, h, "sre"))
	o := h.doctorJSON(0)
	if o.profile("sre") != "ready" || o.profile("seo") != "needs-trust" || !slices.Contains(o.codes(), "DOC113") {
		t.Fatalf("%+v", o)
	}
	p := filepath.Join(org, "profiles", "sre.toml")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	testutil.WriteFile(t, p, strings.Replace(string(b), `on_blocked = "fail"`, `on_blocked = "warn"`, 1))
	o = h.doctorJSON(0)
	if o.profile("sre") != "changed" || o.hint("DOC114") != "warning: run: ccshelf trust sre" {
		t.Errorf("changed: %q %q", o.profile("sre"), o.hint("DOC114"))
	}
	// A trusted profile that no longer resolves is an error, and the rest is
	// still checked.
	testutil.WriteFile(t, p, "name = \"sre\"\nhooks = 1\n")
	o = h.doctorJSON(1)
	if o.profile("sre") != "invalid" || o.profile("seo") != "needs-trust" || o.area("profiles") != "error" {
		t.Errorf("invalid: %+v", o)
	}
}

func TestDoctorSetupMissingPluginsAndMemo(t *testing.T) {
	h := newHarness(t)
	h.writeProfile("one", "name = \"one\"\n[plugins]\ninclude = [\"ghost@acme\", \"x@other\"]\n")
	h.writeProfile("two", "name = \"two\"\n[plugins]\ninclude = [\"x@other\"]\n")
	log := filepath.Join(t.TempDir(), "log")
	t.Setenv("FAKE_CLAUDE_LOG", log)
	o := h.doctorJSON(0)
	if got := o.hint("DOC118"); !strings.Contains(got, "--install-missing one") {
		t.Errorf("DOC118 hint %q", got)
	}
	if got := o.hint("DOC119"); !strings.Contains(got, "/plugin marketplace add") {
		t.Errorf("DOC119 hint %q", got)
	}
	if n := len(o.Findings); n != 3 { // with DOC106: no configuration file
		t.Errorf("%d findings: %v", n, o.codes())
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(strings.TrimSpace(string(b)), "\n") + 1; n != 3 {
		t.Errorf("claude was called %d times, want 3 (version, plugins, marketplaces)\n%s", n, b)
	}
}

func TestDoctorSetupSources(t *testing.T) {
	h := newHarness(t)
	h.writeProfile("mine", "name = \"mine\"\n")
	rem := newRemote(h)
	h.useFakeGit(rem)

	// Never fetched: no network, and the personal profile is still checked.
	o := h.doctorJSON(0)
	if o.Setup.Sources[0].State != "not-cached" || o.hint("DOC110") != "warning: run: ccshelf ls" || o.profile("mine") != "ready" {
		t.Errorf("not cached: %+v", o)
	}
	// Cached: the newest commit is used.
	rem.cachedList = []string{fakeSHA}
	o = h.doctorJSON(0)
	if s := o.Setup.Sources[0]; s.State != "ok" || s.Commit != fakeSHA || s.Follows != "tag v1.0.0" || o.profile("sre") != "needs-trust" {
		t.Errorf("cached: %+v", o)
	}
	// A cache that fails its check does not stop the rest.
	rem.cachedErr = errors.New("tampered \x1b[31mcheckout")
	o = h.doctorJSON(0)
	if o.hint("DOC109") == "" || o.profile("mine") != "ready" || strings.Contains(h.out.String(), `\u001b`) {
		t.Errorf("failed: %s", h.out)
	}
	if slices.Contains(rem.calls, "prepare") {
		t.Errorf("doctor used the network: %v", rem.calls)
	}
}

func TestDoctorSetupBrokenOrgConfig(t *testing.T) {
	h := newHarness(t)
	org := h.exampleOrg()
	h.useOrg(org)
	h.writeProfile("mine", "name = \"mine\"\n")
	testutil.WriteFile(t, filepath.Join(org, "ccshelf.toml"), "[protect]\nplugins = 3\n")
	if code := h.run("run", "mine"); code != 1 {
		t.Fatalf("run exited %d", code)
	}
	o := h.doctorJSON(1)
	if !slices.Contains(o.codes(), "DOC111") || o.area("sources") != "error" || o.profile("mine") != "ready" {
		t.Errorf("%+v", o)
	}
}

func TestDoctorSetupBranchProfileKeepsItsCommit(t *testing.T) {
	h, rem := newBranchHarness(t, "")
	h.trustBranchSeo(t)
	h.mustRun("trust", "sre", "--accept", orgHash(t, h, "sre"))
	rem.head = branchSHA2
	h.prompt = ui.NewScripted("yes", true)
	h.now = h.now.Add(25 * time.Hour)
	h.mustRun("run", "seo")
	h.prompt = nil
	rem.reset()
	o := h.doctorJSON(0)
	if o.profile("seo") != "ready" || o.profile("sre") != "ready" {
		t.Errorf("seo %q sre %q", o.profile("seo"), o.profile("sre"))
	}
	if rem.resolves != 0 || len(rem.prepares) != 0 || len(rem.atFetched) != 0 {
		t.Errorf("network use: %d %v %v", rem.resolves, rem.prepares, rem.atFetched)
	}
}

func TestDoctorSetupConfigAndAccounts(t *testing.T) {
	h := newHarness(t)
	h.writeConfig("nonsense = 1\n")
	o := h.doctorJSON(1)
	if o.area("config") != "error" || o.area("sources") != "skipped" || o.area("claude") != "ok" || o.area("policy") != "ok" {
		t.Errorf("invalid config: %+v", o.Setup.Areas)
	}

	dir := filepath.Join(t.TempDir(), "gone")
	h.writeConfig("default_account = \"work\"\n[accounts.work]\nconfig_dir = " + tomlString(dir) + "\n")
	o = h.doctorJSON(0)
	if o.area("accounts") != "warn" || !strings.Contains(o.hint("DOC107"), "account add work --dir") {
		t.Errorf("account dir: %+v", o.Findings)
	}
	// The hint works.
	h.mustRun("account", "add", "work", "--dir", dir)
	if o = h.doctorJSON(0); o.area("accounts") != "ok" {
		t.Errorf("after the hint: %+v", o.Findings)
	}
	if code := h.run("doctor", "--account", "nobody"); code != ui.ExitUsage {
		t.Errorf("unknown --account: exit %d", code)
	}
}

func TestDoctorSetupClaudeProblems(t *testing.T) {
	h := newHarness(t)
	h.writeProfile("mine", "name = \"mine\"\n[plugins]\ninclude = [\"ghost@acme\"]\n")
	h.g.ClaudePath = filepath.Join(t.TempDir(), "absent")
	o := h.doctorJSON(1)
	if o.area("claude") != "error" || o.area("plugins") != "skipped" || o.profile("mine") != "ready" {
		t.Errorf("missing claude: %+v", o)
	}
	h.g.ClaudePath = h.claude
	t.Setenv("FAKE_CLAUDE_MARKETPLACES_FAIL", "1")
	o = h.doctorJSON(0)
	if !slices.Contains(o.codes(), "DOC104") || !slices.Contains(o.codes(), "DOC118") {
		t.Errorf("marketplace list fails: %v", o.codes())
	}
}

func TestDoctorSetupUpdateFromTheCache(t *testing.T) {
	old := version.Version
	t.Cleanup(func() { version.Version = old })
	version.Version = "0.1.0"
	h := newHarness(t)
	o := h.doctorJSON(0)
	if len(o.Skipped) != 1 || !strings.Contains(o.Skipped[0].Reason, "ccshelf update --check") {
		t.Errorf("no record: %+v", o.Skipped)
	}
	dir, err := cache.Dir()
	if err != nil {
		t.Fatal(err)
	}
	st := upd.State{LastCheck: time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC), Latest: "0.2.0"}
	if err := upd.SaveState(dir, st); err != nil {
		t.Fatal(err)
	}
	if o = h.doctorJSON(0); o.hint("DOC120") != "info: run: ccshelf update" {
		t.Errorf("recorded: %+v", o)
	}
}

func TestDoctorSetupNotCachedParentIsOneWarning(t *testing.T) {
	h := newHarness(t)
	rem := newRemote(h)
	rem.cachedErr = gitsource.ErrNotCached
	h.useFakeGit(rem)
	h.writeProfile("child", "name = \"child\"\nextends = [\"sre\"]\n")
	o := h.doctorJSON(0)
	if o.profile("child") != "invalid" || o.area("profiles") != "warn" {
		t.Errorf("%+v", o)
	}
}

func TestDoctorSetupStopsAskingASilentClaude(t *testing.T) {
	old := setupClaudeTimeout
	t.Cleanup(func() { setupClaudeTimeout = old })
	setupClaudeTimeout = time.Nanosecond
	h := newHarness(t)
	h.writeProfile("mine", "name = \"mine\"\n[plugins]\ninclude = [\"ghost@acme\"]\n")
	log := filepath.Join(t.TempDir(), "log")
	t.Setenv("FAKE_CLAUDE_LOG", log)
	o := h.doctorJSON(1) // run needs the plugin list too
	if o.area("claude") != "warn" || !slices.Contains(o.codes(), "DOC103") || o.profile("mine") != "ready" {
		t.Errorf("%+v", o)
	}
	if b, err := os.ReadFile(log); err == nil {
		t.Errorf("claude was asked again:\n%s", b)
	}
}

// TestDoctorSetupUsesTheAccountOfARun: --account claude-default removes
// CLAUDE_CONFIG_DIR for claude, so doctor must not ask about the other account.
func TestDoctorSetupUsesTheAccountOfARun(t *testing.T) {
	h := newHarness(t)
	h.writeProfile("mine", "name = \"mine\"\n[plugins]\ninclude = [\"ghost@acme\"]\n")
	log := filepath.Join(t.TempDir(), "log")
	t.Setenv("FAKE_CLAUDE_LOG", log)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(t.TempDir(), "elsewhere"))
	h.doctorJSON(0, "--account", "claude-default")
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "elsewhere") {
		t.Errorf("claude got the CLAUDE_CONFIG_DIR of the environment:\n%s", b)
	}
}

// TestDoctorSetupAcceptsTheDefaultAccountOfAPluginSource: claude-default and no
// account are the same directory, so run and doctor both accept the profile.
func TestDoctorSetupAcceptsTheDefaultAccountOfAPluginSource(t *testing.T) {
	h := newHarness(t)
	install := filepath.Join(t.TempDir(), "orgplugin")
	testutil.WriteFile(t, filepath.Join(install, "profiles", "pp.toml"), "name = \"pp\"\naccount = \"claude-default\"\n")
	b, err := json.Marshal([]map[string]any{{
		"id": "orgprofiles@acme", "version": "1.0.0", "scope": "user", "enabled": true, "installPath": filepath.ToSlash(install),
	}})
	if err != nil {
		t.Fatal(err)
	}
	pl := filepath.Join(t.TempDir(), "plugins.json")
	testutil.WriteFile(t, pl, string(b))
	t.Setenv("FAKE_CLAUDE_PLUGINS", pl)
	h.writeConfig("[[sources]]\ntype = \"plugin\"\nplugin = \"orgprofiles@acme\"\n")
	h.mustRun("trust", "pp", "--accept", orgHash(t, h, "pp"))
	h.mustRun("run", "pp")
	if o := h.doctorJSON(0); o.profile("pp") != "ready" || slices.Contains(o.codes(), "DOC108") {
		t.Errorf("%+v", o)
	}
}

func TestDoctorReportsReducedProtection(t *testing.T) {
	h, rem := tagHarness(t)
	h.mustRun("ls")
	rem.refs["v1.0.0"], rem.cachedList = movedSHA, []string{fakeSHA}
	before := h.tree()
	if o := h.doctorJSON(0, "--setup"); slices.Contains(o.codes(), "DOC123") {
		t.Errorf("codes %v", o.codes())
	}
	h.mustRun("ls") // reads the new commit
	rem.cachedList = []string{movedSHA, fakeSHA}
	o := h.doctorJSON(0, "--setup")
	if !strings.Contains(o.hint("DOC123"), sameCmd) {
		t.Errorf("codes %v hint %q", o.codes(), o.hint("DOC123"))
	}
	if after := h.tree(); before[h.recordPath()] != after[h.recordPath()] {
		t.Error("the record changed")
	}
	testutil.WriteFile(t, h.recordPath(), "{broken")
	if o := h.doctorJSON(0, "--setup"); !slices.Contains(o.codes(), "DOC123") {
		t.Errorf("codes %v", o.codes())
	}
}
