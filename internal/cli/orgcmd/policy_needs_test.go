package orgcmd

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/policy"
	"github.com/yorch/ccshelf/internal/testutil"
	"github.com/yorch/ccshelf/internal/ui"
)

// managedPolicy makes doctor read managed settings from a scratch directory.
func managedPolicy(t *testing.T, content string) {
	t.Helper()
	dir, wsl := t.TempDir(), false
	write(t, dir, "managed-settings.json", content)
	p, err := policy.Detect(context.Background(), policy.Options{GOOS: "linux", ManagedDir: dir, WSL: &wsl})
	fakePolicy(t, p, err)
}

// doctor --policy reports the same blocked servers and marketplaces that stop
// or limit run (internal/cli/launcher, TestRunPolicyBlocksServersAndMarketplaces).
func TestDoctorPolicyServersAndMarketplaces(t *testing.T) {
	const other = `{"strictKnownMarketplaces":[{"source":"github","repo":"other/repo"}]}`
	for _, tc := range []struct {
		name, managed string
		installed     bool
		code          int
		want          []string
	}{
		{
			"denied server", `{"deniedMcpServers":[{"serverName":"pagerduty-ro"}]}`, false, ui.ExitPolicy,
			[]string{"POL005 error", "profile sre adds MCP server pagerduty-ro", "deniedMcpServers", "refuses to start"},
		},
		{
			"open allowlist", `{"allowedMcpServers":[{"serverName":"figma"}]}`, false, 0,
			[]string{"POL007 warning", "pagerduty-ro", "state unknown"},
		},
		{
			"marketplace source not asked for", other, false, 0,
			[]string{"POL007 warning", "from marketplace acme", "add --installed"},
		},
		{
			"marketplace not allowed", other, true, ui.ExitPolicy,
			[]string{"POL006 error", "from marketplace acme", "not among strictKnownMarketplaces"},
		},
		{
			"marketplace blocked", `{"blockedMarketplaces":[{"source":"git","url":"https://github.com/acme/plugins.git"}]}`, true, ui.ExitPolicy,
			[]string{"POL006 error", "listed in blockedMarketplaces"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			managedPolicy(t, tc.managed)
			h := newHarness(t, copyExample(t))
			args := []string{"doctor", "--policy"}
			if tc.installed {
				h.g.ClaudePath = testutil.BuildFakeClaude(t)
				h.env.Environ = func() []string { return []string{"PATH=" + os.Getenv("PATH")} }
				args = append(args, "--installed")
			}
			r := h.run(args...)
			if r.code != tc.code {
				t.Errorf("code %d, want %d\n%s\n%s", r.code, tc.code, r.out, r.err)
			}
			for _, w := range tc.want {
				if !strings.Contains(r.out, w) {
					t.Errorf("missing %q:\n%s", w, r.out)
				}
			}
		})
	}
}
