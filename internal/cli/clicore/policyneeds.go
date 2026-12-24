package clicore

import (
	"sort"

	"github.com/yorch/ccshelf/internal/policy"
	"github.com/yorch/ccshelf/internal/profile"
)

// PolicyNeeds says what a resolved profile asks of the launcher on goos. run
// and doctor --policy both start from it, so that they agree.
func PolicyNeeds(r *profile.Resolved, goos string) policy.Needs {
	m := r.Merged
	strict := m.MCP.Strict != nil && *m.MCP.Strict
	n := policy.Needs{
		ExtraMCPServers:        strict || len(r.MCP) > 0,
		StrictMCPConfig:        strict,
		DropUserSettingSources: !m.InheritsUserSettings(),
		AppendSystemPromptFile: len(r.Prompt) > 0,
		HideConnectors:         m.MCP.ClaudeAIConnectors == profile.ConnectorsNone,
		Plugins:                m.Plugins.Include,
	}
	for name, s := range r.MCP {
		s = s.ForOS(goos)
		ps := policy.MCPServer{Name: name, URL: s.URL}
		if s.Type == profile.MCPStdio {
			ps.Command = append([]string{s.Command}, s.Args...)
		}
		n.MCPServers = append(n.MCPServers, ps)
	}
	sort.Slice(n.MCPServers, func(i, j int) bool { return n.MCPServers[i].Name < n.MCPServers[j].Name })
	return n
}
