package policy

import (
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/yorch/ccshelf/internal/claude"
)

// tri is the answer of one match. maybe means that the documentation, or what
// ccshelf can see, does not decide it. The order matters: "any" is the maximum
// and "all" is the minimum.
type tri int

const (
	no tri = iota
	maybe
	yes
)

func when(b bool) tri {
	if b {
		return yes
	}
	return no
}

// MCPServer is one MCP server that a profile adds, as the --mcp-config file
// defines it. URL is empty for a stdio server. Command is the command and its
// arguments.
type MCPServer struct {
	Name    string
	URL     string
	Command []string
}

// mcpRule is a deniedMcpServers or allowedMcpServers entry with its full
// value. The value can hold a secret, so a rule is never printed or encoded.
type mcpRule struct {
	kind  string // serverName, serverUrl or serverCommand
	value string
	argv  []string
	// extra is true when the entry has more than its one documented key, so
	// Claude Code may drop it.
	extra bool
}

// newMCPRule reads one entry. ok is false for an entry that Claude Code drops.
func newMCPRule(e any) (r mcpRule, ok bool) {
	s, ok := serverRule(e)
	if !ok {
		return r, false
	}
	m := e.(map[string]any)
	r = mcpRule{kind: s.Kind, extra: len(m) != 1}
	if s.Kind != "serverCommand" {
		r.value, _ = m[s.Kind].(string)
		return r, true
	}
	for _, a := range m[s.Kind].([]any) {
		v, isStr := a.(string)
		if !isStr {
			return r, false
		}
		r.argv = append(r.argv, v)
	}
	return r, len(r.argv) > 0
}

func (r mcpRule) match(s MCPServer) tri {
	t := no
	switch r.kind {
	case "serverName":
		t = when(r.value == s.Name)
	case "serverUrl":
		if s.URL != "" {
			t = matchURL(r.value, s.URL)
		}
	case "serverCommand":
		if s.URL == "" {
			t = matchCommand(r.argv, s.Command)
		}
	}
	if r.extra {
		t = min(t, maybe)
	}
	return t
}

// documentedName holds the characters that the documentation allows in the
// serverName of an allowedMcpServers entry.
var documentedName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// allows is match for an entry of the allow list. Claude Code may drop an entry
// whose serverName has other characters than the documented ones, so a match of
// one is undecided.
func (r mcpRule) allows(s MCPServer) tri {
	t := r.match(s)
	if r.kind == "serverName" && !documentedName.MatchString(r.value) {
		t = min(t, maybe)
	}
	return t
}

func hasVar(s string) bool { return strings.Contains(s, "${") }

// matchCommand compares the command and every argument, in order. Claude Code
// expands ${VAR} on both sides from environments that ccshelf does not see in
// full, so a different text with a reference is undecided.
func matchCommand(want, have []string) tri {
	if len(want) != len(have) {
		return no
	}
	t := yes
	for i := range want {
		switch {
		case want[i] == have[i]:
		case hasVar(want[i]) || hasVar(have[i]):
			t = min(t, maybe)
		default:
			return no
		}
	}
	return t
}

// glob matches s against a pattern in which "*" stands for any text.
func glob(pattern, s string) bool {
	re := "(?s)^" + strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, ".*") + "$"
	ok, err := regexp.MatchString(re, s)
	return err == nil && ok
}

var defaultPorts = map[string]string{"https": "443", "http": "80"}

// matchURL applies the documented serverUrl rules (managed-mcp, "How serverUrl
// entries match"). A pattern in a form that the documentation does not
// describe is undecided.
func matchURL(pattern, raw string) tri {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || hasVar(pattern) || hasVar(raw) {
		return maybe
	}
	scheme, rest, ok := strings.Cut(pattern, "://")
	scheme = strings.ToLower(scheme)
	if !ok || (scheme != "*" && strings.Contains(scheme, "*")) {
		return maybe
	}
	host, path := rest, ""
	if i := strings.Index(rest, "/"); i >= 0 {
		host, path = rest[:i], rest[i:]
	}
	port := ""
	if i := strings.LastIndex(host, ":"); i > strings.LastIndex(host, "]") {
		host, port = host[:i], host[i+1:]
	}
	host = strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
	if host == "" || strings.ContainsAny(host, "@?# ") {
		return maybe
	}

	if scheme != "*" && scheme != u.Scheme {
		return no
	}
	if !glob(host, strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")) {
		return no
	}
	havePort := u.Port()
	if havePort == "" {
		havePort = defaultPorts[u.Scheme]
	}
	switch {
	case port != "":
		if !glob(port, havePort) {
			return no
		}
	case !strings.Contains(host, "*") && havePort != defaultPorts[u.Scheme]:
		return no
	}
	if path == "" || path == "/*" {
		return yes
	}
	have := u.EscapedPath()
	if have == "" {
		have = "/"
	}
	if u.RawQuery != "" || strings.Contains(have, "%") || strings.Contains(have, "/.") {
		return maybe // how Claude Code normalizes these is not documented
	}
	return when(glob(path, have))
}

// judgeServer decides whether the managed lists let Claude Code load a server
// that a profile adds with --mcp-config. The deny list wins over the allow
// list. Blocked is claimed only from evidence, and reason names the key, never
// its value.
func (p *Policy) judgeServer(s MCPServer) (state State, reason string) {
	undecided := ""
	for _, r := range p.mcpDeny {
		switch r.match(s) {
		case yes:
			return Blocked, "deniedMcpServers has a " + r.kind + " entry that matches it"
		case maybe:
			undecided = "ccshelf cannot tell whether a " + r.kind + " entry of deniedMcpServers matches it"
		}
	}
	if p.AllowedMcpServers != nil {
		// A name counts only when the list has no entry of the precise kind.
		kind := "serverCommand"
		if s.URL != "" {
			kind = "serverUrl"
		}
		if !slices.ContainsFunc(p.mcpAllow, func(r mcpRule) bool { return r.kind == kind }) {
			kind = "serverName"
		}
		t := no
		for _, r := range p.mcpAllow {
			if r.kind == kind {
				t = max(t, r.allows(s))
			}
		}
		switch {
		case t == maybe:
			undecided = "ccshelf cannot tell whether a " + kind + " entry of allowedMcpServers matches it"
		case t == no && p.AllowManagedMcpServersOnly != nil && *p.AllowManagedMcpServersOnly:
			return Blocked, "allowedMcpServers does not allow it, and allowManagedMcpServersOnly is on"
		case t == no:
			undecided = "managed allowedMcpServers does not allow it. An allowedMcpServers entry in other settings can still allow it, and ccshelf does not read those"
		}
	}
	if undecided != "" {
		return Unknown, undecided
	}
	return Available, ""
}

// marketMatch holds what matching needs from a marketplace source. The raw
// address can hold a credential, so it stays behind a pointer and is never
// printed or encoded.
type marketMatch struct{ raw, ref, path string }

// parts returns the raw address, the pinned ref and the path in the repository.
func (s MarketplaceSource) parts() marketMatch {
	if s.match != nil {
		return *s.match
	}
	return marketMatch{raw: s.Ref}
}

// repoID reduces a github, git or url source to host/path, so that every
// spelling of one repository compares equal. It is "" for other sources.
func (s MarketplaceSource) repoID() string {
	raw := s.parts().raw
	switch s.Kind {
	case "github":
		return "github.com/" + raw
	case "git", "url":
		if id, err := claude.ExpectedIdentity(raw); err == nil {
			return strings.TrimPrefix(id, "git:")
		}
	}
	return ""
}

var scpHost = regexp.MustCompile(`^[^@/\s]+@([^:/\s]+):`)

// host returns the host that a hostPattern entry is matched against, or "".
func (s MarketplaceSource) host() string {
	raw := s.parts().raw
	switch s.Kind {
	case "github":
		return "github.com"
	case "claudeai":
		return "claude.ai"
	case "git", "url":
		if strings.Contains(raw, "://") {
			if u, err := url.Parse(raw); err == nil {
				return strings.ToLower(u.Hostname())
			}
		} else if m := scpHost.FindStringSubmatch(raw); m != nil {
			return strings.ToLower(m[1])
		}
	}
	return ""
}

func matchRegexp(pattern, s string) tri {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return maybe // JavaScript has syntax that Go does not
	}
	return when(re.MatchString(s))
}

// matchPath compares a local path. Two spellings of one path are undecided.
func matchPath(want, have string) tri {
	switch {
	case want == have:
		return yes
	case filepath.Clean(want) == filepath.Clean(have):
		return maybe
	}
	return no
}

// ownerWildcard returns the owner of a valid "owner/*" entry.
func ownerWildcard(e MarketplaceSource) (string, bool) {
	owner, ok := strings.CutSuffix(e.parts().raw, "/*")
	return owner, ok && e.Kind == "github" && owner != "" && !strings.ContainsAny(owner, "*/")
}

// pattern handles the entry kinds that both lists match in the same way.
func (s MarketplaceSource) pattern(e MarketplaceSource) (t tri, handled bool) {
	switch e.Kind {
	case "hostPattern":
		if h := s.host(); h != "" {
			return matchRegexp(e.parts().raw, h), true
		}
		return no, true
	case "pathPattern":
		if s.Kind == "file" || s.Kind == "directory" {
			return matchRegexp(e.parts().raw, s.parts().raw), true
		}
		return no, true
	case "file", "directory":
		if s.Kind == e.Kind {
			return matchPath(e.parts().raw, s.parts().raw), true
		}
		return no, true
	case "skills-dir", "npm", "":
		return no, true
	case "github", "git", "url":
		return no, false
	}
	return maybe, true // a kind that ccshelf does not know
}

// allowedBy matches the source against a strictKnownMarketplaces entry. The
// match is exact: another spelling of the same repository does not match.
func (s MarketplaceSource) allowedBy(e MarketplaceSource) tri {
	if t, ok := s.pattern(e); ok {
		if s.Kind == "claudeai" {
			t = min(t, maybe) // a member's own uploads stay out, and the listing does not say
		}
		return t
	}
	if s.Kind != e.Kind {
		return no
	}
	want, have := e.parts(), s.parts()
	owner, wild := ownerWildcard(e)
	if wild {
		if !strings.HasPrefix(have.raw, owner+"/") {
			return no
		}
	} else if want.raw != have.raw {
		return no
	}
	if s.Kind == "url" {
		return yes
	}
	if want.ref != have.ref {
		return no
	}
	switch {
	case want.path == have.path, wild && want.path == "":
		return yes
	case have.path == "":
		return maybe // claude does not list the path of a marketplace
	}
	return no
}

// blockedBy matches the source against a blockedMarketplaces entry. The match
// is wide: it covers other spellings, and every ref and path unless the entry
// pins one.
func (s MarketplaceSource) blockedBy(e MarketplaceSource) tri {
	if t, ok := s.pattern(e); ok {
		if e.Kind == "hostPattern" && s.Kind == "git" && s.host() == "" {
			return maybe // "a wider set of forms", which the docs do not list
		}
		return t
	}
	want, have := e.parts(), s.parts()
	a, b := e.repoID(), s.repoID()
	var t tri
	switch owner, wild := ownerWildcard(e); {
	case wild:
		t = when(strings.HasPrefix(strings.ToLower(b), "github.com/"+strings.ToLower(owner)+"/"))
		if s.Kind == "url" {
			t = min(t, maybe)
		}
	case s.Kind == e.Kind && want.raw == have.raw:
		t = yes
	case a == "" || !strings.EqualFold(a, b):
		return no
	case a == b && strings.HasPrefix(a, "github.com/") && s.Kind != "url" && e.Kind != "url":
		t = yes
	default:
		t = maybe // letter case, another host, or a url entry against a clone
	}
	if want.ref != "" && want.ref != have.ref {
		return no
	}
	if want.path != "" && want.path != have.path {
		if have.path != "" {
			return no
		}
		t = min(t, maybe)
	}
	return t
}

// notMarketplaces are the names after "@" that Claude Code gives to plugins
// that come from no marketplace. The marketplace lists do not cover them.
// skills-dir is separate, because both lists can stop it.
var notMarketplaces = map[string]bool{"": true, "synced": true, "builtin": true, "inline": true, "npm": true}

// NotMarketplace reports whether the part of a plugin id after "@" names
// something other than a marketplace that a user adds, for example "builtin".
func NotMarketplace(name string) bool { return notMarketplaces[name] || name == "skills-dir" }

func isSkillsDir(e MarketplaceSource) bool { return e.Kind == "skills-dir" }

// listsActive reports whether policy restricts marketplaces at all. A blocklist
// that names only skills-dir does not.
func (p *Policy) listsActive() bool {
	return p.StrictKnownMarketplaces != nil ||
		slices.ContainsFunc(p.BlockedMarketplaces, func(e MarketplaceSource) bool { return !isSkillsDir(e) })
}

// comparable reports whether ccshelf knows how to match this source.
func (s MarketplaceSource) comparable() bool {
	switch s.Kind {
	case "github", "git", "url", "file", "directory":
		return s.parts().raw != ""
	}
	return s.Kind == "claudeai"
}

// needsSource reports whether the verdict on the marketplace depends on where
// it comes from.
func (p *Policy) needsSource(name string) bool {
	return p.listsActive() && !notMarketplaces[name] && name != "skills-dir" &&
		(p.StrictKnownMarketplaces == nil || len(p.StrictKnownMarketplaces) > 0)
}

// judgeMarketplace decides whether the managed lists stop plugins of the named
// marketplace from loading. src is nil when its source is not known, and
// unknownWhy then says why.
func (p *Policy) judgeMarketplace(name string, src *MarketplaceSource, unknownWhy string) (state State, reason string) {
	strict := p.StrictKnownMarketplaces
	if name == "skills-dir" {
		switch {
		case slices.ContainsFunc(p.BlockedMarketplaces, isSkillsDir):
			return Blocked, "blockedMarketplaces lists skills-dir"
		case strict != nil && !slices.ContainsFunc(strict, isSkillsDir):
			return Blocked, "strictKnownMarketplaces does not list skills-dir"
		}
		return Available, ""
	}
	if !p.listsActive() || notMarketplaces[name] {
		return Available, ""
	}
	if strict != nil && len(strict) == 0 {
		return Blocked, "strictKnownMarketplaces is empty, which allows no marketplace"
	}
	if src == nil {
		return Unknown, unknownWhy
	}
	if !src.comparable() {
		return Unknown, "ccshelf does not know how to match the source type of this marketplace"
	}
	t := no
	for _, e := range p.BlockedMarketplaces {
		t = max(t, src.blockedBy(e))
	}
	if t == yes {
		return Blocked, "its source is listed in blockedMarketplaces"
	}
	if strict != nil {
		a := no
		for _, e := range strict {
			a = max(a, src.allowedBy(e))
		}
		switch a {
		case no:
			return Blocked, "its source is not among strictKnownMarketplaces"
		case maybe:
			return Unknown, "ccshelf cannot tell whether an entry of strictKnownMarketplaces matches its source"
		}
	}
	if t == maybe {
		return Unknown, "ccshelf cannot tell whether an entry of blockedMarketplaces matches its source"
	}
	return Available, ""
}

// listedSource converts a marketplace that claude lists.
func listedSource(m claude.Marketplace) MarketplaceSource {
	doc := map[string]any{"source": strings.ToLower(m.Kind), "repo": m.Repo, "url": m.URL, "path": m.Path}
	if ref := m.Ref(); ref != "" {
		doc["ref"] = ref
	}
	return redactMarketplace(doc)
}
