package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/ui"
)

type jsonDoc struct {
	Version int            `json:"version"`
	Kind    string         `json:"kind"`
	Data    map[string]any `json:"data"`
}

// oneDoc fails unless text is exactly one JSON envelope of the given kind.
func oneDoc(t *testing.T, kind, text string) map[string]any {
	t.Helper()
	var d jsonDoc
	if err := json.Unmarshal([]byte(text), &d); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, text)
	}
	if d.Version != 1 || d.Kind != kind {
		t.Fatalf("version %d kind %q, want kind %q", d.Version, d.Kind, kind)
	}
	return d.Data
}

// inDir is execute with a working directory and the test environment.
func inDir(t *testing.T, dir string, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	env := testEnv(&o, &e)
	env.Getwd = func() (string, error) { return dir, nil }
	env.Getenv, env.Environ = os.Getenv, os.Environ
	code = Execute(context.Background(), env, args)
	return code, o.String(), e.String()
}

// TestWritesGiveJSON: with --json, each command that writes gives one result
// document on stdout, and a refusal gives one error document on stderr.
func TestWritesGiveJSON(t *testing.T) {
	cfg := isolated(t)
	t.Setenv("CCSHELF_CLAUDE", testutil.BuildFakeClaude(t))
	work := t.TempDir()
	ok := func(kind string, args ...string) map[string]any {
		t.Helper()
		code, out, errOut := inDir(t, work, append([]string{"--json"}, args...)...)
		if code != ui.ExitOK {
			t.Fatalf("%v: exit %d %q", args, code, errOut)
		}
		return oneDoc(t, kind, out)
	}
	fails := func(want int, args ...string) map[string]any {
		t.Helper()
		code, out, errOut := inDir(t, work, append([]string{"--json"}, args...)...)
		if code != want || out != "" {
			t.Fatalf("%v: exit %d, stdout %q, stderr %q", args, code, out, errOut)
		}
		return oneDoc(t, "error", errOut)
	}

	shared := filepath.Join(t.TempDir(), "profiles")
	testutil.WriteFile(t, filepath.Join(shared, "team.toml"), "name = \"team\"\n")
	d := ok("init", "init", "--dir", shared, "--account-name", "work")
	if d["path"] != cfg || d["created"] != true || d["changed"] != true || d["update_mode"] != "off" || len(d["sources"].([]any)) != 1 {
		t.Errorf("init: %v", d)
	}
	if a := d["account"].(map[string]any); a["name"] != "work" || a["created"] != true || len(a["steps"].([]any)) == 0 {
		t.Errorf("init account: %v", a)
	}

	d = ok("new", "new", "mine", "--description", "x")
	path := filepath.Join(filepath.Dir(cfg), "profiles", "mine.toml")
	if d["name"] != "mine" || d["scope"] != "user" || d["path"] != path || d["created"] != true {
		t.Errorf("new: %v", d)
	}
	if d = ok("edit-path", "edit", "--path", "mine"); d["profile"] != "mine" || d["path"] != path {
		t.Errorf("edit --path: %v", d)
	}
	if d = ok("config-path", "config", "edit", "--path"); d["path"] != cfg || d["exists"] != true {
		t.Errorf("config edit --path: %v", d)
	}
	if d = fails(ui.ExitUsage, "config"); !strings.Contains(d["message"].(string), "needs a subcommand") {
		t.Errorf("config: %v", d)
	}

	// The review does not go to stdout: it is in the error, with the hash.
	d = fails(ui.ExitUsage, "trust", "team")["data"].(map[string]any)
	hash, _ := d["closure_hash"].(string)
	if len(hash) != 64 || d["profile"] != "team" || !strings.Contains(d["review"].(string), "Profile team needs trust") {
		t.Fatalf("trust without --accept: %v", d)
	}
	d = fails(ui.ExitTrust, "trust", "team", "--accept", strings.Repeat("0", 64))["data"].(map[string]any)
	if d["closure_hash"] != hash {
		t.Errorf("trust with another hash: %v", d)
	}
	d = ok("trust", "trust", "team", "--accept", hash)
	if d["profile"] != "team" || d["closure_hash"] != hash || d["already_trusted"] != false || d["review"] == nil {
		t.Errorf("trust --accept: %v", d)
	}
	if d = ok("trust", "trust", "team", "--accept", hash); d["already_trusted"] != true {
		t.Errorf("trust again: %v", d)
	}
	if d = ok("trust-revoke", "trust", "team", "--revoke"); d["profile"] != "team" {
		t.Errorf("revoke: %v", d)
	}

	testutil.WriteFile(t, filepath.Join(work, ".ccshelf", "profiles", "p.toml"), "name = \"p\"\n")
	e := fails(ui.ExitUsage, "trust", "--project")
	d = e["data"].(map[string]any)
	folder, _ := d["folder_hash"].(string)
	if folder == "" || !strings.Contains(d["review"].(string), "Profiles: p") {
		t.Fatalf("trust --project: %v", d)
	}
	// A warning before the error is part of the error document.
	if w, _ := e["warnings"].([]any); len(w) != 1 || !strings.HasPrefix(w[0].(string), "trust.trust_project_profiles is false") {
		t.Errorf("warnings: %v", e)
	}
	d = ok("trust-project", "trust", "--project", "--accept", folder)
	if d["folder_hash"] != folder || d["already_trusted"] != false || d["enabled"] != false {
		t.Errorf("trust --project --accept: %v", d)
	}
	if d = ok("trust-revoke", "trust", "--project", "--revoke"); d["project_path"] == nil || d["profile"] != nil {
		t.Errorf("revoke project: %v", d)
	}
}

// TestJSONErrorHoldsWarnings: a warning goes into the JSON error after a
// failure, and to stderr as text after a success.
func TestJSONErrorHoldsWarnings(t *testing.T) {
	cfg := isolated(t)
	missing := filepath.Join(t.TempDir(), "gone")
	testutil.WriteFile(t, cfg, "[[sources]]\ntype = \"dir\"\npath = '"+missing+"'\n")
	code, _, errOut := execute(t, "--json", "show", "ghost")
	if code == ui.ExitOK {
		t.Fatal("the profile does not exist")
	}
	w, _ := oneDoc(t, "error", errOut)["warnings"].([]any)
	if len(w) != 1 || !strings.Contains(w[0].(string), "is unavailable") {
		t.Errorf("warnings %v", w)
	}
	code, out, errOut := execute(t, "--json", "ls")
	if code != ui.ExitOK || !json.Valid([]byte(out)) || !strings.HasPrefix(errOut, "warn: source 1") {
		t.Errorf("ls: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// TestEmptyAccountIsAnError: an empty --account selected default_account
// without a word.
func TestEmptyAccountIsAnError(t *testing.T) {
	isolated(t)
	code, _, stderr := execute(t, "--account", "", "ls")
	if code != ui.ExitUsage || !strings.Contains(stderr, "--account has an empty value") || !strings.Contains(stderr, "--account claude-default") {
		t.Errorf("exit %d %s", code, stderr)
	}
}
