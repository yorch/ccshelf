package clicore

import (
	"reflect"
	"testing"

	"github.com/yorch/ccshelf/internal/policy"
	"github.com/yorch/ccshelf/internal/profile"
)

// A policy rule matches the command that runs on this machine, so the needs
// must hold the override of the operating system, and no command for a remote
// server.
func TestPolicyNeeds(t *testing.T) {
	yes, no := true, false
	r := &profile.Resolved{
		Merged: profile.Manifest{
			Plugins: profile.Plugins{Include: []string{"sre-kit@acme"}},
			MCP:     profile.MCP{Strict: &yes, ClaudeAIConnectors: profile.ConnectorsNone},
			Session: profile.Session{InheritUserSettings: &no},
		},
		Prompt: []byte("Be careful.\n"),
		MCP: map[string]profile.MCPServer{
			"wiki": {Name: "wiki", Type: profile.MCPHTTP, URL: "https://wiki.example.com/mcp"},
			"figma": {
				Name: "figma", Type: profile.MCPStdio, Command: "npx", Args: []string{"-y", "figma-mcp@1.0.0"},
				Windows: &profile.MCPOverride{Command: "cmd", Args: []string{"/c", "npx"}},
			},
		},
	}
	want := policy.Needs{
		ExtraMCPServers: true, StrictMCPConfig: true, DropUserSettingSources: true,
		AppendSystemPromptFile: true, HideConnectors: true, Plugins: []string{"sre-kit@acme"},
		MCPServers: []policy.MCPServer{
			{Name: "figma", Command: []string{"npx", "-y", "figma-mcp@1.0.0"}},
			{Name: "wiki", URL: "https://wiki.example.com/mcp"},
		},
	}
	if got := PolicyNeeds(r, "linux"); !reflect.DeepEqual(got, want) {
		t.Errorf("linux:\n got %+v\nwant %+v", got, want)
	}
	want.MCPServers[0].Command = []string{"cmd", "/c", "npx"}
	if got := PolicyNeeds(r, "windows"); !reflect.DeepEqual(got, want) {
		t.Errorf("windows:\n got %+v\nwant %+v", got, want)
	}
	if got := PolicyNeeds(&profile.Resolved{}, "linux"); !reflect.DeepEqual(got, policy.Needs{}) {
		t.Errorf("an empty profile needs nothing, got %+v", got)
	}
}
