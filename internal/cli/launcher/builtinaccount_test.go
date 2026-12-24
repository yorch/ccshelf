package launcher

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/ui"
)

const workDefault = "default_account = \"work\"\n[accounts.work]\nconfig_dir = \"~/.claude-work\"\n"

type dryRun struct {
	Account  string            `json:"account"`
	Env      map[string]string `json:"env"`
	UnsetEnv []string          `json:"unset_env"`
}

func dryRunOf(t *testing.T, h *harness, args ...string) dryRun {
	t.Helper()
	h.mustRun(append([]string{"--json"}, args...)...)
	var doc struct{ Data dryRun }
	if err := json.Unmarshal(h.out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Data
}

// TestClaudeDefaultAccount: the original login stays reachable when
// default_account names another account.
func TestClaudeDefaultAccount(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(workDefault)
	h.writeProfile("w", "name = \"w\"\n")
	h.writeProfile("own", "name = \"own\"\naccount = \"claude-default\"\n")
	h.writeProfile("acct", "name = \"acct\"\naccount = \"work\"\n")

	if d := dryRunOf(t, h, "dry-run", "w"); d.Account != "work" || d.Env["CLAUDE_CONFIG_DIR"] == "" {
		t.Errorf("default_account: %+v", d)
	}
	for _, args := range [][]string{{"--account", "claude-default", "dry-run", "w"}, {"--account", "claude-default", "dry-run", "acct"}, {"dry-run", "own"}} {
		if d := dryRunOf(t, h, args...); d.Account != "claude-default" || len(d.Env) != 0 || len(d.UnsetEnv) != 0 {
			t.Errorf("%q: %+v", args, d)
		}
	}

	// The flag wins over the environment, and then the child must not see the
	// variable at all. Without the flag, the environment wins as before.
	env := filepath.Join(t.TempDir(), "other")
	t.Setenv("CLAUDE_CONFIG_DIR", env)
	if d := dryRunOf(t, h, "--account", "claude-default", "dry-run", "w"); !slices.Equal(d.UnsetEnv, []string{"CLAUDE_CONFIG_DIR"}) {
		t.Errorf("with the variable: %+v", d)
	}
	h.mustRun("--account", "claude-default", "dry-run", "w")
	if !strings.HasPrefix(h.out.String(), "env -u CLAUDE_CONFIG_DIR ") {
		t.Errorf("command: %s", h.out)
	}
	h.mustRun("--account", "claude-default", "run", "w")
	if slices.ContainsFunc(h.startEnv, func(e string) bool { return strings.HasPrefix(e, "CLAUDE_CONFIG_DIR=") }) {
		t.Error("the child still gets CLAUDE_CONFIG_DIR")
	}
	h.wantErr("--account claude-default overrides CLAUDE_CONFIG_DIR")
	if d := dryRunOf(t, h, "dry-run", "own"); d.Account != "" || len(d.UnsetEnv) != 0 {
		t.Errorf("environment over profile: %+v", d)
	}
}

func TestClaudeDefaultAccountName(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(workDefault)
	h.mustRun("account", "ls")
	if out := h.out.String(); !strings.Contains(out, "claude-default") || !strings.Contains(out, filepath.Join(h.dirs["HOME"], ".claude")) {
		t.Errorf("ls: %s", out)
	}
	if code := h.run("account", "add", "claude-default"); code != ui.ExitFailure || !strings.Contains(h.errb.String(), "is reserved") {
		t.Errorf("add: exit %d %s", code, h.errb)
	}
	if code := h.run("config", "set", "default_account", "claude-default", "--yes"); code == 0 || !strings.Contains(h.errb.String(), "config unset default_account") {
		t.Errorf("set: exit %d %s", code, h.errb)
	}

	// An account that a configuration already has under this name wins.
	dir := filepath.Join(t.TempDir(), "own")
	h.writeConfig("default_account = \"claude-default\"\n[accounts.claude-default]\nconfig_dir = '" + dir + "'\n")
	h.writeProfile("w", "name = \"w\"\n")
	if d := dryRunOf(t, h, "--account", "claude-default", "dry-run", "w"); d.Env["CLAUDE_CONFIG_DIR"] != dir {
		t.Errorf("own account: %+v", d)
	}
	h.mustRun("account", "ls")
	if n := strings.Count(h.out.String(), "claude-default"); n != 1 {
		t.Errorf("ls: %s", h.out)
	}
}

// doctor asks claude about the account that a run would use.
func TestDoctorSetupClaudeDefault(t *testing.T) {
	h := newHarness(t)
	h.writeProfile("w", "name = \"w\"\n")
	log := filepath.Join(t.TempDir(), "log")
	t.Setenv("FAKE_CLAUDE_LOG", log)
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h.doctorJSON(0, "--account", "claude-default")
	if got := mustRead(t, log); !strings.Contains(got, `"plugin","list"`) || strings.Contains(got, "CLAUDE_CONFIG_DIR") {
		t.Errorf("claude ran with CLAUDE_CONFIG_DIR:\n%s", got)
	}
}
