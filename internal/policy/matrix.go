package policy

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/yorch/ccshelf/internal/claude"
	"github.com/yorch/ccshelf/internal/names"
)

// FeatureID names a launcher capability.
type FeatureID string

// Launcher capabilities, in display order (see AllFeatures).
const (
	// SettingsMasking is the generated --settings file (enabledPlugins,
	// skillOverrides, env). Always available.
	SettingsMasking FeatureID = "settings-masking"
	// HideConnectors is disableClaudeAiConnectors in the generated settings.
	HideConnectors FeatureID = "hide-connectors"
	// DenyMCPServers is deniedMcpServers in the generated settings.
	DenyMCPServers FeatureID = "deny-mcp-servers"
	// AddMCPConfig is the --mcp-config flag.
	AddMCPConfig FeatureID = "add-mcp-config"
	// StrictMCPConfig is the --strict-mcp-config flag. Claude Code exits at
	// startup when it is used while a managed-mcp.json is deployed, and it
	// counts as a sideload flag.
	StrictMCPConfig FeatureID = "strict-mcp-config"
	// PluginDir is --plugin-dir and CLAUDE_CODE_PLUGIN_DIRS.
	PluginDir FeatureID = "plugin-dir"
	// Agents is the --agents flag.
	Agents FeatureID = "agents"
	// SettingSources is the --setting-sources flag.
	SettingSources FeatureID = "setting-sources"
	// AppendSystemPromptFile is --append-system-prompt-file.
	AppendSystemPromptFile FeatureID = "append-system-prompt-file"
	// ForcedPlugins lists plugins that cannot be masked. Its state is
	// Blocked when there are any (masking them is impossible).
	ForcedPlugins FeatureID = "forced-plugins"
)

// AllFeatures is the stable display and JSON order.
var AllFeatures = []FeatureID{
	SettingsMasking, HideConnectors, DenyMCPServers, AddMCPConfig, StrictMCPConfig, PluginDir,
	Agents, SettingSources, AppendSystemPromptFile, ForcedPlugins,
}

// State is the availability of a feature.
type State string

// Feature states. Unknown is a valid state: server-managed settings cannot
// be read locally, and an unreadable local source hides what it enforces.
const (
	Available State = "available"
	Blocked   State = "blocked"
	Unknown   State = "unknown"
)

// Feature is the evaluated state of one capability.
type Feature struct {
	ID     FeatureID `json:"id"`
	State  State     `json:"state"`
	Reason string    `json:"reason"`
	// Source names the managed key or file behind a non-available state.
	Source string `json:"source,omitempty"`
	// Items lists plugin ids for ForcedPlugins.
	Items []string `json:"items,omitempty"`
}

// Matrix is the capability matrix for one machine.
type Matrix struct {
	Features map[FeatureID]Feature
	// Sources, Unknown and Warnings are copied from the Policy.
	Sources  []Source
	Unknown  []string
	Warnings []string
	// PartialVisibility and PartialReasons are copied from the Policy.
	PartialVisibility bool
	PartialReasons    []string
	// mcpFilters names the managed keys that filter MCP servers a profile
	// adds (allowedMcpServers, allowManagedMcpServersOnly, deniedMcpServers).
	mcpFilters []string
	// pol is the evaluated policy. sources maps a marketplace name to its
	// source, and sourceWhy says why a name is absent.
	pol       *Policy
	sources   map[string]MarketplaceSource
	sourceWhy string
	// forced and forcedOff are sorted plugin ids.
	forced, forcedOff []string
}

// Evaluate computes the capability matrix. It is pure: no I/O, and it never
// runs claude. A nil policy means "no managed policy". installed supplies
// the "required by your org" marker of plugins.
func Evaluate(p *Policy, installed []claude.Plugin) *Matrix {
	if p == nil {
		p = &Policy{}
	}
	m := &Matrix{
		Features: map[FeatureID]Feature{},
		Sources:  p.Sources, Unknown: p.Unknown, Warnings: append([]string(nil), p.Warnings...),

		PartialVisibility: p.PartialVisibility, PartialReasons: p.PartialReasons,

		pol: p, sourceWhy: "ccshelf does not know where this marketplace comes from",
	}
	if p.AllowedMcpServers != nil {
		m.mcpFilters = append(m.mcpFilters, "allowedMcpServers")
	}
	if p.AllowManagedMcpServersOnly != nil && *p.AllowManagedMcpServersOnly {
		m.mcpFilters = append(m.mcpFilters, "allowManagedMcpServersOnly")
	}
	if len(p.DeniedMcpServers) > 0 {
		m.mcpFilters = append(m.mcpFilters, "deniedMcpServers")
	}
	if p.ManagedMCPFile {
		m.Warnings = append(m.Warnings, "managed-mcp.json is deployed: --mcp-config and --strict-mcp-config make Claude Code exit at startup, so a profile cannot add MCP servers with them")
	}
	set := func(f Feature) { m.Features[f.ID] = f }

	set(Feature{
		ID: SettingsMasking, State: Available,
		Reason: "the generated --settings file is not a sideload flag, and policy cannot disable it. Keys that managed settings lock (force-enabled plugins) still win",
	})
	set(Feature{
		ID: HideConnectors, State: Available,
		Reason: "disableClaudeAiConnectors is valid in any settings file",
	})
	set(Feature{
		ID: DenyMCPServers, State: Available,
		Reason: "deniedMcpServers is valid in any settings file. Entries need full server names such as plugin:context7:context7",
	})
	set(Feature{
		ID: AppendSystemPromptFile, State: Available,
		Reason: "not a sideload flag",
	})

	// Features that depend on sideload flags or an unreadable source.
	sideload := func(id FeatureID, flag string) Feature {
		switch {
		case p.DisableSideloadFlags != nil && *p.DisableSideloadFlags:
			return Feature{
				ID: id, State: Blocked, Source: "disableSideloadFlags",
				Reason: "managed settings set disableSideloadFlags, which rejects " + flag,
			}
		case p.Unreadable:
			return Feature{
				ID: id, State: Unknown,
				Reason: "a managed source exists but could not be read, so disableSideloadFlags is not known",
			}
		case p.PartialVisibility:
			return Feature{
				ID: id, State: Unknown,
				Reason: "managed policy is only partially visible from here (" + strings.Join(p.PartialReasons, "; ") + "), so disableSideloadFlags is not known",
			}
		}
		return Feature{ID: id, State: Available, Reason: "no readable managed policy sets disableSideloadFlags"}
	}
	set(sideload(PluginDir, "--plugin-dir and CLAUDE_CODE_PLUGIN_DIRS"))
	set(sideload(Agents, "--agents"))

	mcp := sideload(AddMCPConfig, "--mcp-config")
	strict := sideload(StrictMCPConfig, "--strict-mcp-config")
	if mcp.State != Blocked && p.ManagedMCPFile {
		mcp = Feature{
			ID: AddMCPConfig, State: Blocked, Source: "managed-mcp.json",
			Reason: "a managed-mcp.json is deployed: MCP is under exclusive control and Claude Code exits at startup when --mcp-config is used",
		}
	}
	if strict.State != Blocked && p.ManagedMCPFile {
		strict = Feature{
			ID: StrictMCPConfig, State: Blocked, Source: "managed-mcp.json",
			Reason: "a managed-mcp.json is deployed: Claude Code exits at startup when --strict-mcp-config, or any --mcp-config even an empty one, is used",
		}
	}
	if len(m.mcpFilters) > 0 && mcp.State != Blocked {
		mcp.Reason += ". Managed " + strings.Join(m.mcpFilters, ", ") + " still filter the servers that --mcp-config adds"
	}
	set(mcp)
	set(strict)

	ss := Feature{ID: SettingSources, State: Available, Reason: "not restricted by any readable managed key"}
	switch {
	case p.Unreadable:
		ss = Feature{ID: SettingSources, State: Unknown, Reason: "a managed source exists but could not be read"}
	case p.PartialVisibility:
		ss = Feature{ID: SettingSources, State: Unknown, Reason: "managed policy is only partially visible from here (" + strings.Join(p.PartialReasons, "; ") + ")"}
	}
	set(ss)

	forced := map[string]bool{}
	off := map[string]bool{}
	malformed := map[string]bool{}
	for id, on := range p.EnabledPlugins {
		switch {
		case !names.PluginID.MatchString(id):
			malformed[id] = true
		case on:
			forced[id] = true
		default:
			off[id] = true
		}
	}
	for _, pl := range installed {
		switch {
		case !pl.RequiredByOrg:
		case !names.PluginID.MatchString(pl.ID):
			malformed[pl.ID] = true
		default:
			forced[pl.ID] = true
		}
	}
	// Such an id never equals an id that the launcher writes, and the user
	// cannot correct managed settings, so it must not stop a launch.
	for _, id := range sortedKeys(malformed) {
		m.Warnings = append(m.Warnings, fmt.Sprintf("managed policy names the plugin %q, which is not a plugin id of the form name@marketplace, so ccshelf ignores it", id))
	}
	m.forced, m.forcedOff = sortedKeys(forced), sortedKeys(off)
	fp := Feature{ID: ForcedPlugins, State: Available, Reason: "no plugin is force-enabled by policy"}
	if len(m.forced) > 0 {
		fp = Feature{
			ID: ForcedPlugins, State: Blocked, Source: "enabledPlugins / required by your org", Items: m.forced,
			Reason: "these plugins are force-enabled by policy and cannot be masked. They stay on in every profile",
		}
	}
	switch {
	case fp.State != Available:
	case p.Unreadable:
		fp = Feature{
			ID: ForcedPlugins, State: Unknown,
			Reason: "a managed source exists but could not be read, so plugins it force-enables may not be listed",
		}
	case p.PartialVisibility:
		fp = Feature{
			ID: ForcedPlugins, State: Unknown,
			Reason: "managed policy is only partially visible from here (" + strings.Join(p.PartialReasons, "; ") + "), so plugins it force-enables may not be listed",
		}
	}
	set(fp)
	return m
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// LockedPlugins returns the plugin ids that cannot be masked because policy
// force-enables them, sorted.
func (m *Matrix) LockedPlugins() []string { return append([]string(nil), m.forced...) }

// BlockedPlugins returns the plugin ids policy force-disables, sorted.
func (m *Matrix) BlockedPlugins() []string { return append([]string(nil), m.forcedOff...) }

// NeedsMarketplaces reports whether the verdict on one of the plugins depends
// on where its marketplace comes from. The caller then lists the marketplaces
// and passes them to SetMarketplaces.
func (m *Matrix) NeedsMarketplaces(plugins []string) bool {
	return slices.ContainsFunc(plugins, func(id string) bool {
		_, mkt := claude.SplitID(id)
		return m.pol.needsSource(mkt)
	})
}

// SetMarketplaces gives the matrix the marketplaces that claude lists. When
// err is not nil the sources stay unknown.
func (m *Matrix) SetMarketplaces(list []claude.Marketplace, err error) {
	m.sources = nil
	if err != nil {
		m.sourceWhy = "ccshelf could not list the marketplaces: " + err.Error()
		return
	}
	m.sourceWhy = "claude does not list this marketplace exactly once, so its source is not known"
	m.sources = map[string]MarketplaceSource{}
	count := map[string]int{}
	for _, x := range list {
		count[x.Name]++
		m.sources[x.Name] = listedSource(x)
	}
	for name, n := range count {
		if n > 1 {
			delete(m.sources, name)
		}
	}
}

// PluginState says whether managed policy lets an installed plugin load: Blocked
// when policy turns it off or blocks its marketplace. SetMarketplaces must come
// first when NeedsMarketplaces reports true for the plugin.
func (m *Matrix) PluginState(id string) (state State, reason string) {
	if len(m.blockedOf([]string{id})) > 0 {
		return Blocked, "managed enabledPlugins turns it off"
	}
	blocked, unknown := m.marketplaceVerdicts([]string{id})
	switch {
	case len(blocked) > 0:
		return Blocked, "marketplace " + blocked[0].Name + ": " + blocked[0].Reason
	case len(unknown) > 0:
		return Unknown, "marketplace " + unknown[0].Name + ": " + unknown[0].Reason
	}
	return Available, ""
}

// marketplaceVerdicts judges the marketplaces of the plugins, sorted by name.
// The source that claude lists wins over the one that managed
// extraKnownMarketplaces declares.
func (m *Matrix) marketplaceVerdicts(plugins []string) (blocked, unknown []Verdict) {
	byMarket := map[string][]string{}
	var order []string
	for _, id := range plugins {
		_, mkt := claude.SplitID(id)
		if byMarket[mkt] == nil {
			order = append(order, mkt)
		}
		byMarket[mkt] = append(byMarket[mkt], id)
	}
	sort.Strings(order)
	for _, name := range order {
		var src *MarketplaceSource
		if s, ok := m.sources[name]; ok {
			src = &s
		} else if s, ok := m.pol.ExtraKnownMarketplaces[name]; ok {
			src = &s
		}
		state, why := m.pol.judgeMarketplace(name, src, m.sourceWhy)
		v := Verdict{Name: name, Plugins: byMarket[name], Reason: why}
		switch state {
		case Blocked:
			blocked = append(blocked, v)
		case Unknown:
			unknown = append(unknown, v)
		}
	}
	return blocked, unknown
}

// serverVerdicts judges the MCP servers that a profile adds.
func (m *Matrix) serverVerdicts(servers []MCPServer) (blocked, unknown []Verdict) {
	for _, s := range servers {
		state, why := m.pol.judgeServer(s)
		switch state {
		case Blocked:
			blocked = append(blocked, Verdict{Name: s.Name, Reason: why})
		case Unknown:
			unknown = append(unknown, Verdict{Name: s.Name, Reason: why})
		}
	}
	return blocked, unknown
}

// blockedOf returns the ids that policy force-disables, sorted. A plugin that
// Claude Code reports as required by the org is not blocked.
func (m *Matrix) blockedOf(ids []string) []string {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var out []string
	for _, id := range m.forcedOff {
		if want[id] && !slices.Contains(m.forced, id) {
			out = append(out, id)
		}
	}
	return out
}

// Needs says what a profile wants from the launcher.
type Needs struct {
	ExtraMCPServers        bool // --mcp-config
	StrictMCPConfig        bool // --strict-mcp-config
	PluginDir              bool // --plugin-dir
	Agents                 bool // --agents
	DropUserSettingSources bool // --setting-sources
	AppendSystemPromptFile bool
	HideConnectors         bool
	DenyMCPServers         bool
	// Plugins lists the plugin ids the profile includes.
	Plugins []string
	// MCPServers lists the servers that --mcp-config adds.
	MCPServers []MCPServer
}

// Verdict is one MCP server or marketplace that policy blocks or may block.
type Verdict struct {
	Name string
	// Plugins lists the needed plugins of a marketplace.
	Plugins []string
	Reason  string
}

func (v Verdict) String() string {
	if len(v.Plugins) > 0 {
		return fmt.Sprintf("%s for %s (%s)", v.Name, strings.Join(v.Plugins, ", "), v.Reason)
	}
	return fmt.Sprintf("%s (%s)", v.Name, v.Reason)
}

func joinVerdicts(vs []Verdict) string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = v.String()
	}
	return strings.Join(out, "; ")
}

// Applied is what the launcher may do. A field is true only when the profile
// needs the feature and the matrix does not block it.
type Applied struct {
	ExtraMCPServers        bool
	StrictMCPConfig        bool
	PluginDir              bool
	Agents                 bool
	DropUserSettingSources bool
	AppendSystemPromptFile bool
	HideConnectors         bool
	DenyMCPServers         bool
	// Dropped lists blocked features the profile needed (on_blocked = warn).
	Dropped []FeatureID
	// Warnings are user-visible messages: dropped features, and features
	// whose state is unknown and are attempted anyway.
	Warnings []string
	// Locked lists plugins that cannot be masked.
	Locked []string
	// BlockedPlugins lists the needed plugins that policy turns off, sorted.
	BlockedPlugins []string
	// BlockedMarketplaces and BlockedServers list what policy keeps from
	// loading. The Unknown lists hold what ccshelf cannot decide.
	BlockedMarketplaces, UnknownMarketplaces []Verdict
	BlockedServers, UnknownServers           []Verdict
}

// PluginsOff lists the needed plugins that policy keeps off, by id or by
// marketplace.
func (a *Applied) PluginsOff() []string {
	out := slices.Clone(a.BlockedPlugins)
	for _, v := range a.BlockedMarketplaces {
		out = append(out, v.Plugins...)
	}
	return out
}

// BlockedError is returned by Plan when on_blocked is "fail" and a needed
// feature, plugin, marketplace or MCP server is blocked. It maps to exit code 3.
type BlockedError struct {
	// Feature is the blocked feature, or "" when something else is blocked.
	Feature FeatureID
	// Plugins are the blocked plugin ids.
	Plugins []string
	// Marketplaces and Servers are the blocked marketplaces and MCP servers.
	Marketplaces, Servers []Verdict
	Reason                string
}

// Error implements error.
func (e *BlockedError) Error() string {
	if len(e.Plugins) > 0 {
		return fmt.Sprintf("managed policy blocks plugins of the profile: %s (%s)", strings.Join(e.Plugins, ", "), e.Reason)
	}
	var parts []string
	if len(e.Marketplaces) > 0 {
		parts = append(parts, "managed policy blocks marketplaces of the profile: "+joinVerdicts(e.Marketplaces))
	}
	if len(e.Servers) > 0 {
		parts = append(parts, "managed policy blocks MCP servers of the profile: "+joinVerdicts(e.Servers))
	}
	if len(parts) > 0 {
		return strings.Join(parts, ". ")
	}
	return fmt.Sprintf("feature %s is blocked by managed policy: %s", e.Feature, e.Reason)
}

// ExitCode is the process exit code for this error.
func (e *BlockedError) ExitCode() int { return 3 }

// ErrOnBlocked is wrapped by Plan for an invalid on_blocked value.
var ErrOnBlocked = errors.New("on_blocked must be \"warn\" or \"fail\"")

// Plan decides what the launcher may do for a profile's needs. onBlocked is
// "warn" (default when empty: drop the feature and record a warning) or
// "fail" (return *BlockedError). A feature in the Unknown state is attempted
// with a warning, never failed on: blocked state is only claimed from
// evidence, and claude is never run to find out.
func (m *Matrix) Plan(need Needs, onBlocked string) (*Applied, error) {
	switch onBlocked {
	case "", "warn", "fail":
	default:
		return nil, fmt.Errorf("%w (got %q)", ErrOnBlocked, onBlocked)
	}
	a := &Applied{Locked: m.LockedPlugins()}
	type req struct {
		id   FeatureID
		need bool
		dst  *bool
	}
	for _, r := range []req{
		{SettingsMasking, true, new(bool)},
		{HideConnectors, need.HideConnectors, &a.HideConnectors},
		{DenyMCPServers, need.DenyMCPServers, &a.DenyMCPServers},
		{AddMCPConfig, need.ExtraMCPServers, &a.ExtraMCPServers},
		{StrictMCPConfig, need.StrictMCPConfig, &a.StrictMCPConfig},
		{PluginDir, need.PluginDir, &a.PluginDir},
		{Agents, need.Agents, &a.Agents},
		{SettingSources, need.DropUserSettingSources, &a.DropUserSettingSources},
		{AppendSystemPromptFile, need.AppendSystemPromptFile, &a.AppendSystemPromptFile},
	} {
		if !r.need {
			continue
		}
		f, ok := m.Features[r.id]
		if !ok {
			f = Feature{ID: r.id, State: Unknown, Reason: "feature not evaluated"}
		}
		switch f.State {
		case Blocked:
			if onBlocked == "fail" {
				return nil, &BlockedError{Feature: r.id, Reason: f.Reason}
			}
			a.Dropped = append(a.Dropped, r.id)
			a.Warnings = append(a.Warnings, fmt.Sprintf("%s is blocked by managed policy and was dropped: %s", r.id, f.Reason))
		case Unknown:
			*r.dst = true
			a.Warnings = append(a.Warnings, fmt.Sprintf("%s may be blocked by managed policy (state unknown): %s", r.id, f.Reason))
		default:
			*r.dst = true
		}
	}
	if a.BlockedPlugins = m.blockedOf(need.Plugins); len(a.BlockedPlugins) > 0 {
		const reason = "enabledPlugins is false in managed settings"
		if onBlocked == "fail" {
			return nil, &BlockedError{Plugins: a.BlockedPlugins, Reason: reason}
		}
		a.Warnings = append(a.Warnings, fmt.Sprintf("managed policy blocks plugins of the profile, so they stay off: %s (%s)", strings.Join(a.BlockedPlugins, ", "), reason))
	}
	a.BlockedMarketplaces, a.UnknownMarketplaces = m.marketplaceVerdicts(need.Plugins)
	if a.ExtraMCPServers {
		a.BlockedServers, a.UnknownServers = m.serverVerdicts(need.MCPServers)
	}
	if onBlocked == "fail" && len(a.BlockedMarketplaces)+len(a.BlockedServers) > 0 {
		return nil, &BlockedError{Marketplaces: a.BlockedMarketplaces, Servers: a.BlockedServers}
	}
	for _, x := range []struct {
		vs   []Verdict
		text string
	}{
		{a.BlockedMarketplaces, "managed policy blocks marketplaces of the profile, so their plugins do not load: "},
		{a.UnknownMarketplaces, "managed policy may block marketplaces of the profile (state unknown): "},
		{a.BlockedServers, "managed policy blocks MCP servers of the profile, so they do not load: "},
		{a.UnknownServers, "managed policy may block MCP servers of the profile (state unknown): "},
	} {
		if len(x.vs) > 0 {
			a.Warnings = append(a.Warnings, x.text+joinVerdicts(x.vs))
		}
	}
	if len(a.Locked) > 0 {
		a.Warnings = append(a.Warnings, "always on by policy, cannot be masked: "+strings.Join(a.Locked, ", "))
	}
	return a, nil
}

// jsonDoc is the stable machine-readable form (version 1).
type jsonDoc struct {
	Version       int       `json:"version"`
	Features      []Feature `json:"features"`
	LockedPlugins []string  `json:"locked_plugins"`
	Unknown       []string  `json:"unknown"`
	Warnings      []string  `json:"warnings"`
	// PartialVisibility is true when a machine-specific blind spot (such as
	// WSL without a readable Windows policy) hides sources that could hold
	// lock keys; PartialReasons says why.
	PartialVisibility bool     `json:"partial_visibility"`
	PartialReasons    []string `json:"partial_reasons"`
	// ServerManagedReadable is always false: server-managed settings
	// (claude.ai admin console, Claude apps gateway) cannot be read locally
	// and rank above every local source.
	ServerManagedReadable bool `json:"server_managed_readable"`
}

// JSON renders the matrix as {"version":1,"features":[...],...}, indented
// with two spaces and ending in a newline. Only key names and states appear,
// never policy values.
func (m *Matrix) JSON() ([]byte, error) {
	d := jsonDoc{
		Version: 1, LockedPlugins: nonNil(m.forced), Unknown: nonNil(m.Unknown), Warnings: nonNil(m.Warnings),
		PartialVisibility: m.PartialVisibility, PartialReasons: nonNil(m.PartialReasons),
	}
	for _, id := range AllFeatures {
		d.Features = append(d.Features, m.Features[id])
	}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode capability matrix: %w", err)
	}
	return append(b, '\n'), nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Text renders the whole matrix as text. Only tests call it: `doctor --policy`
// has its own table in internal/cli/orgcmd.
func (m *Matrix) Text() string {
	var b strings.Builder
	b.WriteString("Managed policy sources (highest rank first)\n")
	if len(m.Sources) == 0 {
		b.WriteString("  none checked\n")
	}
	for _, s := range m.Sources {
		state := "absent"
		if s.Present {
			state = "present"
			if s.Used {
				state += ", used"
			}
			if len(s.Keys) > 0 {
				state += ", keys: " + strings.Join(s.Keys, " ")
			}
		}
		fmt.Fprintf(&b, "  [%s] %s: %s\n", s.Kind, s.Location, state)
	}
	if len(m.Unknown) > 0 {
		b.WriteString("\nUnknown\n")
		for _, u := range m.Unknown {
			fmt.Fprintf(&b, "  - %s\n", u)
		}
	}
	if len(m.Warnings) > 0 {
		b.WriteString("\nWarnings\n")
		for _, w := range m.Warnings {
			fmt.Fprintf(&b, "  - %s\n", w)
		}
	}
	if m.PartialVisibility {
		b.WriteString("\nPartial visibility (features that depend on a lock key are reported unknown)\n")
		for _, r := range m.PartialReasons {
			fmt.Fprintf(&b, "  - %s\n", r)
		}
	}
	b.WriteString("\nCapabilities\n")
	for _, id := range AllFeatures {
		f := m.Features[id]
		fmt.Fprintf(&b, "  %-26s %-9s %s\n", f.ID, f.State, f.Reason)
		if len(f.Items) > 0 {
			fmt.Fprintf(&b, "  %-26s %-9s %s\n", "", "", strings.Join(f.Items, ", "))
		}
	}
	if len(m.forcedOff) > 0 {
		fmt.Fprintf(&b, "\nForce-disabled by policy: %s\n", strings.Join(m.forcedOff, ", "))
	}
	b.WriteString("\nServer-managed settings (claude.ai admin console, Claude apps gateway) cannot be read locally and rank above every source listed here.\n")
	return b.String()
}
