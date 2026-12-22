package clicore

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/yorch/ccshelf/internal/ui"
)

func runGroup(args ...string) (string, error) {
	root := &cobra.Command{Use: "ccshelf", SilenceErrors: true, SilenceUsage: true}
	g := Group(&cobra.Command{Use: "account", Short: "Manage accounts"})
	g.AddCommand(&cobra.Command{Use: "list", RunE: func(*cobra.Command, []string) error { return nil }})
	root.AddCommand(g)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append([]string{"account"}, args...))
	err := root.Execute()
	return out.String(), err
}

func hintOf(err error) string {
	var h interface{ Hint() string }
	if errors.As(err, &h) {
		return h.Hint()
	}
	return ""
}

func TestGroup(t *testing.T) {
	if out, err := runGroup(); err != nil || !strings.Contains(out, "list") {
		t.Errorf("a group alone prints its help: %q, %v", out, err)
	}
	if _, err := runGroup("list"); err != nil {
		t.Errorf("subcommand: %v", err)
	}
	_, err := runGroup("lst")
	if err == nil || ui.CodeOf(err) != 2 || !strings.Contains(err.Error(), `unknown command "lst"`) {
		t.Errorf("typo: %v (exit %d)", err, ui.CodeOf(err))
	}
	if h := hintOf(err); h != "did you mean: list" {
		t.Errorf("typo hint = %q", h)
	}
	_, err = runGroup("zzzzzz")
	if err == nil || ui.CodeOf(err) != 2 || strings.Contains(hintOf(err), "did you mean") {
		t.Errorf("no near command: %v, hint %q", err, hintOf(err))
	}
}

func TestLoadConfigWarnsOnceForMissingFlagFile(t *testing.T) {
	e := testEnv()
	c := e.Context(&Globals{ConfigPath: filepath.Join(t.TempDir(), "typo.toml")}, "", "")
	for range 2 {
		if _, _, err := c.LoadConfig(); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Count(e.Streams.Err.(*bytes.Buffer).String(), "does not exist"); got != 1 {
		t.Errorf("%d warnings, want 1", got)
	}
}

func TestInvalidConfigHintAndPrefs(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.toml")
	write := func(s string) {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	g := &Globals{ConfigPath: p}
	write("[ui]\ncolor = \"never\"\ninteractive = \"never\"\n")
	if color, inter := UIPrefs(g); color != "never" || inter != "never" {
		t.Errorf("prefs = %q %q", color, inter)
	}
	write("[ui]\ncolor = \"blue\"\n")
	if color, inter := UIPrefs(g); color != "" || inter != "" {
		t.Errorf("prefs of an invalid file = %q %q", color, inter)
	}
	_, _, err := testEnv().Context(g, "", "").LoadConfig()
	if !strings.Contains(hintOf(err), "ccshelf config edit") || errors.Unwrap(err) == nil {
		t.Errorf("err %v, hint %q", err, hintOf(err))
	}
}
