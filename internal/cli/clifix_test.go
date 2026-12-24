package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/ui"
)

func execute(t *testing.T, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	code = Execute(context.Background(), testEnv(&o, &e), args)
	return code, o.String(), e.String()
}

func TestUnknownCommandSuggestion(t *testing.T) {
	isolated(t)
	code, _, errOut := execute(t, "rnu")
	want := "error: unknown command \"rnu\" for \"ccshelf\"\nhint: did you mean: run\n"
	if code != ui.ExitUsage || errOut != want {
		t.Errorf("exit %d, %q", code, errOut)
	}
	_, _, errOut = execute(t, "rnu", "--json")
	if strings.Contains(errOut, "\uFFFD") || !strings.Contains(errOut, "did you mean: run") {
		t.Errorf("json: %q", errOut)
	}
}

func TestEveryGroupRefusesUnknownSubcommand(t *testing.T) {
	isolated(t)
	var o, e bytes.Buffer
	var groups [][]string
	var walk func(c *cobra.Command, path []string)
	walk = func(c *cobra.Command, path []string) {
		for _, s := range c.Commands() {
			if s.Name() == "help" {
				continue
			}
			p := append(append([]string{}, path...), s.Name())
			if s.HasSubCommands() {
				groups = append(groups, p)
			}
			walk(s, p)
		}
	}
	walk(NewRoot(testEnv(&o, &e)), nil)
	if len(groups) < 4 {
		t.Fatalf("groups: %v", groups)
	}
	for _, g := range groups {
		code, out, errOut := execute(t, append(append([]string{}, g...), "bogus")...)
		if code != ui.ExitUsage || out != "" || !strings.Contains(errOut, `unknown command "bogus"`) {
			t.Errorf("%v bogus: exit %d, stdout %q, stderr %q", g, code, out, errOut)
		}
	}
	if code, _, errOut := execute(t, "account", "lst"); code != ui.ExitUsage || !strings.Contains(errOut, "did you mean: ls") {
		t.Errorf("suggestion: %d %q", code, errOut)
	}
	if code, out, _ := execute(t, "account"); code != ui.ExitOK || !strings.Contains(out, "Usage:") {
		t.Errorf("bare group: %d %q", code, out)
	}
	for _, args := range [][]string{{"account", "help"}, {"account", "help", "add"}, {"catalog", "help"}} {
		want := "ccshelf " + args[0]
		if len(args) == 3 {
			want += " " + args[2]
		}
		if code, out, errOut := execute(t, args...); code != ui.ExitOK || !strings.Contains(out, "Usage:\n  "+want) {
			t.Errorf("%v: %d %q %q", args, code, out, errOut)
		}
	}
	if code, _, errOut := execute(t, "account", "help", "bogus"); code != ui.ExitUsage || !strings.Contains(errOut, `unknown command "bogus"`) {
		t.Errorf("help of an unknown command: %d %q", code, errOut)
	}
}

func TestOnlyCobraErrorsAreUsageErrors(t *testing.T) {
	for _, msg := range []string{
		"reading x: invalid argument", "the source accepts only tags", "read y: unknown flag in file",
	} {
		if got := exitCodeOf(errors.New(msg)); got != ui.ExitFailure {
			t.Errorf("%q: exit %d", msg, got)
		}
	}
	for _, args := range [][]string{{"--config"}, {"ls", "-z"}, {"ls", "extra"}, {"diff", "a", "b", "c"}, {"ls", "--json=maybe"}} {
		if code, _, errOut := execute(t, args...); code != ui.ExitUsage {
			t.Errorf("%v: exit %d %q", args, code, errOut)
		}
	}
}

func TestInvalidConfigReport(t *testing.T) {
	cfg := isolated(t)
	testutil.WriteFile(t, cfg, "[ui]\ncolor = \"blue\"\ninteractive = \"yes\"\n")
	code, _, errOut := execute(t, "ls")
	if code != ui.ExitFailure || strings.Contains(errOut, "\uFFFD") || strings.Count(errOut, cfg) != 1 ||
		!strings.Contains(errOut, "; ui.interactive") || !strings.Contains(errOut, "hint: fix it with: ccshelf config edit") {
		t.Errorf("exit %d %q", code, errOut)
	}
}

func complete(t *testing.T, args ...string) []string {
	t.Helper()
	code, out, errOut := execute(t, append([]string{"__complete"}, args...)...)
	if code != ui.ExitOK {
		t.Fatalf("%v: exit %d %q", args, code, errOut)
	}
	var names []string
	for _, l := range strings.Split(out, "\n") {
		if l != "" && !strings.HasPrefix(l, ":") {
			names = append(names, l)
		}
	}
	return names
}

func TestCompleteNames(t *testing.T) {
	cfg := isolated(t)
	dir := filepath.Dir(cfg)
	shared := filepath.Join(t.TempDir(), "profiles")
	testutil.WriteFile(t, filepath.Join(dir, "profiles", "mine.toml"), "x")
	testutil.WriteFile(t, filepath.Join(shared, "team.toml"), "x")
	testutil.WriteFile(t, filepath.Join(shared, "Not A Name.toml"), "x")
	testutil.WriteFile(t, cfg, "[[sources]]\ntype = \"dir\"\npath = '"+shared+"'\n"+
		"[[sources]]\ntype = \"git\"\nurl = \"https://example.invalid/acme/data.git\"\nref = \"v1\"\n"+
		"[accounts.work]\nconfig_dir = \"~/.claude-work\"\n")

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"run", ""}, "mine team"},
		{[]string{"dry-run", ""}, "mine team"},
		{[]string{"show", ""}, "mine team"},
		{[]string{"trust", ""}, "mine team"},
		{[]string{"diff", "mine", ""}, "mine team"},
		{[]string{"edit", ""}, "mine"},
		{[]string{"new", "--from", ""}, "mine team"},
		{[]string{"shell-init", "--profile", ""}, "mine team"},
		{[]string{"run", "--account", ""}, "claude-default work"},
		{[]string{"account", "rm", ""}, "work"},
		{[]string{"show", "mine", ""}, ""},
	} {
		if got := strings.Join(complete(t, tc.args...), " "); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.args, got, tc.want)
		}
	}
	// No writes: nothing appears next to the configuration or in the cache.
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Errorf("config directory changed: %v %v", entries, err)
	}
	if e, _ := os.ReadDir(os.Getenv("XDG_CACHE_HOME")); len(e) != 0 {
		t.Errorf("cache written: %v", e)
	}

	// An invalid configuration gives no candidates and no error.
	testutil.WriteFile(t, cfg, "nonsense")
	if got := complete(t, "run", ""); len(got) != 0 {
		t.Errorf("invalid config: %v", got)
	}
	if got := complete(t, "account", "rm", ""); len(got) != 0 {
		t.Errorf("invalid config: %v", got)
	}
}
