package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/profile/gitsource"
	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/trust"
	"github.com/yorch/ccshelf/internal/ui"
)

// inputHookPrompt runs hook just before it answers a line prompt, like a process
// that changes files while the prompt is open.
type inputHookPrompt struct {
	*ui.Scripted
	hook func()
}

func (p *inputHookPrompt) Input(ctx context.Context, text, def string, validate func(string) error) (string, error) {
	p.hook()
	return p.Scripted.Input(ctx, text, def, validate)
}

func (h *harness) readFile(path string) string {
	h.t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		h.t.Fatal(err)
	}
	return string(b)
}

func (h *harness) stderrHas(want ...string) {
	h.t.Helper()
	for _, w := range want {
		if !strings.Contains(h.errb.String(), w) {
			h.t.Errorf("stderr lacks %q:\n%s", w, h.errb)
		}
	}
}

func dirSourceTOML(path string) string {
	return "[[sources]]\ntype = \"dir\"\npath = " + tomlString(path) + "\n"
}

func TestTrustProjectRefusesFolderChangedWhilePrompting(t *testing.T) {
	h := newHarness(t)
	h.writeConfig("[trust]\ntrust_project_profiles = true\n")
	file := filepath.Join(h.cwd, ".ccshelf", "profiles", "p.toml")
	testutil.WriteFile(t, file, "name = \"p\"\n")
	h.prompt = &inputHookPrompt{Scripted: ui.NewScripted("yes"), hook: func() {
		testutil.WriteFile(t, file, "name = \"p\"\ndescription = \"unseen\"\n")
	}}
	if code := h.run("trust", "--project"); code != ui.ExitTrust {
		t.Fatalf("code %d, want %d\n%s", code, ui.ExitTrust, h.errb)
	}
	h.stderrHas("changed after its hash was shown", "ccshelf trust --project")
	pp, err := config.ProjectTrustPath()
	if err != nil {
		t.Fatal(err)
	}
	ps, err := trust.OpenProjects(pp)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(ps.List()); n != 0 {
		t.Errorf("%d records written for content that nobody saw", n)
	}
	// An unchanged folder is still accepted.
	h.prompt = ui.NewScripted("yes")
	h.mustRun("trust", "--project")
}

func TestDiffComparesDefinitionsAndValues(t *testing.T) {
	h := newHarness(t)
	h.writeProfile("a", "name = \"a\"\ndescription = \"x\"\n[session.env]\nCCSHELF_VAR_FOO = \"one-value\"\n")
	h.writeProfile("b", "name = \"b\"\ndescription = \"x\"\n[session.env]\nCCSHELF_VAR_FOO = \"two-value\"\n")
	h.mustRun("diff", "a", "b")
	if out := h.out.String(); !strings.Contains(out, "~ CCSHELF_VAR_FOO (differs)") {
		t.Errorf("env: %s", out)
	}
	if all := h.out.String() + h.errb.String(); strings.Contains(all, "one-value") || strings.Contains(all, "two-value") {
		t.Errorf("an environment value was printed: %s", all)
	}

	// The same server name with another definition in another source.
	org := t.TempDir()
	reg := func(arg string) string {
		return "[servers.gh]\ntype = \"stdio\"\ncommand = \"npx\"\nargs = [\"" + arg + "\"]\n"
	}
	testutil.WriteFile(t, filepath.Join(h.configDir(), "mcp", "registry.toml"), reg("one"))
	testutil.WriteFile(t, filepath.Join(org, "mcp", "registry.toml"), reg("evil"))
	h.writeProfile("c", "name = \"c\"\ndescription = \"x\"\n[mcp]\nservers = [\"gh\"]\n")
	testutil.WriteFile(t, filepath.Join(org, "profiles", "d.toml"), "name = \"d\"\ndescription = \"x\"\n[mcp]\nservers = [\"gh\"]\n")
	h.writeConfig(dirSourceTOML(filepath.Join(org, "profiles")))
	h.mustRun("--json", "diff", "c", "d")
	var env struct {
		Data diffDoc `json:"data"`
	}
	if err := json.Unmarshal(h.out.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	d := env.Data
	if d.Identical || len(d.Lists) != 1 || d.Lists[0].Field != "mcp.servers" || strings.Join(d.Lists[0].Changed, ",") != "gh" {
		t.Errorf("mcp: %+v", d)
	}
}

func TestInitForceKeepsBackupAndNamesWhatIsDropped(t *testing.T) {
	h := newHarness(t)
	old := "# mine\n[trust]\non_change = \"fail\"\n[accounts.work]\nconfig_dir = \"~/.claude-work\"\n" + dirSourceTOML(h.dirs["WORK"])
	h.writeConfig(old)
	h.mustRun("init", "--force")
	h.stderrHas("trust.on_change", "accounts (work)", "profile sources (1)", "config.toml.bak")
	if got := h.readFile(h.configFile() + ".bak"); got != old {
		t.Errorf("backup:\n%s", got)
	}
	// The same command again must not replace the backup of the original.
	h.mustRun("init", "--force")
	if got := h.readFile(h.configFile() + ".bak"); got != old {
		t.Errorf("backup after a repeat:\n%s", got)
	}

	// An invalid old file is still backed up.
	h.writeConfig("not = [valid")
	h.wantCode(2, "init", "--force", "--update-mode", "notify")
	h.stderrHas("cannot check which plugins", "--yes")
	h.mustRun("init", "--force", "--update-mode", "notify", "--yes")
	h.stderrHas("is invalid")
	if got := h.readFile(h.configFile() + ".bak"); got != "not = [valid" {
		t.Errorf("backup of an invalid file: %q", got)
	}
}

func TestInitForceRefusesFileChangedMeanwhile(t *testing.T) {
	h := newHarness(t)
	h.writeConfig("")
	h.prompt = &inputHookPrompt{Scripted: ui.NewScripted("", "", "", false, true), hook: func() { h.writeConfig("default_account = \"\"\n") }}
	if code := h.run("init", "--force"); code != ui.ExitFailure {
		t.Fatalf("code %d\n%s", code, h.errb)
	}
	h.stderrHas("changed since it was read")
}

func TestInitExistsHintNamesTheCommandThatAdds(t *testing.T) {
	h := newHarness(t)
	h.writeConfig("")
	if code := h.run("init", "--git-url", "https://example.com/acme/data.git", "--ref", "v1.0.0"); code != ui.ExitFailure {
		t.Fatalf("code %d", code)
	}
	h.stderrHas("ccshelf config source add --git-url https://example.com/acme/data.git --ref v1.0.0", "config.toml.bak")
	h.run("init", "--account-name", "work")
	h.stderrHas("ccshelf account add work")
}

func TestInitChecksEverythingBeforeItWrites(t *testing.T) {
	h := newHarness(t)
	if code := h.run("init", "--account-name", "work", "--account-dir", filepath.Join("rel", "x")); code == 0 {
		t.Fatal("a relative account directory was accepted")
	}
	assertInitAbsent(t, h)
	// The corrected command works without --force, and prints the directory
	// once, under the header that account add uses.
	dir := filepath.Join(h.dirs["HOME"], "acct")
	h.mustRun("init", "--account-name", "work", "--account-dir", dir)
	if !strings.Contains(h.out.String(), "One-time steps") || strings.Contains(h.out.String(), "uses "+dir) {
		t.Errorf("steps: %s", h.out)
	}
	h.mustRun("account", "ls")
	if !strings.Contains(h.out.String(), "work") {
		t.Errorf("account not saved: %s", h.out)
	}
}

func TestInitLocalDirectoryErrors(t *testing.T) {
	h := newHarness(t)
	if code := h.run("init", "--dir", "./profiles"); code != ui.ExitUsage {
		t.Fatalf("code %d", code)
	}
	h.stderrHas("a dir source is an absolute path")
	if strings.Contains(h.errb.String(), "--ref") {
		t.Errorf("hint for another kind of source: %s", h.errb)
	}
	// The wizard asks again instead of losing all answers at the end.
	sc := ui.NewScripted("", "./profiles")
	h.prompt = sc
	if code := h.run("init"); code == 0 {
		t.Fatal("a relative directory was accepted")
	}
	if last := sc.Asked[len(sc.Asked)-1]; !strings.Contains(last, "local profiles directory") {
		t.Errorf("the answer was not checked at its question, last asked %q", last)
	}
}

func TestOrphanFlagsAreUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"config", "source", "add", "--ref", "v9"},
		{"config", "source", "add", "--branch", "main"},
		{"config", "source", "add", "--path", "foo"},
		{"config", "source", "add", "--marketplace", "acme/x"},
		{"init", "--account-dir", "~/x", "--update-mode", "off"},
		{"init", "--path", "x", "--update-mode", "off"},
		{"trust", "mine", "--project"},
		{"trust", "mine", "--revoke", "--accept", "x"},
	} {
		h := newHarness(t)
		if args[0] == "config" {
			h.writeConfig("")
		}
		testutil.WriteFile(t, filepath.Join(h.cwd, ".ccshelf", "profiles", "p.toml"), "name = \"p\"\n")
		sc := ui.NewScripted()
		h.prompt = sc
		if code := h.run(args...); code != ui.ExitUsage || len(sc.Asked) != 0 {
			t.Errorf("%v: code %d, asked %v\n%s", args, code, sc.Asked, h.errb)
		}
	}
}

func TestUnresolvableDirSourceDoesNotStopTheOthers(t *testing.T) {
	t.Setenv("CCSHELF_TEST_TEAM", "")
	h := newHarness(t)
	h.writeProfile("mine", personalMine)
	h.writeConfig("")
	h.mustRun("config", "source", "add", "--dir", "$CCSHELF_TEST_TEAM/profiles", "--yes")
	h.stderrHas("source 1", "CCSHELF_TEST_TEAM is not set")

	h.mustRun("ls")
	h.stderrHas("source 1", "unavailable", "CCSHELF_TEST_TEAM is not set")
	if !strings.Contains(h.out.String(), "mine") {
		t.Errorf("ls: %s", h.out)
	}
	h.mustRun("run", "mine")
	h.mustRun("shell-init", "bash")
	if !strings.Contains(h.out.String(), "cs-mine") {
		t.Errorf("shell-init: %s", h.out)
	}
	h.stderrHas("source 1")
	if code := h.run("run", "team"); code != ui.ExitFailure {
		t.Errorf("a profile that may be in the unavailable source: code %d", code)
	}
}

func TestMissingDirSourceIsReported(t *testing.T) {
	h := newHarness(t)
	h.writeProfile("mine", personalMine)
	h.writeConfig("")
	typo := filepath.Join(h.dirs["WORK"], "typo")
	h.mustRun("config", "source", "add", "--dir", typo)
	h.stderrHas("does not exist")
	h.mustRun("ls")
	h.stderrHas("source 1", "does not exist")
	h.mustRun("run", "mine")
	h.stderrHas("source 1", "does not exist")
	h.run("run", "x")
	h.stderrHas("does not exist")
}

func TestMissingProfilesFolderKeepsProtectedPlugins(t *testing.T) {
	h := newHarness(t)
	org := h.exampleOrg()
	if err := os.WriteFile(filepath.Join(org, "ccshelf.toml"), []byte("[protect]\nplugins = [\"seo-tools@acme\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.useOrg(org)
	if err := os.Rename(filepath.Join(org, "profiles"), filepath.Join(org, "moved")); err != nil {
		t.Fatal(err)
	}
	h.writeProfile("mine", personalMine)
	h.mustRun("run", "mine")
	h.stderrHas("does not exist")
	if h.pluginWritten("seo-tools@acme") {
		t.Error("a protected plugin was masked")
	}
}

func TestLsMarksProfilesThatDoNotResolve(t *testing.T) {
	h := newHarness(t)
	h.writeProfile("mine", "name = \"mine\"\ndescription = \"x\"\nextends = [\"gone\"]\n")
	h.mustRun("ls")
	if out := h.out.String(); !strings.Contains(out, "invalid") || !strings.Contains(out, "gone") {
		t.Errorf("ls: %s", out)
	}
	h.mustRun("--json", "ls")
	if out := h.out.String(); strings.Contains(out, `"active"`) || !strings.Contains(out, `"error"`) {
		t.Errorf("ls --json: %s", out)
	}
}

func TestRevokeNeedsNoSource(t *testing.T) {
	h := newHarness(t)
	rem := newRemote(h)
	h.useFakeGit(rem)
	trustSeo(t, h)
	if code := h.run("trust", "seo", "--accept", strings.Repeat("0", 64)); code != ui.ExitTrust {
		t.Errorf("a wrong hash for a trusted profile: code %d\n%s", code, h.errb)
	}
	h.newGit = func(gitsource.Options) (PreparedSource, error) {
		t.Error("revoke opened a source")
		return nil, errors.New("offline")
	}
	h.prompt = ui.NewScripted(0)
	h.mustRun("trust", "--revoke")
	h.stderrHas("trust for seo removed", "Equivalent: ccshelf trust seo --revoke")
	if code := h.run("trust", "seo", "--revoke"); code != ui.ExitFailure {
		t.Errorf("second revoke: code %d", code)
	}
}

func TestEquivalentCommandKeepsConfigFlag(t *testing.T) {
	h := newHarness(t)
	cc := &clicore.Context{Env: &clicore.Env{Streams: ui.Streams{Err: h.errb}, GOOS: "linux"}, G: &clicore.Globals{ConfigPath: "other.toml"}}
	printEquivalent(cc, ui.NewRecorder("config", "set", "update.mode", "notify"))
	h.stderrHas("Equivalent: ccshelf config set update.mode notify --config other.toml")
}

func TestMissingExplicitConfigIsRefused(t *testing.T) {
	h := newHarness(t)
	h.writeProfile("mine", personalMine)
	missing := filepath.Join(h.dirs["WORK"], "nope.toml")
	for _, args := range [][]string{
		{"ls"},
		{"run", "mine"},
		{"dry-run", "mine"},
		{"show", "mine"},
		{"trust", "mine"},
		{"shell-init", "bash"},
		{"account", "ls"},
		{"account", "rm", "x"},
		{"config", "show"},
		{"config", "source", "ls"},
	} {
		h.wantCode(1, append([]string{"--config", missing}, args...)...)
		h.wantErr("nope.toml does not exist", "ccshelf init")
		if h.startArgs != nil {
			t.Fatalf("%v started claude", args)
		}
	}
	h.wantCode(1, "--config", missing, "config", "set", "ui.color", "never")
	if left, _ := filepath.Glob(missing + "*"); len(left) != 0 {
		t.Fatalf("a refused command wrote %v", left)
	}
	for _, args := range [][]string{{"config", "path"}, {"version"}, {"completion", "bash"}, {"init"}} {
		h.mustRun(append([]string{"--config", missing}, args...)...)
		if strings.Contains(h.errb.String(), "does not exist") {
			t.Errorf("%v: %s", args, h.errb)
		}
	}
	h.mustRun("--config", filepath.Join(h.dirs["WORK"], "new.toml"), "account", "add", "work")
	h.g.ConfigPath = ""
	h.mustRun("ls")
	if strings.Contains(h.errb.String(), "does not exist") {
		t.Errorf("the default path must not warn: %s", h.errb)
	}
}

// "show" prints "sha256:<hash>", so --accept takes that form too. It still
// compares the whole hash.
func TestTrustAcceptsThePrefixedHash(t *testing.T) {
	h := newHarness(t)
	h.useFakeGit(newRemote(h))
	hash := orgHash(t, h, "seo")
	h.mustRun("show", "seo")
	if !strings.Contains(h.out.String(), "sha256:"+hash) {
		t.Fatalf("show does not print the prefixed hash:\n%s", h.out)
	}
	bad := []string{
		"sha256:", "sha256:" + hash[:63], "sha256:" + hash[:12], "sha256:" + hash + "0", "sha256:sha256:" + hash,
		"SHA256:" + hash, "sha256:" + strings.Repeat("0", 64), " sha256:" + hash, "sha256:" + hash + "\n",
	}
	for _, b := range bad {
		if code := h.run("trust", "seo", "--accept", b); code != ui.ExitTrust {
			t.Errorf("--accept %q: code %d, want %d\n%s", b, code, ui.ExitTrust, h.errb)
		}
	}
	h.mustRun("trust", "seo", "--accept", "sha256:"+hash)
	// The already trusted path compares too.
	h.mustRun("trust", "seo", "--accept", "sha256:"+hash)
	h.mustRun("run", "seo")
}
