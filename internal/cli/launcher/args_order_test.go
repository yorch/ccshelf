package launcher

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/pflag"

	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/ui"
)

// promptSeen runs the fake claude with args and returns the arguments that it
// took as the prompt. The fake exits 1 when a variadic option swallows one.
func promptSeen(t *testing.T, bin string, args []string) []string {
	t.Helper()
	log := filepath.Join(t.TempDir(), "log")
	cmd := exec.Command(bin, args...)
	cmd.Env = testutil.Environ(map[string]string{"FAKE_CLAUDE_LOG": log})
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("claude %v: %v\n%s", args, err, out)
		return nil
	}
	inv := testutil.ReadLog(t, log)
	if len(inv) != 1 {
		t.Fatalf("%d invocations", len(inv))
	}
	return inv[0].Prompt
}

// TestPassthroughPromptIsNeverSwallowed covers every combination of the parts
// that add arguments to the claude command.
func TestPassthroughPromptIsNeverSwallowed(t *testing.T) {
	const prompt = "fix the bug"
	h := newHarness(t)
	h.writePrompt("sys.md", "System.\n")
	h.writePrompt("ins.md", "Instructions.\n")
	testutil.WriteFile(t, filepath.Join(h.configDir(), "mcp", "registry.toml"), "[servers.docs]\ntype = \"stdio\"\ncommand = \"docs-server\"\n")
	extra := t.TempDir()
	for i := range 1 << 6 {
		on := func(bit int) bool { return i&(1<<bit) != 0 }
		body := personalMine
		if on(1) || on(2) {
			body += fmt.Sprintf("[mcp]\nstrict = %v\n", on(2))
			if on(1) {
				body += "servers = [\"docs\"]\n"
			}
		}
		if on(3) {
			body += "[instructions]\nfiles = [\"prompts/ins.md\"]\n"
		}
		if on(0) || on(4) || on(5) {
			body += "[session]\n"
		}
		if on(0) {
			body += "append_system_prompt_file = \"prompts/sys.md\"\n"
		}
		if on(4) {
			body += "effort = \"high\"\n"
		}
		if on(5) {
			body += "inherit_user_settings = false\n"
		}
		name := fmt.Sprintf("prompt=%v mcp=%v strict=%v instructions=%v effort=%v dropuser=%v", on(0), on(1), on(2), on(3), on(4), on(5))
		h.writeProfile("mine", body)
		for _, pass := range [][]string{
			{prompt},
			{"--", prompt},
			{"-p", prompt},
			{"--resume", "id", prompt},
			{prompt, "--model", "m"},
			{"--add-dir", extra, "--verbose", prompt},
		} {
			h.mustRun(append([]string{"run", "mine"}, pass...)...)
			if (on(1) || on(2)) != hasArg(h.startArgs, "--mcp-config") || on(2) != hasArg(h.startArgs, "--strict-mcp-config") ||
				(on(3) || pass[0] == "--add-dir") != hasArg(h.startArgs, "--add-dir") || on(0) != hasArg(h.startArgs, "--append-system-prompt-file") {
				t.Fatalf("%s: the profile did not produce the expected flags: %v", name, h.startArgs)
			}
			want := pass
			if pass[0] == "--" {
				want = pass[1:]
			}
			if tail := h.startArgs[len(h.startArgs)-len(want):]; !slices.Equal(tail, want) {
				t.Errorf("%s: passthrough changed: %v", name, h.startArgs)
			}
			// Text and JSON of dry-run show the command that run starts.
			ran := h.startArgs
			if got := promptSeen(t, h.startBin, ran); !slices.Equal(got, []string{prompt}) {
				t.Errorf("%s: %v: prompt = %q\nargs %q", name, pass, got, ran)
			}
			h.mustRun(append([]string{"--json", "dry-run", "mine"}, pass...)...)
			var env struct {
				Data struct {
					Command []string `json:"command"`
				} `json:"data"`
			}
			if err := json.Unmarshal(h.out.Bytes(), &env); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(env.Data.Command[1:], ran) {
				t.Errorf("%s: dry-run --json %q\nrun %q", name, env.Data.Command[1:], ran)
			}
		}
		h.mustRun("dry-run", "mine", prompt)
		if out := h.out.String(); !strings.Contains(out, " --settings ") || strings.LastIndex(out, " --settings ") < strings.LastIndex(out, " --mcp-config ") || strings.LastIndex(out, " --settings ") < strings.LastIndex(out, " --add-dir ") {
			t.Errorf("%s: dry-run %s", name, out)
		}
	}
}

func TestRunPolicyBlockedPlugin(t *testing.T) {
	h := newHarness(t)
	h.writeManaged(`{"enabledPlugins":{"design-kit@acme":false,"ghost@acme":false}}`)
	body := "name = \"mine\"\n[plugins]\ninclude = [\"design-kit@acme\", \"ghost@acme\", \"sre-kit@acme\"]\n"
	h.writeProfile("mine", body)
	h.mustRun("run", "mine")
	if e := h.errb.String(); !strings.Contains(e, "managed policy blocks plugins of the profile, so they stay off: design-kit@acme, ghost@acme") || strings.Contains(e, "/plugin install") {
		t.Errorf("stderr: %s", e)
	}
	if h.pluginWritten("design-kit@acme") || !h.pluginWritten("sre-kit@acme") {
		t.Errorf("settings: %v", h.settingsOf(h.startArgs)["enabledPlugins"])
	}
	h.started = 0
	h.writeProfile("mine", body+"[policy]\non_blocked = \"fail\"\n")
	if code := h.run("run", "mine"); code != ui.ExitPolicy || h.started != 0 || !strings.Contains(h.errb.String(), "design-kit@acme") {
		t.Errorf("code %d started %d: %s", code, h.started, h.errb)
	}
}

func TestRunIgnoresMalformedPolicyPluginID(t *testing.T) {
	h := newHarness(t)
	h.writeManaged(`{"enabledPlugins":{"audit":true}}`)
	h.writeProfile("mine", personalMine)
	h.mustRun("run", "mine")
	if !strings.Contains(h.errb.String(), `names the plugin "audit", which is not a plugin id`) {
		t.Errorf("stderr: %s", h.errb)
	}
}

func TestOwnFlagsAreComplete(t *testing.T) {
	h := newHarness(t)
	root := h.build()
	for _, name := range []string{"run", "dry-run"} {
		c, _, err := root.Find([]string{name})
		if err != nil {
			t.Fatal(err)
		}
		check := func(f *pflag.Flag) {
			if f.Name != "help" && !ownFlags["--"+f.Name] {
				t.Errorf("ownFlags lacks --%s of %s", f.Name, name)
			}
		}
		c.LocalFlags().VisitAll(check)
		c.InheritedFlags().VisitAll(check)
	}
}

func TestOwnFlagHintNamesTheCommandAndTheValue(t *testing.T) {
	h := newHarness(t)
	h.writeProfile("mine", personalMine)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"run", "mine", "--refresh"}, "ccshelf run --refresh <profile> ..."},
		{[]string{"dry-run", "mine", "--refresh"}, "ccshelf dry-run --refresh <profile> ..."},
		{[]string{"dry-run", "mine", "--json"}, "ccshelf dry-run --json <profile> ..."},
		{[]string{"run", "mine", "--account", "work"}, "ccshelf run --account <name> <profile> ..."},
		{[]string{"run", "mine", "--claude=x"}, "ccshelf run --claude <path> <profile> ..."},
		{[]string{"run", "mine", "--install-missing"}, "ccshelf run --install-missing <profile> ..."},
		{[]string{"dry-run", "mine", "--yes"}, "ccshelf dry-run does not have the flag --yes"},
	} {
		if code := h.run(tc.args...); code != ui.ExitUsage || !strings.Contains(h.errb.String(), tc.want) {
			t.Errorf("%v: code %d, stderr %s", tc.args, code, h.errb)
		}
	}
}

func TestInstallMissingWithASpaceExplainsTheEqualsSign(t *testing.T) {
	h := newHarness(t)
	h.writeProfile("mine", personalMine)
	if code := h.run("run", "--install-missing", "nope@acme", "mine"); code != ui.ExitUsage || !strings.Contains(h.errb.String(), "ccshelf run --install-missing=nope@acme <profile>") {
		t.Errorf("code %d: %s", code, h.errb)
	}
}

func TestRunTrustMessagesDoNotRepeat(t *testing.T) {
	h := newHarness(t)
	h.useOrg(h.exampleOrg())
	if code := h.run("run", "frontend"); code != ui.ExitTrust || strings.Count(strings.ToLower(h.errb.String()), "review it with") != 1 {
		t.Errorf("code %d: %s", code, h.errb)
	}
	h.prompt = ui.NewScripted("y")
	if code := h.run("run", "frontend"); code != ui.ExitTrust || !strings.Contains(h.errb.String(), "you did not type yes") || strings.Contains(strings.ToLower(h.errb.String()), "review it") {
		t.Errorf("code %d: %s", code, h.errb)
	}
}

// A relative --claude also works for the calls that run in the cache directory.
func TestRelativeClaudePathIsMadeAbsolute(t *testing.T) {
	h := newHarness(t)
	h.writeProfile("mine", personalMine)
	t.Chdir(filepath.Dir(h.claude))
	h.g.ClaudePath = "." + string(filepath.Separator) + filepath.Base(h.claude)
	h.mustRun("run", "mine")
	if !filepath.IsAbs(h.startBin) {
		t.Errorf("claude = %q", h.startBin)
	}
}
