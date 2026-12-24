package trust

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/profile"
	"github.com/yorch/ccshelf/internal/ui"
)

// ExitNeedsTrust is the process exit code for "needs trust" (cli.md).
const ExitNeedsTrust = 4

// State is the outcome of a trust check.
type State int

// States of a Verdict.
const (
	// Trusted means the closure matches an accepted entry, or needs none.
	Trusted State = iota
	// New means no entry exists for the profile and source.
	New
	// Changed means an entry exists but the closure differs from it.
	Changed
	// TagMoved means the same source and ref now resolve to another commit.
	TagMoved
	// ProjectUntrusted means the closure includes a project profile whose
	// repository has not been trusted.
	ProjectUntrusted
)

// String returns a lower-case name for the state.
func (s State) String() string {
	switch s {
	case Trusted:
		return "trusted"
	case New:
		return "new"
	case Changed:
		return "changed"
	case TagMoved:
		return "tag-moved"
	case ProjectUntrusted:
		return "project-untrusted"
	}
	return fmt.Sprintf("state(%d)", int(s))
}

// ChangeKind says how a closure item differs from the accepted one.
type ChangeKind string

// Change kinds.
const (
	Added   ChangeKind = "added"
	Removed ChangeKind = "removed"
	Altered ChangeKind = "changed"
)

// Change is one difference between the accepted closure and the current one.
type Change struct {
	Kind ChangeKind
	// Item is the new item, or the old one for a removal.
	Item profile.ClosureItem
	// Old and New are the item digests (empty on the missing side).
	Old, New string
	// Risky is true for registry entries, prompts, plugin includes and
	// profiles that set environment names.
	Risky bool
	// Detail describes a registry entry: what it runs or connects to, shown
	// in full, with each word quoted that is not plain. Registry arguments are code, not secrets. Secrets reach a
	// server only through env_refs, which list names.
	Detail string
	// Fields lists, for a profile-controls item, each field that differs
	// (environment variables added or removed, plugin includes and excludes,
	// inherit_user_settings, account, ...), one plain-words line each.
	Fields []string
	// TrustedAs names the profile whose current trust record holds exactly this
	// item (same content). It is set only for a personal profile that has no
	// record yet and extends a trusted shared profile (see Verdict.TrustedAs).
	TrustedAs string
	// SetsEnv is true when the profile controls set environment variables.
	SetsEnv bool
	// oldText and newText are the canonical JSON of a profile or
	// profile-controls item. oldText is "" when it is not known.
	oldText, newText string
}

// Verdict is the result of Check.
type Verdict struct {
	State State
	// Profile is the requested profile name.
	Profile string
	// Changes lists every difference, sorted risky first.
	Changes []Change
	// Risky is true when any change is risky, or when nothing was accepted
	// before and the closure contains risky items.
	Risky bool
	// Hash is the closure hash this verdict describes: what a person reviews
	// is what Accept must be given. It is empty only when the closure is
	// inconsistent (Problem is set) or r was nil.
	Hash string
	// Ref, OldCommit and NewCommit are set for TagMoved. MovedSource names
	// the source whose ref moved.
	Ref, OldCommit, NewCommit, MovedSource string
	// AcceptedFor is set by a caller that offers NewCommit because the
	// lockfile holds it for this other profile. No head was read then, so
	// Describe does not say that the branch moved.
	AcceptedFor string
	// TrustedAs lists the shared profiles that this personal profile extends
	// and that the user trusts already, at the same commit and content.
	TrustedAs []string
	// Accepted is the trust record that Changes compares with. It is nil when
	// there is none.
	Accepted *Entry
	// now is the resolved profile that Hash covers. The review shows its
	// in-memory content and never reads a file again.
	now *profile.Resolved
	// Problem explains an inconsistent closure (never trusted).
	Problem string
}

type identity struct {
	needsEntry bool
	project    bool
	// source, ref and commit are those of the most specific shared source.
	source  string
	ref     string
	commit  string
	sources []SourceRecord // every shared source, most specific first
}

// locator is implemented by sources whose identity has a part that does not
// change with the commit (gitsource, pluginsource).
type locator interface {
	Locator() string
	Ref() string
}

// identify decides whether r needs a lockfile entry and under which key. Any
// non-personal source in the chain needs one (a personal profile that extends
// a shared one inherits its code), keyed by the most specific such source.
// The ref and commit of every shared source are recorded, not only of the
// key source, so a tag that moved in an inherited source is noticed as well.
func identify(r *profile.Resolved) identity {
	var id identity
	seen := map[string]bool{}
	for i := len(r.Chain) - 1; i >= 0; i-- {
		src := r.Chain[i].Source
		if src.Kind() == profile.KindPersonal {
			continue
		}
		if src.Kind() == profile.KindProject {
			id.project = true
		}
		rec := recordOf(src)
		if seen[rec.Source] {
			continue
		}
		seen[rec.Source] = true
		if !id.needsEntry {
			id.needsEntry = true
			id.source, id.ref, id.commit = rec.Source, rec.Ref, rec.Commit
		}
		id.sources = append(id.sources, rec)
	}
	return id
}

// recordOf returns the lockfile identity and pin of a shared source.
func recordOf(src profile.Source) SourceRecord {
	rec := SourceRecord{Commit: src.Commit()}
	if l, ok := src.(locator); ok {
		rec.Source, rec.Ref = l.Locator(), l.Ref()
		return rec
	}
	rec.Source = profile.PortableSourceID(src)
	if src.Kind() == profile.KindProject {
		rec.Source = projectSource(src)
	}
	return rec
}

// markTrustedParents finds the shared profiles that the personal profile r
// extends and that have a trust record for the content and commit in use. It
// marks each change whose item is in such a record. Only equal items (kind,
// name, digest and risk) count, so everything that is marked was reviewed
// before, byte for byte. It changes no trust decision.
func (s *Store) markTrustedParents(v *Verdict, r *profile.Resolved) {
	if r.Kind != profile.KindPersonal {
		return
	}
	now := map[profile.ClosureItem]bool{}
	for _, it := range r.Closure.Items {
		now[it] = true
	}
	covered := map[profile.ClosureItem]string{}
	s.mu.Lock()
	for i := len(r.Chain) - 1; i >= 0; i-- {
		f := r.Chain[i]
		if f.Source.Kind() == profile.KindPersonal || f.Source.Kind() == profile.KindProject {
			continue
		}
		e := s.find(f.Name, recordOf(f.Source).Source)
		if e == nil || !sameProfiles(e, now) {
			continue
		}
		adds := false
		for _, it := range e.Items {
			if now[it] && covered[it] == "" {
				covered[it] = f.Name
				adds = adds || it.Kind == profile.ItemProfileControls
			}
		}
		if adds {
			v.TrustedAs = append(v.TrustedAs, f.Name)
		}
	}
	s.mu.Unlock()
	for i := range v.Changes {
		v.Changes[i].TrustedAs = covered[v.Changes[i].Item]
	}
}

// sameProfiles reports whether every profile and source (with its commit) of
// the record is in use now, unchanged.
func sameProfiles(e *Entry, now map[profile.ClosureItem]bool) bool {
	for _, it := range e.Items {
		switch it.Kind {
		case profile.ItemProfile, profile.ItemProfileControls, profile.ItemSource:
			if !now[it] {
				return false
			}
		}
	}
	return true
}

// legacyProjectSource was the lockfile source of every project profile before
// projectSource. Such an entry does not say which repository it was accepted
// for, so it never matches: the profile needs trust once more.
const legacyProjectSource = "dir:project"

// projectSource returns the lockfile source of a project source: the portable
// id and a short hash of the real path of its folder. Two repositories can
// have a project profile of the same name, and each needs its own entry. The
// path is not part of the closure hash, which stays the same on every machine.
func projectSource(src profile.Source) string {
	dir := src.ID() // unique per folder, for a source without a usable root
	if root := src.Root(); root != "" {
		if real, err := realRoot(root); err == nil {
			dir = real
		}
	}
	return legacyProjectSource + ":" + profile.DigestBytes([]byte(dir))[:16]
}

// movedSource returns the first source (most specific first) that kept its
// ref but now resolves to another commit.
func movedSource(old *Entry, now []SourceRecord) (was, is SourceRecord, ok bool) {
	recorded := old.Sources
	if len(recorded) == 0 {
		recorded = []SourceRecord{{Source: old.Source, Ref: old.Ref, Commit: old.Commit}}
	}
	for _, cur := range now {
		for _, prev := range recorded {
			if prev.Source == cur.Source && prev.Ref != "" && prev.Ref == cur.Ref &&
				prev.Commit != "" && cur.Commit != "" && prev.Commit != cur.Commit {
				return prev, cur, true
			}
		}
	}
	return SourceRecord{}, SourceRecord{}, false
}

// closureHash returns the hash of r's items. It fails when r.Closure.Hash does
// not match them, or when a text or an MCP server of r is not the one that its
// item covers: the review shows that content, so the hash must cover it.
func closureHash(r *profile.Resolved) (string, error) {
	h := profile.HashItems(r.Closure.Items)
	if h != r.Closure.Hash {
		return "", ErrInconsistentClosure
	}
	for _, it := range r.Closure.Items {
		content := it.Digest
		switch it.Kind {
		case profile.ItemPrompt:
			content = profile.DigestBytes(r.Prompt)
		case profile.ItemRegistry:
			content = r.MCP[it.Name].Digest()
		case profile.ItemInstruction:
			content = profile.DigestBytes(instructionText(r, it.Name))
		}
		if content != it.Digest {
			return "", ErrInconsistentClosure
		}
	}
	return h, nil
}

// Check compares the closure of r with the lockfile. It hashes r.Closure as
// given and never re-reads files. Callers must generate the settings and
// prompts they run from the same Resolved value they checked (SR2), and must
// not modify it between Check and use. Personal-only closures are always
// Trusted. A closure that includes a project profile is ProjectUntrusted
// here. Use CheckWithProject once the repository has been trusted.
func (s *Store) Check(r *profile.Resolved) Verdict { return s.CheckWithProject(r, false) }

// CheckWithProject is Check for callers that know whether the project folder
// is trusted (see ProjectStore and ProjectAllowed). Project trust never
// replaces the lockfile. A trusted project profile still needs an entry.
func (s *Store) CheckWithProject(r *profile.Resolved, projectTrusted bool) Verdict {
	if r == nil {
		return Verdict{State: New, Problem: "no resolved profile"}
	}
	v := Verdict{Profile: r.Name}
	hash, err := closureHash(r)
	if err != nil {
		return Verdict{State: Changed, Profile: r.Name, Risky: true, Problem: err.Error()}
	}
	v.Hash, v.now = hash, r
	id := identify(r)
	if !id.needsEntry {
		v.State = Trusted
		return v
	}
	if id.project && !projectTrusted {
		v.State = ProjectUntrusted
		v.Changes = diff(nil, nil, r)
		v.Risky = anyRisky(v.Changes)
		return v
	}
	s.mu.Lock()
	var old *Entry
	if e := s.find(r.Name, id.source); e != nil {
		c := *e
		old = &c
	}
	s.mu.Unlock()
	if old == nil {
		v.State = New
		v.Changes = diff(nil, nil, r)
		v.Risky = anyRisky(v.Changes)
		s.markTrustedParents(&v, r)
		return v
	}
	v.Accepted = old
	v.Changes = diff(old.Items, old.Controls, r)
	v.Risky = anyRisky(v.Changes)
	if was, is, moved := movedSource(old, id.sources); moved {
		v.State = TagMoved
		v.MovedSource, v.Ref, v.OldCommit, v.NewCommit = is.Source, is.Ref, was.Commit, is.Commit
		v.Risky = true
		return v
	}
	if old.ClosureHash == hash {
		v.State = Trusted
		v.Changes = nil
		v.Risky = false
		return v
	}
	v.State = Changed
	return v
}

func anyRisky(c []Change) bool {
	for _, x := range c {
		if x.Risky {
			return true
		}
	}
	return false
}

type itemKey struct{ kind, name string }

// diff compares stored items (and the stored controls texts) with the
// closure of r.
func diff(old []profile.ClosureItem, oldControls map[string]string, r *profile.Resolved) []Change {
	oldM := map[itemKey]profile.ClosureItem{}
	for _, it := range old {
		oldM[itemKey{it.Kind, it.Name}] = it
	}
	newControls := map[string]string{}
	for _, f := range r.Chain {
		if f != nil && f.Manifest != nil {
			if b, err := profile.ControlsJSON(f.Manifest); err == nil {
				newControls[f.Name] = string(b)
			}
		}
	}
	fresh := len(old) == 0
	var out []Change
	seen := map[itemKey]bool{}
	for _, it := range r.Closure.Items {
		k := itemKey{it.Kind, it.Name}
		seen[k] = true
		o, had := oldM[k]
		if had && o.Digest == it.Digest && o.Risky == it.Risky {
			continue
		}
		c := Change{Kind: Altered, Item: it, Old: o.Digest, New: it.Digest, Risky: it.Risky || o.Risky}
		if !had {
			c.Kind = Added
			c.Risky = it.Risky
		}
		switch it.Kind {
		case profile.ItemRegistry:
			if m, ok := r.MCP[it.Name]; ok {
				c.Detail = describeServer(m)
			}
		case profile.ItemProfileControls:
			oldText := ""
			if had {
				oldText = oldControls[it.Name]
			}
			c.oldText, c.newText = oldText, newControls[it.Name]
			c.Fields = fieldLines(fresh, had, c.oldText, c.newText)
			c.SetsEnv = setsEnv(c.newText)
		case profile.ItemProfile:
			c.newText = identityText(r, it.Name)
			if !had {
				c.Fields = fieldLines(fresh, false, "", c.newText)
			}
		}
		out = append(out, c)
	}
	for _, it := range old {
		if !seen[itemKey{it.Kind, it.Name}] {
			out = append(out, Change{Kind: Removed, Item: it, Old: it.Digest, Risky: it.Risky})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Risky != out[j].Risky {
			return out[i].Risky
		}
		a, b := out[i].Item, out[j].Item
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Name < b.Name
	})
	return out
}

func decodeControls(text string) map[string]any {
	m := map[string]any{}
	if text == "" {
		return m
	}
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		return map[string]any{}
	}
	return m
}

func setsEnv(text string) bool {
	env, _ := decodeControls(text)["session.env"].(map[string]any)
	return len(env) > 0
}

// isEmptyValue reports whether a decoded controls value says "nothing set".
func isEmptyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// valueText formats one decoded controls value for a person.
func valueText(v any) string {
	switch x := v.(type) {
	case nil:
		return "unset"
	case string:
		if x == "" {
			return "unset"
		}
		return quoteText(x)
	case bool:
		return fmt.Sprint(x)
	case []any:
		if len(x) == 0 {
			return "none"
		}
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = valueText(e)
		}
		return strings.Join(parts, ", ")
	}
	return fmt.Sprint(v)
}

func stringSet(v any) (set map[string]bool, order []string) {
	set = map[string]bool{}
	list, _ := v.([]any)
	for _, e := range list {
		str := valueText(e)
		if !set[str] {
			order = append(order, str)
		}
		set[str] = true
	}
	return set, order
}

// fieldLines explains how the canonical JSON of a profile item differs: one
// line per field. With fresh there is no trust record at all, so the lines
// give the values and do not call each one "added".
// hadOld says whether an earlier version exists; when it does but its text was
// not recorded (an older lockfile) the line says so instead of guessing.
func fieldLines(fresh, hadOld bool, oldText, newText string) []string {
	var lines []string
	if hadOld && oldText == "" {
		lines = append(lines, "what changed is unknown: the earlier version of these settings was not recorded. They are now:")
		hadOld = false
	}
	oldC, newC := decodeControls(oldText), decodeControls(newText)
	keys := map[string]bool{}
	for k := range oldC {
		keys[k] = true
	}
	for k := range newC {
		keys[k] = true
	}
	names := make([]string, 0, len(keys))
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		ov, nv := oldC[k], newC[k]
		if isEmptyValue(ov) && isEmptyValue(nv) || reflect.DeepEqual(ov, nv) {
			continue
		}
		if nvm, ok := nv.(map[string]any); ok {
			for _, l := range envLines(ov, nvm) {
				if fresh {
					l = strings.TrimSuffix(l, " added")
				}
				lines = append(lines, l)
			}
			continue
		}
		if ovm, ok := ov.(map[string]any); ok {
			lines = append(lines, envLines(ovm, map[string]any{})...)
			continue
		}
		_, isList := nv.([]any)
		if _, oldList := ov.([]any); isList || oldList {
			if fresh {
				lines = append(lines, fmt.Sprintf("%s: %s", k, valueText(nv)))
				continue
			}
			lines = append(lines, listLines(k, ov, nv)...)
			continue
		}
		if !hadOld {
			lines = append(lines, fmt.Sprintf("%s: %s", k, valueText(nv)))
		} else {
			lines = append(lines, fmt.Sprintf("%s: %s -> %s", k, valueText(ov), valueText(nv)))
		}
	}
	return lines
}

func envLines(ov any, nv map[string]any) []string {
	oldEnv, _ := ov.(map[string]any)
	var names []string
	seen := map[string]bool{}
	for k := range nv {
		names = append(names, k)
		seen[k] = true
	}
	for k := range oldEnv {
		if !seen[k] {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	var lines []string
	for _, n := range names {
		o, had := oldEnv[n]
		nw, has := nv[n]
		switch {
		case has && !had:
			lines = append(lines, fmt.Sprintf("environment variable %s added", envShown(n, nw)))
		case had && !has:
			lines = append(lines, fmt.Sprintf("environment variable %s removed", n))
		case !reflect.DeepEqual(o, nw):
			if isRefName(n) || secretLike(n) {
				lines = append(lines, fmt.Sprintf("environment variable %s changed (the value changed and is not shown)", n))
			} else {
				lines = append(lines, fmt.Sprintf("environment variable %s changed (was %s, now %s)", n, valueText(o), valueText(nw)))
			}
		}
	}
	return lines
}

// envShown formats a new environment variable: the name alone for a *_REF
// (a reference to a secret store), NAME=<redacted> for a secret-looking name,
// otherwise NAME=value.
func envShown(name string, v any) string {
	switch {
	case isRefName(name):
		return name
	case secretLike(name):
		return name + "=<redacted>"
	}
	return name + "=" + valueText(v)
}

func listLines(key string, ov, nv any) []string {
	oldSet, oldOrder := stringSet(ov)
	newSet, newOrder := stringSet(nv)
	var lines []string
	for _, e := range newOrder {
		if !oldSet[e] {
			lines = append(lines, fmt.Sprintf("%s: %s added", key, e))
		}
	}
	for _, e := range oldOrder {
		if !newSet[e] {
			lines = append(lines, fmt.Sprintf("%s: %s removed", key, e))
		}
	}
	if len(lines) == 0 && !reflect.DeepEqual(ov, nv) {
		lines = append(lines, fmt.Sprintf("%s: order changed (now %s)", key, valueText(nv)))
	}
	return lines
}

// describeServer says what a registry entry runs or connects to, in full:
// arguments and URLs are what a person must review, and secrets never appear
// in a registry (they reach a server through env_refs, which list names).
// Words that are not plain are quoted, so an argument cannot look like two
// arguments or like the text that this function adds.
// Environment variable values are never known here.
func describeServer(m profile.MCPServer) string {
	var b strings.Builder
	if m.Type == profile.MCPStdio || m.Type == "" || m.Command != "" {
		b.WriteString("runs: ")
		b.WriteString(commandLine(m.Command, m.Args))
	} else {
		b.WriteString("connects to: ")
		b.WriteString(redactURL(m.URL))
	}
	for _, o := range []struct {
		os string
		ov *profile.MCPOverride
	}{{"windows", m.Windows}, {"macos", m.MacOS}, {"linux", m.Linux}} {
		if o.ov != nil {
			b.WriteString("; on " + o.os + " runs: " + commandLine(o.ov.Command, o.ov.Args))
		}
	}
	if len(m.EnvRefs) > 0 {
		b.WriteString("; reads environment variable names: " + strings.Join(m.EnvRefs, ", "))
	}
	return b.String()
}

// commandLine joins a command and its arguments, each quoted as one POSIX
// shell word on every OS. A word with a control or invisible character has no
// such form and is written as a Go string, which shows the character escaped.
func commandLine(command string, args []string) string {
	words := make([]string, 0, len(args)+1)
	for _, w := range append([]string{command}, args...) {
		q, err := ui.QuotePOSIX(w)
		if err != nil {
			q = strconv.QuoteToASCII(w)
		}
		words = append(words, q)
	}
	return strings.Join(words, " ")
}

// redactURL keeps the scheme, host and path of a URL and masks credentials,
// the query string and the fragment. Registry validation already rejects
// those parts; this is defense in depth for what is printed.
func redactURL(u string) string {
	tail := ""
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u, tail = u[:i], "?<redacted>"
	}
	if i := strings.Index(u, "://"); i >= 0 {
		rest := u[i+3:]
		host := rest
		if sl := strings.IndexByte(rest, '/'); sl >= 0 {
			host = rest[:sl]
		}
		if at := strings.LastIndexByte(host, '@'); at >= 0 {
			u = u[:i+3] + "<redacted>@" + rest[at+1:]
		}
	}
	return u + tail
}

// secretLike reports whether an environment variable name suggests that its
// value is a secret.
func secretLike(name string) bool {
	l := strings.ToLower(name)
	for _, w := range []string{"token", "secret", "password", "passwd", "key", "credential", "auth", "bearer"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

// isRefName reports whether an environment variable name is a *_REF: its
// value points into a secret store and is never shown.
func isRefName(name string) bool { return strings.HasSuffix(strings.ToUpper(name), "_REF") }

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// NeedsTrustError reports that a profile cannot run until it is trusted. A
// command maps it to exit code 4 (ExitNeedsTrust).
type NeedsTrustError struct {
	Profile string
	Verdict Verdict
}

// Error describes what to do next.
func (e *NeedsTrustError) Error() string {
	switch e.Verdict.State {
	case ProjectUntrusted:
		return fmt.Sprintf("profile %q comes from an untrusted project folder. Review it, then trust the project", clean(e.Profile))
	case TagMoved:
		if b, ok := strings.CutPrefix(e.Verdict.Ref, config.BranchRefPrefix); ok {
			return fmt.Sprintf("profile %q needs trust: branch %q now points to a different commit. Review it with: ccshelf trust %s", clean(e.Profile), clean(b), clean(e.Profile))
		}
		return fmt.Sprintf("profile %q needs trust: ref %q now points to a different commit. Review it with: ccshelf trust %s", clean(e.Profile), clean(e.Verdict.Ref), clean(e.Profile))
	case Changed:
		return fmt.Sprintf("profile %q needs trust: it changed since you accepted it. Review it with: ccshelf trust %s", clean(e.Profile), clean(e.Profile))
	}
	return fmt.Sprintf("profile %q needs trust: review it with: ccshelf trust %s", clean(e.Profile), clean(e.Profile))
}

// ExitCode returns ExitNeedsTrust.
func (e *NeedsTrustError) ExitCode() int { return ExitNeedsTrust }

// Require returns nil only when the closure of r is Trusted, otherwise a
// *NeedsTrustError. Non-interactive callers use it, so they fail closed.
func (s *Store) Require(r *profile.Resolved) error { return s.RequireWithProject(r, false) }

// RequireWithProject is Require for callers that know the project folder is
// trusted.
func (s *Store) RequireWithProject(r *profile.Resolved, projectTrusted bool) error {
	if r == nil {
		return &NeedsTrustError{Verdict: s.CheckWithProject(nil, projectTrusted)}
	}
	v := s.CheckWithProject(r, projectTrusted)
	if v.State == Trusted {
		return nil
	}
	if v.Problem != "" {
		// A programming error or a tampered value, not something a person
		// can review and accept: it is not a "needs trust" outcome.
		return fmt.Errorf("profile %q: %w", clean(r.Name), ErrInconsistentClosure)
	}
	return &NeedsTrustError{Profile: r.Name, Verdict: v}
}

// IsNeedsTrust reports whether err is or wraps a *NeedsTrustError.
func IsNeedsTrust(err error) bool {
	var nt *NeedsTrustError
	return errors.As(err, &nt)
}
