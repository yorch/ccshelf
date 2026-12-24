package launcher

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/ui"
)

// useMarketplace makes the fake claude list the marketplace acme with a local
// copy that has these plugins.
func useMarketplace(t *testing.T, plugins ...string) {
	t.Helper()
	dir := t.TempDir()
	entries := []map[string]any{}
	for _, p := range plugins {
		entries = append(entries, map[string]any{"name": p, "source": "./plugins/" + p})
	}
	b, err := json.Marshal(map[string]any{"name": "acme", "owner": map[string]any{"name": "Acme"}, "plugins": entries})
	if err != nil {
		t.Fatal(err)
	}
	testutil.WriteFile(t, filepath.Join(dir, ".claude-plugin", "marketplace.json"), string(b))
	loc, err := json.Marshal(dir)
	if err != nil {
		t.Fatal(err)
	}
	marketplacesAre(t, `[{"name":"acme","source":"github","repo":"acme/plugins","installLocation":`+string(loc)+`}]`)
}

func TestPluginTypo(t *testing.T) {
	h := newHarness(t)
	useMarketplace(t, "sre-kit", "brand-new")
	for _, tc := range []struct {
		flag, id string
		want     string
	}{
		{"--plugin", "sre-kti@acme", "marketplace acme does not list it. Did you mean sre-kit@acme?"},
		{"--exclude-plugin", "sre-kti@acme", "marketplace acme does not list it. Did you mean sre-kit@acme?"},
		{"--plugin", "unrelated@acme", "marketplace acme does not list it."},
		{"--plugin", "sre-kit@amce", "marketplace amce is not added. Did you mean sre-kit@acme?"},
		{"--plugin", "brand-new@acme", ""}, // listed: the user can install it later
	} {
		name := "p" + strings.NewReplacer("@", "-", "--", "").Replace(tc.id+tc.flag)
		h.mustRun("new", name, tc.flag, tc.id)
		if msg := h.errb.String(); tc.want == "" && strings.Contains(msg, "warn") || !strings.Contains(msg, tc.want) {
			t.Errorf("%s %s: %s", tc.flag, tc.id, msg)
		}
	}
	// A failure of claude is no problem for new.
	t.Setenv("FAKE_CLAUDE_MARKETPLACES_FAIL", "1")
	h.mustRun("new", "quiet", "--plugin", "sre-kti@acme")
	wantErrText(t, h, nil, []string{"warn"})
}

func TestRunDoesNotAdviseToInstallATypo(t *testing.T) {
	h := newHarness(t)
	useMarketplace(t, "sre-kit", "brand-new")
	h.writeProfile("mine", "name = \"mine\"\n[plugins]\ninclude = [\"sre-kti@acme\", \"brand-new@acme\"]\n")
	h.mustRun("run", "--yes", "mine")
	wantErrText(t, h, []string{
		"plugin sre-kti@acme is in the profile but not installed, and your local copy of marketplace acme does not list it. Did you mean sre-kit@acme? Correct the name with: ccshelf edit mine.",
		"/plugin marketplace update acme",
		"/plugin install brand-new@acme",
	}, []string{"install sre-kti"})

	// The user cannot edit a shared profile.
	h = newHarness(t)
	useMarketplace(t, "sre-kit")
	org := t.TempDir()
	testutil.WriteFile(t, filepath.Join(org, "profiles", "team.toml"), "name = \"team\"\n[plugins]\ninclude = [\"sre-kti@acme\"]\n[skills]\noff = [\"only-some-have-it\"]\n")
	h.useOrg(org)
	h.writeProfile("mine", "name = \"mine\"\nextends = [\"team\"]\n")
	h.prompt = ui.NewScripted("yes", true)
	h.mustRun("run", "mine")
	wantErrText(t, h, []string{"Ask the owner of profile team to correct the name"}, []string{"ccshelf edit", "/plugin install", "only-some-have-it for this"})
}

func TestSkillTypo(t *testing.T) {
	h := newHarness(t)
	claudeDir := filepath.Join(h.dirs["HOME"], ".claude")
	testutil.WriteFile(t, filepath.Join(claudeDir, "skills", "legacy-helper", "SKILL.md"), "x")
	testutil.WriteFile(t, filepath.Join(claudeDir, "commands", "git", "tidy.md"), "x")
	testutil.WriteFile(t, filepath.Join(h.cwd, ".claude", "skills", "house-style", "SKILL.md"), "x")

	h.mustRun("new", "good", "--skill-off", "legacy-helper", "--skill-off", "tidy", "--skill-off", "house-style", "--skill-off", "kit:thing")
	wantErrText(t, h, nil, []string{"warn"})
	h.mustRun("run", "good")
	wantErrText(t, h, nil, []string{"standalone skill"})

	const typo = "ccshelf finds no standalone skill legacy-hepler for this account or project. Did you mean legacy-helper?"
	h.mustRun("new", "bad", "--skill-off", "legacy-hepler", "--skill-off", "zzz")
	wantErrText(t, h, []string{typo, "no standalone skill zzz for this account or project. It can be a skill that Claude Code includes. If the name is wrong, the setting has no effect"}, nil)
	// zzz can be a skill that Claude Code includes, so a run says nothing.
	h.mustRun("run", "bad")
	wantErrText(t, h, []string{typo + " To correct it, run: ccshelf edit bad"}, []string{"zzz"})

	// The check reads the directory of the account that the run uses.
	other := t.TempDir()
	testutil.WriteFile(t, filepath.Join(other, "skills", "zzy", "SKILL.md"), "x")
	t.Setenv("CLAUDE_CONFIG_DIR", other)
	h.mustRun("run", "bad")
	wantErrText(t, h, []string{"skill zzz for this account or project. Did you mean zzy?"}, []string{"legacy"})
}

func TestEditWarnsAboutTypos(t *testing.T) {
	h := newHarness(t)
	useMarketplace(t, "sre-kit")
	h.writeProfile("mine", "name = \"mine\"\n[plugins]\ninclude = [\"sre-kti@acme\"]\n[skills]\nname_only = [\"nope\"]\n")
	t.Setenv("VISUAL", "ed")
	h.prompt = ui.NewScripted()
	h.mustRun("edit", "mine")
	wantErrText(t, h, []string{"Did you mean sre-kit@acme?", "no standalone skill nope"}, nil)
}

// A similar name is no evidence against a plugin that ccshelf cannot look up.
func TestNoPluginSuggestionWithoutTheMarketplace(t *testing.T) {
	h := newHarness(t)
	// The fake claude lists sre-kit@acme, and acme has no local copy.
	h.mustRun("new", "a", "--plugin", "sre-kit2@acme", "--plugin", "own@builtin", "--plugin", "own@skills-dir")
	wantErrText(t, h, nil, []string{"warn"})
	h.mustRun("run", "a")
	wantErrText(t, h, []string{"plugin sre-kit2@acme is in the profile but not installed"}, []string{"Did you mean"})
}

func TestDoctorDoesNotAdviseToInstallATypo(t *testing.T) {
	h := newHarness(t)
	useMarketplace(t, "sre-kit", "brand-new")
	h.writeProfile("mine", "name = \"mine\"\n[plugins]\ninclude = [\"sre-kti@acme\"]\n")
	h.writeProfile("far", "name = \"far\"\n[plugins]\ninclude = [\"sre-kit@amce\"]\n")
	var typo, market string
	for _, f := range h.doctorJSON(0).Findings {
		switch f.Code {
		case "DOC118":
			typo += f.Message + " | " + f.Hint
		case "DOC119":
			market += f.Message
		}
	}
	for _, want := range []string{"marketplace acme does not list it. Did you mean sre-kit@acme?", "ccshelf edit mine"} {
		if !strings.Contains(typo, want) {
			t.Errorf("no %q in %s", want, typo)
		}
	}
	if strings.Contains(typo, "install-missing") {
		t.Errorf("doctor offers an install that cannot work: %s", typo)
	}
	if !strings.Contains(market, "Did you mean sre-kit@acme?") {
		t.Errorf("marketplace typo: %s", market)
	}
}
