package policy

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/claude"
)

// managedOpt writes managed settings to a scratch directory.
func managedOpt(t *testing.T, content string) Options {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "managed-settings.json"), content)
	return linuxOpt(dir)
}

func TestMatchURL(t *testing.T) {
	for _, tc := range []struct {
		pattern, url string
		want         tri
	}{
		// The rows of the documentation.
		{"https://mcp.example.com/*", "https://mcp.example.com/a/b", yes},
		{"https://mcp.example.com/*", "https://mcp.example.com:8443/a", no},
		{"https://Mcp.Example.com./*", "https://mcp.example.com/api", yes},
		{"https://mcp.example.com", "https://mcp.example.com/api", yes},
		{"https://mcp.example.com", "https://mcp.example.com:443/api", yes},
		{"https://mcp.example.com:8443/*", "https://mcp.example.com:8443/api", yes},
		{"https://mcp.example.com:8443/*", "https://mcp.example.com/api", no},
		{"https://mcp.example.com:*/*", "https://mcp.example.com/api", yes},
		{"https://*.example.com/*", "https://a.example.com:8443/api", yes},
		{"https://*.example.com/*", "https://example.com/api", no},
		{"*://mcp.example.com/*", "https://mcp.example.com/api", yes},
		{"*://mcp.example.com/*", "https://mcp.example.com:8443/api", no},
		{"http://mcp.example.com/*", "https://mcp.example.com/api", no},
		// Paths are case-sensitive, and a dot is not a wildcard.
		{"https://mcp.example.com/API", "https://mcp.example.com/api", no},
		{"https://mcp.example.com/api", "https://mcp.example.com/api/v2", no},
		{"https://mcp.example.com/api", "https://mcpxexample.com/api", no},
		{"https://[::1]:8443/*", "https://[::1]:8443/api", yes},
		// The host of a pattern does not reach into the path.
		{"https://*.example.com/*", "https://evil.test/x.example.com/", no},
		// Undocumented forms and variables stay undecided.
		{"mcp.example.com/*", "https://mcp.example.com/api", maybe},
		{"*", "https://mcp.example.com/api", maybe},
		{"https://${HOST}/*", "https://mcp.example.com/api", maybe},
		{"https://mcp.example.com/a*", "https://mcp.example.com/%61pi", maybe},
	} {
		if got := matchURL(tc.pattern, tc.url); got != tc.want {
			t.Errorf("matchURL(%q, %q) = %v, want %v", tc.pattern, tc.url, got, tc.want)
		}
	}
}

func TestJudgeServer(t *testing.T) {
	remote := MCPServer{Name: "pager", URL: "https://pager.example.com/v1"}
	stdio := MCPServer{Name: "files", Command: []string{"npx", "-y", "files", "."}}
	const lock = `"allowManagedMcpServersOnly":true,`
	for _, tc := range []struct {
		name, managed string
		server        MCPServer
		want          State
	}{
		{"deny name", `{"deniedMcpServers":[{"serverName":"pager"}]}`, remote, Blocked},
		{"deny name is exact", `{"deniedMcpServers":[{"serverName":"pag*"},{"serverName":"Pager"}]}`, remote, Available},
		{"deny url", `{"deniedMcpServers":[{"serverUrl":"https://*.example.com/*"}]}`, remote, Blocked},
		{"deny url does not match stdio", `{"deniedMcpServers":[{"serverUrl":"*://*"}]}`, stdio, Available},
		{"deny command", `{"deniedMcpServers":[{"serverCommand":["npx","-y","files","."]}]}`, stdio, Blocked},
		{"deny command with other arguments", `{"deniedMcpServers":[{"serverCommand":["npx","files","."]},{"serverCommand":["npx","-y","files",".","-v"]},{"serverCommand":["npx","-y","other","."]}]}`, stdio, Available},
		{"deny command with a variable", `{"deniedMcpServers":[{"serverCommand":["npx","-y","files","${DIR}"]}]}`, stdio, Unknown},
		{"deny entry with two keys", `{"deniedMcpServers":[{"serverName":"pager","serverUrl":"https://x.test/*"}]}`, remote, Unknown},
		{"deny wins over allow", `{` + lock + `"allowedMcpServers":[{"serverName":"pager"}],"deniedMcpServers":[{"serverName":"pager"}]}`, remote, Blocked},
		{"empty deny list", `{"deniedMcpServers":[]}`, remote, Available},
		{"allow name", `{` + lock + `"allowedMcpServers":[{"serverName":"pager"}]}`, remote, Available},
		{"allow name with a dot", `{` + lock + `"allowedMcpServers":[{"serverName":"pager.v2"}]}`, MCPServer{Name: "pager.v2", URL: remote.URL}, Unknown},
		{"locked allow list without it", `{` + lock + `"allowedMcpServers":[{"serverName":"other"}]}`, remote, Blocked},
		{"locked empty allow list", `{` + lock + `"allowedMcpServers":[]}`, remote, Blocked},
		{"lock without a list blocks nothing", `{"allowManagedMcpServersOnly":true}`, remote, Available},
		{"a name does not count beside a url entry", `{` + lock + `"allowedMcpServers":[{"serverName":"pager"},{"serverUrl":"https://other.test/*"}]}`, remote, Blocked},
		{"a name counts beside a command entry", `{` + lock + `"allowedMcpServers":[{"serverName":"pager"},{"serverCommand":["x"]}]}`, remote, Available},
		{"a name does not count beside a command entry for stdio", `{` + lock + `"allowedMcpServers":[{"serverName":"files"},{"serverCommand":["x"]}]}`, stdio, Blocked},
		{"other settings can widen an unlocked list", `{"allowedMcpServers":[{"serverName":"other"}]}`, remote, Unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, why := detect(t, managedOpt(t, tc.managed)).judgeServer(tc.server)
			if got != tc.want || (got == Available) != (why == "") {
				t.Errorf("got %s (%s), want %s", got, why, tc.want)
			}
		})
	}
}

func TestJudgeMarketplace(t *testing.T) {
	src := func(s string) map[string]any { return mustDoc(t, s) }
	const gh = `{"source":"github","repo":"acme/plugins"}`
	const ghRef = `{"source":"github","repo":"acme/plugins","ref":"v2"}`
	const ghGit = `{"source":"git","url":"git@github.com:acme/plugins.git"}`
	const ghe = `{"source":"git","url":"https://git.example.com/acme/plugins.git"}`
	const scp = `{"source":"git","url":"git@git.example.com:acme/plugins.git"}`
	const dir = `{"source":"directory","path":"/opt/approved/m"}`
	const hosted = `{"source":"claudeai"}`
	for _, tc := range []struct {
		list, entry, src string
		want             State
	}{
		{"strict", gh, gh, Available},
		{"strict", `{"source":"github","repo":"other/plugins"}`, gh, Blocked},
		{"strict", gh, ghRef, Blocked},
		{"strict", ghRef, gh, Blocked},
		{"strict", ghRef, ghRef, Available},
		{"strict", gh, ghGit, Blocked}, // another spelling does not match
		{"strict", `{"source":"github","repo":"acme/*"}`, gh, Available},
		{"strict", `{"source":"github","repo":"Acme/*"}`, gh, Blocked},
		{"strict", `{"source":"github","repo":"acme/plug*"}`, gh, Blocked},
		{"strict", `{"source":"github","repo":"acme/plugins","path":"sub/m.json"}`, gh, Unknown},
		{"strict", `{"source":"git","url":"https://git.example.com/acme/plugins"}`, ghe, Blocked},
		{"strict", ghe, ghe, Available},
		{"strict", `{"source":"hostPattern","hostPattern":"^git\\.example\\.com$"}`, ghe, Available},
		{"strict", `{"source":"hostPattern","hostPattern":"^git\\.example\\.com$"}`, scp, Available},
		{"strict", `{"source":"hostPattern","hostPattern":"^git\\.example\\.com$"}`, gh, Blocked},
		{"strict", `{"source":"hostPattern","hostPattern":"^(?=git)"}`, gh, Unknown},
		{"strict", `{"source":"hostPattern","hostPattern":"."}`, dir, Blocked},
		{"strict", `{"source":"pathPattern","pathPattern":"^/opt/approved/"}`, dir, Available},
		{"strict", `{"source":"pathPattern","pathPattern":"^/srv/"}`, dir, Blocked},
		{"strict", `{"source":"directory","path":"/opt/approved/m/"}`, dir, Unknown},
		{"strict", `{"source":"hostPattern","hostPattern":"^claude\\.ai$"}`, hosted, Unknown},
		{"strict", gh, hosted, Blocked},
		{"strict", gh, `{"source":"future","url":"x"}`, Unknown},
		{"strict", `{"source":"future","url":"x"}`, gh, Unknown},

		{"blocked", gh, gh, Blocked},
		{"blocked", gh, ghRef, Blocked}, // no ref blocks every ref
		{"blocked", ghRef, gh, Available},
		{"blocked", gh, ghGit, Blocked}, // every spelling matches
		{"blocked", ghGit, gh, Blocked},
		{"blocked", `{"source":"github","repo":"ACME/*"}`, ghGit, Blocked},
		{"blocked", `{"source":"github","repo":"acme/plug*"}`, gh, Available},
		{"blocked", `{"source":"github","repo":"bad/repo"}`, gh, Available},
		{"blocked", `{"source":"git","url":"https://git.example.com/acme/plugins"}`, scp, Unknown},
		{"blocked", `{"source":"hostPattern","hostPattern":"example"}`, scp, Blocked},
		{"blocked", `{"source":"hostPattern","hostPattern":"^claude\\.ai$"}`, hosted, Blocked},
		{"blocked", `{"source":"skills-dir"}`, gh, Available},
	} {
		key := map[string]string{"strict": "strictKnownMarketplaces", "blocked": "blockedMarketplaces"}[tc.list]
		p := detect(t, managedOpt(t, `{"`+key+`":[`+tc.entry+`]}`))
		s := redactMarketplace(src(tc.src))
		if got, why := p.judgeMarketplace("acme", &s, ""); got != tc.want {
			t.Errorf("%s %s\n against %s: got %s (%s), want %s", key, tc.entry, tc.src, got, why, tc.want)
		}
	}

	// Names that are not marketplaces, and sources that nothing describes.
	for _, tc := range []struct {
		managed, name string
		want          State
	}{
		{`{"strictKnownMarketplaces":[]}`, "acme", Blocked},
		{`{"strictKnownMarketplaces":[]}`, "synced", Available},
		{`{"strictKnownMarketplaces":[` + gh + `]}`, "skills-dir", Blocked},
		{`{"strictKnownMarketplaces":[{"source":"skills-dir"}]}`, "skills-dir", Available},
		{`{"blockedMarketplaces":[{"source":"skills-dir"}]}`, "skills-dir", Blocked},
		{`{"blockedMarketplaces":[{"source":"skills-dir"}]}`, "acme", Available},
		{`{"strictKnownMarketplaces":[` + gh + `]}`, "acme", Unknown},
		{`{"blockedMarketplaces":[` + gh + `]}`, "acme", Unknown},
		{`{}`, "acme", Available},
	} {
		if got, _ := detect(t, managedOpt(t, tc.managed)).judgeMarketplace(tc.name, nil, "not known"); got != tc.want {
			t.Errorf("%s, %s: got %s, want %s", tc.managed, tc.name, got, tc.want)
		}
	}
}

func mustDoc(t *testing.T, s string) map[string]any {
	t.Helper()
	m, err := parseDoc([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestPlanMarketplacesAndServers(t *testing.T) {
	p := detect(t, managedOpt(t, `{"strictKnownMarketplaces":[{"source":"github","repo":"good/one"}],"deniedMcpServers":[{"serverName":"pager"}]}`))
	need := Needs{
		Plugins:         []string{"a@acme", "b@good", "c@ghost", "d@acme"},
		ExtraMCPServers: true, MCPServers: []MCPServer{{Name: "pager", URL: "https://p.example.com"}},
	}
	list := []claude.Marketplace{
		{Name: "acme", Kind: "github", Repo: "acme/plugins"},
		{Name: "good", Kind: "github", Repo: "good/one"},
	}
	m := Evaluate(p, nil)
	if !m.NeedsMarketplaces(need.Plugins) || m.NeedsMarketplaces([]string{"x@synced"}) || Evaluate(nil, nil).NeedsMarketplaces(need.Plugins) {
		t.Error("NeedsMarketplaces")
	}
	m.SetMarketplaces(list, nil)
	a, err := m.Plan(need, "warn")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(a.PluginsOff()); got != "[a@acme d@acme]" {
		t.Errorf("PluginsOff = %s", got)
	}
	if len(a.UnknownMarketplaces) != 1 || a.UnknownMarketplaces[0].Name != "ghost" || len(a.BlockedServers) != 1 || len(a.Warnings) != 3 {
		t.Errorf("%+v", a)
	}
	// One error names everything that policy blocks.
	var be *BlockedError
	if _, err = m.Plan(need, "fail"); !errors.As(err, &be) || !strings.Contains(err.Error(), "a@acme, d@acme") || !strings.Contains(err.Error(), "pager") || strings.Contains(err.Error(), "ghost") {
		t.Errorf("fail: %v", err)
	}
	// A failed or ambiguous listing decides nothing.
	need.MCPServers = nil
	m.SetMarketplaces(nil, errors.New("boom"))
	if _, err = m.Plan(need, "fail"); err != nil {
		t.Errorf("a failed listing must not stop the launch: %v", err)
	}
	fresh := Evaluate(p, nil)
	fresh.SetMarketplaces(append(list, list[0]), nil)
	if a, err = fresh.Plan(Needs{Plugins: []string{"a@acme"}}, "fail"); err != nil || len(a.UnknownMarketplaces) != 1 {
		t.Errorf("a name listed twice: %+v %v", a, err)
	}
}

// The full values are for matching only.
func TestPolicyDoesNotPrintRuleSecrets(t *testing.T) {
	p := detect(t, managedOpt(t, `{"deniedMcpServers":[{"serverCommand":["npx","--token=hunter2"]}],"blockedMarketplaces":[{"source":"git","url":"https://u:hunter2@git.example.com/a/b"}]}`))
	m := Evaluate(p, nil)
	m.SetMarketplaces([]claude.Marketplace{{Name: "acme", Kind: "git", URL: "https://u:hunter2@git.example.com/a/b"}}, nil)
	_, err := m.Plan(Needs{Plugins: []string{"x@acme"}, ExtraMCPServers: true, MCPServers: []MCPServer{{Name: "s", Command: []string{"npx", "--token=hunter2"}}}}, "fail")
	b, jerr := m.JSON()
	if err == nil || jerr != nil || strings.Contains(err.Error()+string(b)+m.Text(), "hunter2") {
		t.Errorf("%v %v", err, jerr)
	}
}
