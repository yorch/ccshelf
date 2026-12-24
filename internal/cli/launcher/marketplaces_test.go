package launcher

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/testutil"
)

// One claude call answers every question about the marketplaces, also when it
// fails: a claude that hangs costs one timeout.
func TestMarketplacesAreListedOnce(t *testing.T) {
	for _, fail := range []string{"", "1"} {
		h := newHarness(t)
		h.writeProfile("mine", "name = \"mine\"\n[plugins]\ninclude = [\"sre-kit@acme\", \"not-there@acme\"]\n")
		h.writeManaged(`{"strictKnownMarketplaces":[{"source":"github","repo":"acme/plugins"}]}`)
		log := filepath.Join(t.TempDir(), "claude.log")
		t.Setenv("FAKE_CLAUDE_LOG", log)
		t.Setenv("FAKE_CLAUDE_MARKETPLACES_FAIL", fail)
		h.run("run", "mine")
		n := 0
		for _, inv := range testutil.ReadLog(t, log) {
			if len(inv.Argv) >= 3 && slices.Equal(inv.Argv[:3], []string{"plugin", "marketplace", "list"}) {
				n++
			}
		}
		if n != 1 {
			t.Errorf("fail %q: the marketplaces were listed %d times\n%s", fail, n, h.errb)
		}
	}
}

func TestProtectedPluginThatPolicyBlocks(t *testing.T) {
	const stays = "plugin audit-logger@acme is protected and stays enabled"
	const blocked = "managed policy blocks it, so it does not load (marketplace acme: "
	for _, tc := range []struct{ name, managed, want, bad, fail string }{
		{"no policy", `{}`, stays, "managed policy", ""},
		{"allowed", `{"strictKnownMarketplaces":[{"source":"github","repo":"acme/plugins"}]}`, stays, "Managed policy may block it", ""},
		{"blocked", `{"blockedMarketplaces":[{"source":"github","repo":"acme/plugins"}]}`, blocked, "stays enabled", ""},
		{"empty list", `{"strictKnownMarketplaces":[]}`, blocked, "stays enabled", ""},
		{"unknown", `{"blockedMarketplaces":[{"source":"github","repo":"acme/plugins"}]}`, "Managed policy may block it (marketplace acme: ", "stays enabled", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.useOrg(h.protectingOrg())
			// The profile names no plugin of the marketplace itself.
			h.writeProfile("mine", "name = \"mine\"\n[plugins]\nmode = \"allow-only\"\n")
			h.writeManaged(tc.managed)
			plugins := filepath.Join(t.TempDir(), "plugins.json")
			testutil.WriteFile(t, plugins, `[{"id":"audit-logger@acme","version":"1.0.0","scope":"user","enabled":true}]`)
			t.Setenv("FAKE_CLAUDE_PLUGINS", plugins)
			t.Setenv("FAKE_CLAUDE_MARKETPLACES_FAIL", tc.fail)
			h.mustRun("run", "mine")
			if got := h.errb.String(); !strings.Contains(got, tc.want) || strings.Contains(got, tc.bad) {
				t.Errorf("messages:\n%s", got)
			}
		})
	}
}
