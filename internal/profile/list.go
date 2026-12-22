package profile

import (
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/yorch/ccshelf/internal/ui"
)

// Summary is one row of `ccshelf ls`.
type Summary struct {
	Name        string
	Description string
	Owner       string
	Status      string
	Kind        Kind
	// Source is the id of the source the profile comes from.
	Source string
	// Shadows lists the ids of sources whose profile of the same name this
	// personal profile shadows.
	Shadows []string
	// Conflict lists the ids of every source holding the name when the
	// collision rules make it an error (Resolve would fail).
	Conflict []string
	// Err is set when the profile file is invalid. Other fields are partial.
	Err string
}

// List summarizes every profile in sources, sorted by name. List includes
// invalid profiles with Err set, rather than failing the listing. Callers
// decide which sources to pass. They should leave out project sources unless
// those are trusted.
func List(sources []Source) ([]Summary, error) {
	type entry struct {
		src  Source
		file *File
		err  error
	}
	if err := checkKinds(sources); err != nil {
		return nil, err
	}
	by := map[string][]entry{}
	seen := map[string]bool{}
	for _, s := range sources {
		if seen[s.ID()] {
			continue
		}
		seen[s.ID()] = true
		names, err := s.Names()
		if err != nil {
			return nil, fmt.Errorf("listing profiles in %s: %w", s.ID(), err)
		}
		for _, n := range names {
			f, err := s.Open(n)
			by[n] = append(by[n], entry{s, f, err})
		}
	}
	var out []Summary
	for _, n := range sortedKeys(by) {
		es := by[n]
		pick := es[0]
		var shadows, conflict []string
		if len(es) > 1 {
			var personal []entry
			project := false
			for _, e := range es {
				if e.src.Kind() == KindPersonal {
					personal = append(personal, e)
				}
				if e.src.Kind() == KindProject {
					project = true
				}
			}
			if !project && len(personal) == 1 {
				pick = personal[0]
				for _, e := range es {
					if e.src != pick.src {
						shadows = append(shadows, e.src.ID())
					}
				}
			} else {
				for _, e := range es {
					conflict = append(conflict, e.src.ID())
				}
			}
		}
		s := Summary{Name: n, Kind: pick.src.Kind(), Source: pick.src.ID(), Shadows: shadows, Conflict: conflict}
		if pick.err != nil {
			s.Err = pick.err.Error()
		} else {
			m := pick.file.Manifest.WithDefaults()
			s.Description, s.Owner, s.Status = m.Description, m.Owner, m.Status
		}
		out = append(out, s)
	}
	return out, nil
}

// redactURL returns scheme://host/path of raw with userinfo, query and
// fragment removed, so that nothing secret reaches the screen or a log.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "<invalid url>"
	}
	return u.Scheme + "://" + u.Host + u.EscapedPath()
}

// Describe renders a resolved profile as stable, human-readable text for
// `ccshelf show`. It contains no absolute paths and no timestamps, so it is
// safe to compare in golden files. It never prints secrets: environment values
// are shown as <redacted>, MCP URLs lose their query and fragment, and a
// prompt is shown as its size and a short digest, never its text (B6). Each line
// passes through ui.SanitizeLine, so text from a source cannot reach the
// terminal as an escape sequence.
func Describe(r *Resolved) string {
	var b strings.Builder
	p := func(format string, a ...any) {
		b.WriteString(ui.SanitizeLine(fmt.Sprintf(format, a...)) + "\n")
	}
	m := r.Merged
	p("Profile: %s (%s)", r.Name, r.Kind)
	if m.Description != "" {
		p("Description: %s", m.Description)
	}
	if m.Owner != "" {
		p("Owner: %s", m.Owner)
	}
	status := m.Status
	if m.SupersededBy != "" {
		status += " (superseded by " + m.SupersededBy + ")"
	}
	p("Status: %s", status)
	if m.Account != "" {
		p("Account: %s", m.Account)
	}
	var chain []string
	for _, f := range r.Chain {
		chain = append(chain, fmt.Sprintf("%s [%s]", f.Name, PortableSourceID(f.Source)))
	}
	p("Chain: %s", strings.Join(chain, " -> "))
	list := func(label string, items []string) {
		if len(items) > 0 {
			p("  %s: %s", label, strings.Join(items, ", "))
		}
	}
	p("Plugins:")
	p("  mode: %s", m.Plugins.Mode)
	list("include", m.Plugins.Include)
	list("exclude", m.Plugins.Exclude)
	if len(m.Skills.Off)+len(m.Skills.NameOnly) > 0 {
		p("Skills:")
		list("off", m.Skills.Off)
		list("name_only", m.Skills.NameOnly)
	}
	p("MCP:")
	for _, n := range m.MCP.Servers {
		s := r.MCP[n]
		target := s.Command
		if s.Type != MCPStdio {
			target = redactURL(s.URL)
		}
		p("  server %s: %s %s", n, s.Type, target)
	}
	// Unset values print their effective behavior so a reader can tell
	// "not set" from a value: unset connectors keep claude.ai connectors,
	// and unset strict is not strict.
	p("  claudeai_connectors: %s%s", m.EffectiveConnectors(), defaultNote(m.MCP.ClaudeAIConnectors == ""))
	p("  strict: %t%s", m.IsStrict(), defaultNote(m.MCP.Strict == nil))
	p("Session:")
	if m.Session.Model != "" {
		p("  model: %s", m.Session.Model)
	}
	if m.Session.Effort != "" {
		p("  effort: %s", m.Session.Effort)
	}
	if m.Session.OutputStyle != "" {
		p("  output_style: %s", m.Session.OutputStyle)
	}
	if m.Session.AppendSystemPromptFile != "" {
		p("  prompt: %s (%d bytes, sha256:%s)", m.Session.AppendSystemPromptFile, len(r.Prompt), digest(r.Prompt)[:12])
	}
	p("  inherit_user_settings: %t", m.InheritsUserSettings())
	if len(r.Instructions) > 0 || r.InstructionsCutBy != "" {
		p("Instructions:")
		if r.InstructionsCutBy != "" {
			p("  inherit = false in %s dropped the files of its parent profiles", r.InstructionsCutBy)
		}
		for i, f := range r.Instructions {
			p("  %d. %s (profile %s, %s, %d bytes, sha256:%s)", i+1, f.Path, f.Profile, f.Source, f.Bytes, f.Digest[:12])
		}
		if len(r.Instructions) > 0 {
			p("  joined: %d bytes, sha256:%s", len(r.InstructionsText), digest(r.InstructionsText)[:12])
		}
	}
	envNames := sortedKeys(m.Session.Env)
	for _, k := range envNames {
		p("  env %s = <redacted>", k)
	}
	p("Policy:")
	p("  on_blocked: %s", m.Policy.OnBlocked)
	if len(m.WhenToUse) > 0 {
		p("When to use: %s", strings.Join(m.WhenToUse, "; "))
	}
	if len(m.AvoidWhen) > 0 {
		p("Avoid when: %s", strings.Join(m.AvoidWhen, "; "))
	}
	ws := append([]string(nil), r.Warnings...)
	sort.Strings(ws)
	for _, w := range ws {
		p("Warning: %s", w)
	}
	p("Closure: sha256:%s", r.Closure.Hash)
	for _, it := range r.Closure.Items {
		risk := ""
		if it.Risky {
			risk = " risky"
		}
		p("  %s %s %s%s", it.Kind, it.Name, it.Digest[:12], risk)
	}
	return b.String()
}

func defaultNote(unset bool) string {
	if unset {
		return " (default)"
	}
	return ""
}
