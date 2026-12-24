package trust

import (
	"bytes"
	"fmt"
	"io"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/names"
	"github.com/yorch/ccshelf/internal/profile"
)

// Closure item kinds of the protected controls (SR3). The launcher adds the
// items to the closure.
const (
	ItemProtectPlugin = "protect-plugin"
	ItemProtectMCP    = "protect-mcp"
)

// ReviewOptions tunes Verdict.Review.
type ReviewOptions struct {
	// GOOS selects the MCP commands that "this machine" runs. Empty means the
	// OS of this process.
	GOOS string
	// Width is the number of columns of the terminal, or 0 when it is not
	// known.
	Width int
	// Full shows every text without a limit, and every item that the user
	// trusts already through another profile.
	Full bool
	// FullCommand is the command that shows the full review ("" when there is
	// none to name).
	FullCommand string
	// Previous holds profiles resolved from the commits that the user trusted.
	// The review uses a value of them only when its digest is the one that the
	// trust record holds, so a wrong candidate can never appear as the old
	// value.
	Previous []*profile.Resolved
	// OldText returns a text by its digest, for example from the cache. The
	// review checks the digest.
	OldText func(digest string) ([]byte, bool)
}

// Describe writes the review of the verdict with the default options.
func (v Verdict) Describe(w io.Writer) { v.Review(w, ReviewOptions{}) }

// Review writes what a person needs to judge the verdict: a short summary with
// the programs first, then the details with the text of each prompt and
// instructions file. It prints the in-memory content that Hash covers, never
// secret values, and never cuts a text without saying so. All text from a
// source is untrusted: it is sanitized, and file text is quoted line by line.
func (v Verdict) Review(w io.Writer, o ReviewOptions) {
	r := newReview(v, w, o)
	r.header()
	if v.State == Trusted {
		return
	}
	r.trustedParents()
	if len(r.shown) == 0 {
		return
	}
	r.summary()
	r.details()
	if r.cut {
		r.p("")
		r.item("", "Some text above is cut. Read the rest before you answer.")
	}
}

func newReview(v Verdict, w io.Writer, o ReviewOptions) *review {
	if o.GOOS == "" {
		o.GOOS = runtime.GOOS
	}
	r := &review{w: w, o: o, v: v}
	for _, c := range v.Changes {
		if c.TrustedAs != "" && !o.Full {
			r.inherited = append(r.inherited, c)
			continue
		}
		r.shown = append(r.shown, c)
	}
	return r
}

// maxRecapRows is how many rows the recap uses at most for the programs.
const maxRecapRows = 3

// Recap writes a few lines for the place directly before the question, because
// a long review moves its summary off the screen. It names each program that
// runs on this machine, or only their number when they do not fit, and then
// says that the review above lists them.
func (v Verdict) Recap(w io.Writer, o ReviewOptions) {
	r := newReview(v, w, o)
	if v.State == Trusted || len(r.shown) == 0 {
		return
	}
	run, connect := r.servers()
	r.p("")
	r.p("In short:")
	var programs bytes.Buffer
	list := *r
	list.w = &programs
	removed, known := 0, true
	for _, c := range run {
		if c.Kind == Removed {
			removed++
			continue
		}
		now, _ := r.server(c)
		if now == nil {
			known = false
			continue
		}
		state := ""
		if !r.fresh() {
			state = " (" + string(c.Kind) + ")"
		}
		list.item("  Runs "+clean(c.Item.Name)+state+": ", serverHere(now, r.o.GOOS))
	}
	counts := ""
	if len(run) == 0 || !known || bytes.Count(programs.Bytes(), []byte("\n")) > maxRecapRows {
		listed := ""
		if len(run) > 0 {
			listed = " (listed above)"
		}
		r.item("  ", "Programs that run on this machine: "+r.count(run)+listed)
	} else {
		_, _ = w.Write(programs.Bytes())
		if removed > 0 {
			counts = fmt.Sprintf("Programs removed: %d. ", removed)
		}
	}
	if len(connect) > 0 {
		counts += "Remote MCP servers: " + r.count(connect) + ". "
	}
	set, read := r.environmentNames()
	env := map[string]bool{}
	for _, n := range append(set, read...) {
		env[n] = true
	}
	variables := fmt.Sprint(len(env))
	if len(env) == 0 {
		variables = r.count(nil)
	} else if !r.fresh() {
		variables += " changed"
	}
	r.item("  ", counts+"Plugins: "+r.count(r.byKind(profile.ItemPlugin))+". Texts for the model: "+r.count(r.textChanges())+
		". Environment variables: "+variables+".")
	if m := r.modelText(); m != "" {
		r.item("  ", m)
	}
}

// modelText names the model and effort that the profile sets, or for an update
// the ones that changed.
func (r *review) modelText() string {
	var out []string
	add := func(label, value string) {
		if text := label + ": " + value; value != "" && !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	if r.fresh() {
		if r.v.now != nil {
			add("Model", clean(r.v.now.Merged.Session.Model))
			add("Effort", clean(r.v.now.Merged.Session.Effort))
		}
		return strings.Join(out, ". ")
	}
	for _, c := range r.byKind(profile.ItemProfileControls, profile.ItemProfile) {
		for _, f := range r.fields(c) {
			if v, ok := strings.CutPrefix(f, "session.model: "); ok {
				add("Model", clean(v))
			}
			if v, ok := strings.CutPrefix(f, "session.effort: "); ok {
				add("Effort", clean(v))
			}
		}
	}
	return strings.Join(out, ". ")
}

type review struct {
	w                io.Writer
	o                ReviewOptions
	v                Verdict
	shown, inherited []Change
	cut              bool
	quoted           bool
}

func (r *review) p(format string, a ...any) { _, _ = fmt.Fprintf(r.w, format+"\n", a...) }

func (r *review) item(first, text string) { WriteItem(r.w, r.o.Width, first, text) }

// fresh is true when there is no trust record to compare with.
func (r *review) fresh() bool { return r.v.State == New || r.v.State == ProjectUntrusted }

func (r *review) header() {
	v := r.v
	name := clean(v.Profile)
	moved := false
	switch v.State {
	case Trusted:
		r.item("", fmt.Sprintf("Profile %q is trusted.", name))
	case New:
		r.item("", fmt.Sprintf("Profile %q has not been trusted yet.", name))
	case Changed:
		r.item("", fmt.Sprintf("Profile %q changed since you last trusted it.", name))
	case TagMoved:
		moved = true
		to, from := clean(short(v.NewCommit)), clean(short(v.OldCommit))
		if b, ok := strings.CutPrefix(v.Ref, config.BranchRefPrefix); ok && v.AcceptedFor != "" {
			r.item("", fmt.Sprintf("Profile %q: profile %q trusted commit %s of the branch %q (you trusted %s).", name, clean(v.AcceptedFor), to, clean(b), from))
		} else if ok {
			r.item("", fmt.Sprintf("Profile %q: the branch %q now points to commit %s (you trusted %s).", name, clean(b), to, from))
		} else {
			r.item("", fmt.Sprintf("Profile %q: the ref %q now points to commit %s (you trusted %s).", name, clean(v.Ref), to, from))
		}
	case ProjectUntrusted:
		r.item("", fmt.Sprintf("Profile %q comes from a project folder that has not been trusted.", name))
	}
	if moved {
		r.item("Source: ", clean(v.MovedSource))
		r.p("Treat this as an untrusted update.")
	}
	if v.Problem != "" {
		r.item("Problem: ", clean(v.Problem))
	}
}

// trustedParents says which part of the closure the user trusts already.
func (r *review) trustedParents() {
	if len(r.v.TrustedAs) == 0 {
		return
	}
	parents := make([]string, len(r.v.TrustedAs))
	for i, n := range r.v.TrustedAs {
		parents[i] = clean(n)
	}
	what := "profile"
	if len(parents) > 1 {
		what = "profiles"
	}
	at := "with the same content"
	if r.v.now != nil {
		for _, f := range r.v.now.Chain {
			if f.Name == r.v.TrustedAs[0] && f.Source.Commit() != "" {
				at = "at this commit (" + clean(short(f.Source.Commit())) + ")"
			}
		}
	}
	r.item("", fmt.Sprintf("You already trust %s %s %s.", what, strings.Join(parents, ", "), at))
	if len(r.inherited) == 0 {
		return
	}
	n := map[string][]string{}
	for _, c := range r.inherited {
		if !isHeader(c) {
			n[c.Item.Kind] = append(n[c.Item.Kind], c.name())
		}
	}
	var parts []string
	for _, k := range []struct{ kind, one, many string }{
		{profile.ItemRegistry, "MCP server", "MCP servers"},
		{profile.ItemPlugin, "plugin", "plugins"},
		{profile.ItemPrompt, "system prompt", "system prompts"},
		{profile.ItemInstruction, "instructions file", "instructions files"},
	} {
		if l := n[k.kind]; len(l) > 0 {
			parts = append(parts, plural(len(l), k.one, k.many)+" ("+strings.Join(l, ", ")+")")
		}
	}
	text := "This review shows only what is new."
	if len(parts) > 0 {
		text += " Not shown, because you trust it already: " + strings.Join(parts, ", ") + "."
	}
	r.item("", text)
	if r.o.FullCommand != "" {
		r.item("", "To see everything, run: "+clean(r.o.FullCommand))
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func (r *review) byKind(kinds ...string) []Change {
	var out []Change
	for _, k := range kinds {
		for _, c := range r.shown {
			if c.Item.Kind == k {
				out = append(out, c)
			}
		}
	}
	return out
}

// count formats the size of a list: a number for a first review, and the
// number per kind of change for an update.
func (r *review) count(cs []Change) string {
	if len(cs) == 0 {
		if r.fresh() && len(r.inherited) > 0 {
			return "no new ones"
		}
		if r.fresh() {
			return "none"
		}
		return "no change"
	}
	if r.fresh() {
		return fmt.Sprint(len(cs))
	}
	n := map[ChangeKind]int{}
	for _, c := range cs {
		n[c.Kind]++
	}
	var parts []string
	for _, k := range []ChangeKind{Added, Altered, Removed} {
		if n[k] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n[k], k))
		}
	}
	return strings.Join(parts, ", ")
}

func (r *review) summary() {
	r.p("")
	switch {
	case !r.fresh():
		r.p("Summary of the changes:")
	case len(r.inherited) > 0:
		r.p("Summary of what is new:")
	default:
		r.p("Summary:")
	}
	r.programs()
	r.plugins()
	r.texts()
	r.environment()
	r.settings()
}

// server returns the new definition of a registry change (or the old one of a
// removal) and the old definition, when they are known.
func (r *review) server(c Change) (now, old *profile.MCPServer) {
	if r.v.now != nil && c.Kind != Removed {
		if m, ok := r.v.now.MCP[c.Item.Name]; ok {
			now = &m
		}
	}
	if c.Kind != Added {
		for _, p := range r.o.Previous {
			if m, ok := p.MCP[c.Item.Name]; ok && m.Digest() == c.Old {
				old = &m
				break
			}
		}
	}
	return now, old
}

// runsHere reports whether the server starts a program on this machine.
func runsHere(m *profile.MCPServer) bool {
	return m == nil || m.Type == profile.MCPStdio || m.Type == "" || m.Command != ""
}

// serverHere is the command that the server runs on goos, or its address.
func serverHere(m *profile.MCPServer, goos string) string {
	if !runsHere(m) {
		return "connects to " + redactURL(m.URL)
	}
	e := m.ForOS(goos)
	return commandLine(e.Command, e.Args)
}

const noOldServer = "not available. The lockfile does not store it, and the trusted version is not in the cache"

// servers splits the MCP server changes: those that run a program on this
// machine, and those that connect to an address.
func (r *review) servers() (run, connect []Change) {
	for _, c := range r.byKind(profile.ItemRegistry) {
		now, old := r.server(c)
		if now == nil {
			now = old
		}
		if runsHere(now) {
			run = append(run, c)
		} else {
			connect = append(connect, c)
		}
	}
	return run, connect
}

func (r *review) programs() {
	run, connect := r.servers()
	r.item("  ", "Programs that run on this machine: "+r.count(run))
	for _, c := range run {
		r.serverSummary(c)
	}
	if len(connect) > 0 {
		r.item("  ", "Remote MCP servers that the session connects to: "+r.count(connect))
		for _, c := range connect {
			r.serverSummary(c)
		}
	}
}

// sameHere reports whether two definitions do the same on goos. It compares
// every field, not the shown text: a server that reads another variable gets
// another secret.
func sameHere(a, b *profile.MCPServer, goos string) bool {
	norm := func(m *profile.MCPServer) profile.MCPServer {
		e := m.ForOS(goos)
		e.EnvRefs = sortedRefs(m)
		return e
	}
	x, y := norm(a), norm(b)
	return x.Type == y.Type && x.Command == y.Command && x.URL == y.URL &&
		slices.Equal(x.Args, y.Args) && slices.Equal(x.EnvRefs, y.EnvRefs)
}

func sortedRefs(m *profile.MCPServer) []string {
	n := slices.Clone(m.EnvRefs)
	sort.Strings(n)
	return slices.Compact(n)
}

// newRefs returns the variables that now reads and old does not. An unknown
// old definition counts as one that reads none.
func newRefs(now, old *profile.MCPServer) []string {
	if now == nil {
		return nil
	}
	return slices.DeleteFunc(sortedRefs(now), func(n string) bool { return old != nil && slices.Contains(old.EnvRefs, n) })
}

func (r *review) serverSummary(c Change) {
	name := clean(c.Item.Name)
	now, old := r.server(c)
	text := func(m *profile.MCPServer) string { return clean(serverHere(m, r.o.GOOS)) }
	switch {
	case c.Kind == Removed && old != nil:
		r.item("    "+name+" (removed): ", text(old))
	case c.Kind == Removed:
		r.item("    ", name+" (removed)")
	case now == nil:
		r.item("    ", name+": the command is not known")
	case c.Kind == Added && r.fresh():
		r.item("    "+name+": ", text(now))
	case c.Kind == Added:
		r.item("    "+name+" (added): ", text(now))
	case old != nil && sameHere(old, now, r.o.GOOS):
		r.item("    "+name+" (changed, same on this machine): ", text(now))
	case old != nil && text(old) == text(now):
		r.item("    "+name+" (changed): ", text(now))
		if refs := newRefs(now, old); len(refs) > 0 {
			r.item("      ", "now also reads environment variables: "+clean(strings.Join(refs, ", ")))
		} else {
			r.item("      ", "the command or address looks the same, but the definition is not (see the details)")
		}
	default:
		r.item("    ", name+" (changed)")
		if old != nil {
			r.item("      was: ", text(old))
		} else {
			r.item("      was: ", noOldServer)
		}
		r.item("      now: ", text(now))
		if refs := newRefs(now, old); len(refs) > 0 {
			what := "now also reads environment variables: "
			if old == nil {
				what = "now reads environment variables: "
			}
			r.item("      ", what+clean(strings.Join(refs, ", ")))
		}
	}
}

func (r *review) plugins() {
	cs := r.byKind(profile.ItemPlugin)
	r.p("  Plugins: %s", r.count(cs))
	if len(cs) == 0 {
		return
	}
	if r.fresh() {
		names := make([]string, len(cs))
		for i, c := range cs {
			names[i] = clean(c.Item.Name)
		}
		r.item("    ", strings.Join(names, ", "))
	} else {
		for _, c := range cs {
			r.item("    ", c.describe())
		}
	}
	if slices.ContainsFunc(cs, func(c Change) bool { return c.Kind != Removed }) {
		r.item("    ", "A plugin can also run programs (hooks, MCP servers). This review does not list them.")
	}
}

// textChanges returns the prompt and instructions changes to show. A removed
// file that is still there at another position is part of the added one.
func (r *review) textChanges() []Change {
	var out []Change
	all := r.byKind(profile.ItemPrompt, profile.ItemInstruction)
	for _, c := range all {
		if isHeader(c) {
			continue
		}
		if c.Kind == Removed && c.Item.Kind == profile.ItemInstruction && slices.ContainsFunc(all, func(o Change) bool {
			return o.Kind == Added && o.Item.Kind == profile.ItemInstruction && instrPath(o.Item.Name) == instrPath(c.Item.Name)
		}) {
			continue
		}
		out = append(out, c)
	}
	return out
}

func isHeader(c Change) bool {
	return c.Item.Kind == profile.ItemInstruction && strings.HasPrefix(c.Item.Name, "00 ")
}

// instrPath is the path of an instructions item, without its position.
func instrPath(name string) string {
	_, p, _ := strings.Cut(name, " ")
	return p
}

func (r *review) texts() {
	cs := r.textChanges()
	if len(cs) == 0 {
		if r.fresh() {
			r.p("  Texts for the model: %s", r.count(nil))
		}
		return
	}
	r.item("  ", "Texts for the model (shown below): "+r.count(cs))
	for _, c := range cs {
		r.item("    ", r.textTitle(c))
	}
}

// textTitle names a prompt or instructions change.
func (r *review) textTitle(c Change) string {
	if c.Kind == Added {
		if old, ok := r.movedFrom(c); ok {
			if old.Digest == c.New {
				return fmt.Sprintf("instructions file %s moved from position %s, same text", c.name(), clean(old.Name[:2]))
			}
			return fmt.Sprintf("instructions file %s changed and moved from position %s", c.name(), clean(old.Name[:2]))
		}
		if r.fresh() {
			what := "system prompt file "
			if c.Item.Kind == profile.ItemInstruction {
				what = "instructions file "
			}
			lines, _ := splitLines(r.newText(c))
			return what + c.name() + " (" + plural(len(lines), "line", "lines") + ")"
		}
	}
	return c.describe()
}

// movedFrom returns the trusted item of an instructions file that now has
// another position.
func (r *review) movedFrom(c Change) (profile.ClosureItem, bool) {
	if c.Item.Kind != profile.ItemInstruction || c.Kind != Added {
		return profile.ClosureItem{}, false
	}
	for _, o := range r.v.Changes {
		if o.Kind == Removed && o.Item.Kind == profile.ItemInstruction && len(o.Item.Name) > 2 && instrPath(o.Item.Name) == instrPath(c.Item.Name) {
			return o.Item, true
		}
	}
	return profile.ClosureItem{}, false
}

// environmentNames returns the variables that the shown profiles set (for an
// update, the ones that changed) and the ones that the shown MCP servers read
// (for an update, only what is new).
func (r *review) environmentNames() (set, read []string) {
	for _, c := range r.byKind(profile.ItemProfileControls) {
		oldEnv, _ := decodeControls(c.oldText)["session.env"].(map[string]any)
		newEnv, _ := decodeControls(c.newText)["session.env"].(map[string]any)
		for n, val := range newEnv {
			if o, had := oldEnv[n]; !had || o != val {
				set = append(set, clean(n))
			}
		}
		for n := range oldEnv {
			if _, has := newEnv[n]; !has {
				set = append(set, clean(n))
			}
		}
	}
	for _, c := range r.byKind(profile.ItemRegistry) {
		now, old := r.server(c)
		for _, n := range newRefs(now, old) {
			read = append(read, clean(n))
		}
	}
	sort.Strings(set)
	sort.Strings(read)
	return slices.Compact(set), slices.Compact(read)
}

func (r *review) environment() {
	set, read := r.environmentNames()
	list := func(names []string) string { return fmt.Sprintf("%d (%s)", len(names), strings.Join(names, ", ")) }
	switch {
	case len(set) == 0 && r.fresh():
		r.item("  ", "Environment variables that the profile sets: "+r.count(nil))
	case len(set) > 0 && r.fresh():
		r.item("  ", "Environment variables that the profile sets: "+list(set))
	case len(set) > 0:
		r.item("  ", "Environment variables of the profile that changed: "+list(set))
	}
	switch {
	case len(read) > 0 && r.fresh():
		r.item("  ", "Environment variables that MCP servers read: "+list(read))
	case len(read) > 0:
		r.item("  ", "Environment variables that MCP servers now read: "+list(read))
	}
}

// settings summarizes the policy-like fields: in plain words for a first
// review, and as the number of changed fields for an update.
func (r *review) settings() {
	if !r.fresh() {
		n := 0
		for _, c := range r.byKind(profile.ItemProfileControls, profile.ItemProfile) {
			for _, f := range r.fields(c) {
				if !strings.HasPrefix(f, "environment variable ") {
					n++
				}
			}
		}
		n += len(r.byKind(ItemProtectPlugin, ItemProtectMCP))
		if n > 0 {
			r.item("  ", "Settings and descriptions: "+plural(n, "change", "changes")+" (see the details)")
		}
		return
	}
	if r.v.now == nil {
		return
	}
	lines := settingLines(r.v.now.Merged)
	if len(r.inherited) > 0 {
		lines = nil
		for _, f := range r.v.now.Chain {
			if f.Manifest != nil && slices.ContainsFunc(r.shown, func(c Change) bool {
				return c.Item.Kind == profile.ItemProfileControls && c.Item.Name == f.Name
			}) {
				lines = append(lines, settingLines(*f.Manifest)...)
			}
		}
	}
	if len(lines) == 0 {
		return
	}
	r.p("  Settings of the session:")
	for _, l := range lines {
		r.item("    ", clean(l))
	}
}

// settingLines says in plain words what the policy-like fields of m do.
func settingLines(m profile.Manifest) []string {
	var out []string
	add := func(ok bool, format string, a ...any) {
		if ok {
			out = append(out, fmt.Sprintf(format, a...))
		}
	}
	add(!m.InheritsUserSettings(), "does not load your user settings: permission rules, hooks, plugins, MCP servers")
	add(m.Plugins.Mode == profile.ModeAllowOnly, "turns off each plugin that is not listed or protected")
	add(m.Plugins.Mode == profile.ModeAdditive, "keeps your other plugins on")
	add(len(m.Plugins.Exclude) > 0, "turns off plugins: %s", strings.Join(m.Plugins.Exclude, ", "))
	add(len(m.Skills.Off) > 0, "turns off skills: %s", strings.Join(m.Skills.Off, ", "))
	add(m.MCP.Strict != nil && *m.MCP.Strict, "loads only the MCP servers of the profile")
	add(m.MCP.ClaudeAIConnectors == profile.ConnectorsNone, "turns off the claude.ai connectors")
	add(m.Account != "", "uses the account %s", m.Account)
	add(m.Session.OutputStyle != "", "sets the output style %s, which can change how the model works", NameText(m.Session.OutputStyle))
	add(m.Policy.OnBlocked == profile.OnBlockedFail, "does not start when policy blocks a part of the profile")
	return out
}

// detailRank orders the details: what runs code comes first.
func detailRank(kind string) int {
	order := []string{profile.ItemRegistry, profile.ItemPlugin, profile.ItemPrompt, profile.ItemInstruction, profile.ItemProfileControls, profile.ItemProfile, ItemProtectPlugin, ItemProtectMCP, profile.ItemSource}
	if i := slices.Index(order, kind); i >= 0 {
		return i
	}
	return len(order)
}

func (r *review) details() {
	if r.fresh() {
		r.section("Details:", r.shown)
		return
	}
	var risky, other []Change
	for _, c := range r.shown {
		if c.Risky {
			risky = append(risky, c)
		} else {
			other = append(other, c)
		}
	}
	r.section("Needs your review (these run code or change what the model is told):", risky)
	r.section("Other changes:", other)
}

// section prints the details of cs below title, or nothing when there are none:
// a title without items looks like a fault.
func (r *review) section(title string, cs []Change) {
	w := r.w
	var body bytes.Buffer
	r.w = &body
	r.sectionItems(cs)
	r.w = w
	if body.Len() == 0 {
		return
	}
	r.p("")
	r.item("", title)
	_, _ = w.Write(body.Bytes())
}

func (r *review) sectionItems(cs []Change) {
	cs = slices.Clone(cs)
	sort.SliceStable(cs, func(i, j int) bool { return detailRank(cs[i].Item.Kind) < detailRank(cs[j].Item.Kind) })
	texts := r.textChanges()
	for _, c := range cs {
		switch c.Item.Kind {
		case profile.ItemRegistry:
			r.serverDetail(c)
		case profile.ItemPlugin:
			// The summary of a first review lists every plugin.
			if !r.fresh() {
				r.item("  - ", c.describe())
			}
		case profile.ItemPrompt, profile.ItemInstruction:
			if isHeader(c) {
				if c.Kind != Removed {
					r.item("  - ", "The instructions start with a fixed line of ccshelf: "+clean(strings.TrimSpace(string(r.newText(c)))))
				}
			} else if slices.ContainsFunc(texts, func(t Change) bool { return t.Item == c.Item && t.Kind == c.Kind }) {
				r.textDetail(c)
			}
		case profile.ItemProfileControls, profile.ItemProfile:
			r.profileDetail(c)
		case ItemProtectPlugin, ItemProtectMCP:
			r.protectDetail(c)
		case profile.ItemSource:
			r.sourceDetail(c, cs)
		default:
			r.item("  - ", c.describe())
		}
	}
}

// serverDetail prints what the summary did not: the commands on the other
// systems, the environment variable names, and the old and new values.
func (r *review) serverDetail(c Change) {
	now, old := r.server(c)
	name := clean(c.Item.Name)
	switch {
	case c.Kind == Removed || now == nil:
		r.item("  - ", c.describe())
	case c.Kind == Altered && old == nil:
		r.item("  - ", c.describe())
		r.item("      * ", "the earlier definition is "+noOldServer)
	case c.Kind == Altered:
		r.item("  - ", "MCP server "+name+" changed")
		lines := serverDiff(*old, *now)
		if len(lines) == 0 {
			r.item("      * ", "the definition changed, but no shown value did")
		}
		for _, l := range lines {
			r.item("      "+l[0], clean(l[1]))
		}
	case now.Windows != nil || now.MacOS != nil || now.Linux != nil || len(now.EnvRefs) > 0:
		r.item("  - ", "MCP server "+name)
		for _, l := range serverDiff(profile.MCPServer{Type: now.Type, Command: now.Command, Args: now.Args, URL: now.URL}, *now) {
			r.item("      "+strings.Replace(l[0], " now: ", ": ", 1), clean(l[1]))
		}
	}
}

// serverDiff lists the values that differ as pairs of a label and a value.
func serverDiff(a, b profile.MCPServer) [][2]string {
	var out [][2]string
	pair := func(what, was, now string) {
		if was == now {
			return
		}
		if was != "" {
			out = append(out, [2]string{"* " + what + " was: ", was})
		}
		if now == "" {
			now = "removed"
		}
		out = append(out, [2]string{"* " + what + " now: ", now})
	}
	cmd := func(m profile.MCPServer) string {
		if m.Command == "" {
			return ""
		}
		return commandLine(m.Command, m.Args)
	}
	over := func(o *profile.MCPOverride) string {
		if o == nil {
			return ""
		}
		return commandLine(o.Command, o.Args)
	}
	pair("type", a.Type, b.Type)
	pair("command", cmd(a), cmd(b))
	pair("url", redactURL(a.URL), redactURL(b.URL))
	pair("command on linux", over(a.Linux), over(b.Linux))
	pair("command on macos", over(a.MacOS), over(b.MacOS))
	pair("command on windows", over(a.Windows), over(b.Windows))
	env := func(m profile.MCPServer) string { return strings.Join(sortedRefs(&m), ", ") }
	pair("reads environment variables", env(a), env(b))
	return out
}

// newText is the in-memory text that the closure covers.
func (r *review) newText(c Change) []byte {
	if r.v.now == nil {
		return nil
	}
	if c.Item.Kind == profile.ItemPrompt {
		return r.v.now.Prompt
	}
	return instructionText(r.v.now, c.Item.Name)
}

// instructionText returns the text of an instructions item of p, or nil.
func instructionText(p *profile.Resolved, name string) []byte {
	if strings.HasPrefix(name, "00 ") {
		return []byte(profile.InstructionsHeader(p.Name))
	}
	for i, f := range p.Instructions {
		if fmt.Sprintf("%02d %s", i+1, f.Path) == name {
			return f.Text()
		}
	}
	return nil
}

// oldText finds the text with the trusted digest. It returns nothing when no
// candidate has exactly that digest.
func (r *review) oldText(digest string) ([]byte, bool) {
	ok := func(b []byte) bool { return profile.DigestBytes(b) == digest }
	for _, p := range r.o.Previous {
		if p.Merged.Session.AppendSystemPromptFile != "" && ok(p.Prompt) {
			return p.Prompt, true
		}
		for _, f := range p.Instructions {
			if ok(f.Text()) {
				return f.Text(), true
			}
		}
	}
	if r.o.OldText != nil {
		if b, found := r.o.OldText(digest); found && ok(b) {
			return b, true
		}
	}
	return nil, false
}

// textFile is the path of the file on this machine, or "".
func (r *review) textFile(c Change) string {
	if r.v.now == nil {
		return ""
	}
	if c.Item.Kind == profile.ItemPrompt {
		return r.v.now.PromptFile
	}
	for i, f := range r.v.now.Instructions {
		if fmt.Sprintf("%02d %s", i+1, f.Path) == c.Item.Name {
			return f.File()
		}
	}
	return ""
}

func (r *review) textDetail(c Change) {
	title := r.textTitle(c)
	if c.Kind == Removed || r.v.now == nil {
		r.item("  - ", title)
		return
	}
	oldDigest := ""
	if c.Kind == Altered {
		oldDigest = c.Old
	} else if m, ok := r.movedFrom(c); ok {
		if m.Digest == c.New {
			r.item("  - ", title)
			return
		}
		oldDigest = m.Digest
	}
	if !r.quoted {
		r.quoted = true
		r.item("  ", `File text has "|" at the start of each line.`)
	}
	r.item("  - ", title+":")
	text := r.newText(c)
	if oldDigest != "" {
		if old, ok := r.oldText(oldDigest); ok {
			r.showDiff(c, old, text)
			return
		}
		r.item("      ", "The old text is not available on this machine. This is the new text:")
	}
	r.showText(c, text)
}

func (r *review) limit() int {
	if r.o.Full {
		return 0
	}
	return maxTextRows
}

func (r *review) showText(c Change, text []byte) {
	lines, _ := splitLines(text)
	if len(lines) == 0 {
		r.p("      (the file is empty)")
		return
	}
	q := &quoter{w: r.w, width: lineWidth(r.o.Width), limit: r.limit()}
	for i, l := range lines {
		if !q.line("", l) {
			r.cutNote(c, fmt.Sprintf("CUT HERE: this is not the full text. It has %s, and %d are shown completely.", plural(len(lines), "line", "lines"), i))
			return
		}
	}
}

func (r *review) showDiff(c Change, old, text []byte) {
	a, aClosed := splitLines(old)
	b, bClosed := splitLines(text)
	d := diffTexts(a, b)
	near := nearChange(d)
	total, done := 0, 0
	for _, l := range d {
		if l.kind != ' ' {
			total++
		}
	}
	q := &quoter{w: r.w, width: lineWidth(r.o.Width), limit: r.limit()}
	for i, l := range d {
		if !near[i] {
			continue
		}
		if i == 0 || !near[i-1] {
			if q.limit == 0 || q.rows < q.limit {
				r.p("      from line %d (- old, + new):", l.no)
			}
		}
		if !q.line(string(l.kind)+" ", l.text) {
			r.cutNote(c, fmt.Sprintf("CUT HERE: this is not the full diff. It has %s, and %d are shown completely.", plural(total, "changed line", "changed lines"), done))
			return
		}
		if l.kind != ' ' {
			done++
		}
	}
	if aClosed != bClosed {
		r.item("      ", "The line end at the end of the file changed.")
	}
}

// cutNote says that a text is cut and where all of it is.
func (r *review) cutNote(c Change, text string) {
	r.cut = true
	r.item("      ", text)
	if r.o.FullCommand != "" {
		r.item("      ", "To see all of it, run: "+clean(r.o.FullCommand))
	}
	if f := r.textFile(c); f != "" {
		line := "      Full text: " + quoteText(f)
		if r.o.Width > 0 && columnsIn(line) < r.o.Width {
			r.p("%s", line) // on one line, so that the path can be copied
			return
		}
		r.item("      Full text: ", quoteText(f))
	}
}

// fields returns the field lines of a profile item. It fills in the old values
// from the previous version, and leaves out a line that repeats another item
// of the review (a plugin, an MCP server or a text).
func (r *review) fields(c Change) []string {
	lines := c.Fields
	if c.Kind == Altered && c.oldText == "" {
		if old, ok := r.oldProfileText(c); ok {
			lines = fieldLines(false, true, old, c.newText)
		} else if c.Item.Kind == profile.ItemProfile {
			lines = append([]string{"the earlier values are " + noOldServer + ". They are now:"}, fieldLines(true, false, "", c.newText)...)
		}
	}
	repeated := map[string]bool{}
	for _, o := range r.shown {
		n, how := o.Item.Name, " "+string(o.Kind)
		switch o.Item.Kind {
		case profile.ItemPlugin:
			repeated["plugins.include: "+n+how] = true
		case profile.ItemRegistry:
			repeated["mcp.servers: "+n+how] = true
		case profile.ItemInstruction:
			repeated["instructions.files: "+quoteText(instrPath(n))+how] = true
		}
	}
	var out []string
	for _, l := range lines {
		key, _, _ := strings.Cut(l, ": ")
		if repeated[l] || r.fresh() && (key == "name" || r.listedElsewhere(key, decodeControls(c.newText)[key])) {
			continue
		}
		out = append(out, l)
	}
	return out
}

// listedElsewhere reports whether every element of a controls field is an item
// of its own in this review, so that a first review does not list it twice.
func (r *review) listedElsewhere(key string, value any) bool {
	kind := map[string]string{
		"plugins.include": profile.ItemPlugin, "mcp.servers": profile.ItemRegistry,
		"session.append_system_prompt_file": profile.ItemPrompt, "instructions.files": profile.ItemInstruction,
	}[key]
	if kind == "" {
		return false
	}
	list, ok := value.([]any)
	if !ok {
		list = []any{value}
	}
	for _, e := range list {
		if !slices.ContainsFunc(r.shown, func(c Change) bool {
			name := c.Item.Name
			if kind == profile.ItemInstruction {
				name = instrPath(name)
			}
			return c.Item.Kind == kind && any(name) == e
		}) {
			return false
		}
	}
	return true
}

// oldProfileText finds the canonical JSON of a profile item with the trusted
// digest.
func (r *review) oldProfileText(c Change) (string, bool) {
	encode := profile.IdentityJSON
	if c.Item.Kind == profile.ItemProfileControls {
		encode = profile.ControlsJSON
	}
	for _, p := range r.o.Previous {
		for _, f := range p.Chain {
			if f == nil || f.Manifest == nil || f.Name != c.Item.Name {
				continue
			}
			if b, err := encode(f.Manifest); err == nil && profile.DigestBytes(b) == c.Old {
				return string(b), true
			}
		}
	}
	return "", false
}

func identityText(r *profile.Resolved, name string) string {
	for _, f := range r.Chain {
		if f != nil && f.Manifest != nil && f.Name == name {
			if b, err := profile.IdentityJSON(f.Manifest); err == nil {
				return string(b)
			}
		}
	}
	return ""
}

func (r *review) profileDetail(c Change) {
	fields := r.fields(c)
	title := c.describe()
	if r.fresh() {
		title = "settings of profile " + clean(c.Item.Name)
		if c.Item.Kind == profile.ItemProfile {
			title = "about profile " + clean(c.Item.Name)
		}
	}
	if len(fields) == 0 && (r.fresh() || len(c.Fields) > 0) {
		// Each field is in the review as an item of its own.
		return
	}
	r.item("  - ", title)
	for _, f := range fields {
		r.item("      * ", clean(f))
	}
}

func (r *review) protectDetail(c Change) {
	what := "plugin"
	if c.Item.Kind == ItemProtectMCP {
		what = "MCP server"
	}
	name := c.name()
	if c.Kind == Removed {
		r.item("  - ", fmt.Sprintf("%s %s is no longer protected: a profile can now turn it off", what, name))
		return
	}
	r.item("  - ", fmt.Sprintf("%s %s is protected: no profile can turn it off", what, name))
}

// sourceDetail prints a source. A removed and an added item of one source are
// one move to another commit.
func (r *review) sourceDetail(c Change, all []Change) {
	base := func(n string) (string, string) {
		if i := strings.LastIndexByte(n, '@'); i >= 0 {
			return n[:i], n[i+1:]
		}
		return n, ""
	}
	b, commit := base(c.Item.Name)
	for _, o := range all {
		ob, oc := base(o.Item.Name)
		if o.Item.Kind != profile.ItemSource || ob != b || commit == "" || oc == "" {
			continue
		}
		if c.Kind == Added && o.Kind == Removed {
			r.item("  - ", fmt.Sprintf("source %s: commit %s -> %s", NameText(b), clean(short(oc)), clean(short(commit))))
			return
		}
		if c.Kind == Removed && o.Kind == Added {
			return
		}
	}
	if r.fresh() {
		text := "source " + c.name()
		if names.FullSHA.MatchString(commit) {
			text = "source " + NameText(b) + " at commit " + commit
		}
		r.item("  - ", text)
		return
	}
	r.item("  - ", c.describe())
}

// name is the name of the item for a line of the review. An instructions item
// has its position before the path.
func (c Change) name() string {
	if pos, path, ok := strings.Cut(c.Item.Name, " "); ok && c.Item.Kind == profile.ItemInstruction {
		return clean(pos) + " " + NameText(path)
	}
	return NameText(c.Item.Name)
}

// describe names a change in one line.
func (c Change) describe() string {
	name := c.name()
	switch c.Item.Kind {
	case profile.ItemRegistry:
		switch c.Kind {
		case Added:
			return fmt.Sprintf("new MCP server %s %s", name, clean(c.Detail))
		case Altered:
			return fmt.Sprintf("MCP server %s changed and now %s", name, clean(c.Detail))
		default:
			return fmt.Sprintf("MCP server %s removed", name)
		}
	case profile.ItemPrompt:
		switch c.Kind {
		case Added:
			return fmt.Sprintf("system prompt file %s added", name)
		case Altered:
			return fmt.Sprintf("prompt text changed (%s)", name)
		default:
			return fmt.Sprintf("system prompt file %s removed", name)
		}
	case profile.ItemInstruction:
		switch c.Kind {
		case Added:
			return fmt.Sprintf("instructions file %s added", name)
		case Altered:
			return fmt.Sprintf("instructions file %s changed", name)
		default:
			return fmt.Sprintf("instructions file %s removed", name)
		}
	case profile.ItemPlugin:
		return fmt.Sprintf("plugin %s %s", name, c.Kind)
	case profile.ItemProfile:
		return fmt.Sprintf("profile %s %s", name, c.Kind)
	case profile.ItemProfileControls:
		s := fmt.Sprintf("profile %s controls %s", name, c.Kind)
		if c.SetsEnv {
			s += " (sets environment variables)"
		}
		return s
	case profile.ItemSource:
		return fmt.Sprintf("source %s %s", name, c.Kind)
	}
	return fmt.Sprintf("%s %s %s", clean(c.Item.Kind), name, c.Kind)
}
