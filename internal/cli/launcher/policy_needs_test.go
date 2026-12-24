package launcher

import (
	"os"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/ui"
)

// Managed policy that blocks an MCP server or a marketplace of the profile is
// named, and stops the launch with on_blocked = "fail". What ccshelf cannot
// decide is a warning only.
func TestRunPolicyBlocksServersAndMarketplaces(t *testing.T) {
	const deny = "managed policy blocks MCP servers of the profile, so they do not load: pagerduty-ro ("
	const market = "managed policy blocks marketplaces of the profile, so their plugins do not load: acme for "
	for _, tc := range []struct {
		name, managed, want string
		blocks              bool
	}{
		{"denied name", `{"deniedMcpServers":[{"serverName":"pagerduty-ro"}]}`, deny, true},
		{"denied url", `{"deniedMcpServers":[{"serverUrl":"https://*.acme.example/*"}]}`, deny, true},
		{"locked allowlist", `{"allowManagedMcpServersOnly":true,"allowedMcpServers":[{"serverName":"other"}]}`, deny, true},
		{"open allowlist", `{"allowedMcpServers":[{"serverName":"other"}]}`, "may block MCP servers of the profile (state unknown): pagerduty-ro", false},
		{"empty marketplace allowlist", `{"strictKnownMarketplaces":[]}`, market, true},
		{"allowlist omits the marketplace", `{"strictKnownMarketplaces":[{"source":"github","repo":"other/repo"}]}`, market, true},
		{"blocklist", `{"blockedMarketplaces":[{"source":"github","repo":"acme/*"}]}`, market, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			org := h.exampleOrg()
			h.useOrg(org)
			h.mustRun("trust", "sre", "--accept", orgHash(t, h, "sre"))
			h.writeManaged(tc.managed)

			code := h.run("run", "sre") // sre has on_blocked = "fail"
			if tc.blocks {
				if code != ui.ExitPolicy || h.started != 0 {
					t.Errorf("fail: code %d started %d\n%s", code, h.started, h.errb)
				}
			} else if code != 0 || h.started != 1 || !strings.Contains(h.errb.String(), tc.want) {
				t.Errorf("unknown must not stop the launch: code %d started %d\n%s", code, h.started, h.errb)
			}

			h.started = 0
			p := org + "/profiles/sre.toml"
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			testutil.WriteFile(t, p, strings.Replace(string(b), `on_blocked = "fail"`, `on_blocked = "warn"`, 1))
			h.mustRun("trust", "sre", "--accept", orgHash(t, h, "sre"))
			h.mustRun("run", "sre")
			if h.started != 1 || !strings.Contains(h.errb.String(), tc.want) || strings.Contains(h.errb.String(), "will filter") {
				t.Errorf("warn: started %d\n%s", h.started, h.errb)
			}
		})
	}
}

func TestRunMarketplaceSourceUnknownOnlyWarns(t *testing.T) {
	body := "name = \"mine\"\n[plugins]\ninclude = [\"sre-kit@acme\"]\n[policy]\non_blocked = \"fail\"\n"
	for name, env := range map[string]string{"listing fails": "FAKE_CLAUDE_MARKETPLACES_FAIL", "allowed": ""} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.writeProfile("mine", body)
			h.writeManaged(`{"strictKnownMarketplaces":[{"source":"github","repo":"acme/plugins"}]}`)
			if env != "" {
				t.Setenv(env, "1")
			}
			h.mustRun("run", "mine")
			if got := strings.Contains(h.errb.String(), "may block marketplaces of the profile (state unknown): acme for sre-kit@acme"); got != (env != "") || h.started != 1 {
				t.Errorf("warned %v started %d\n%s", got, h.started, h.errb)
			}
		})
	}
}
