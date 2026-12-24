package site

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

type harnessOut struct {
	Selects  map[string][]string `json:"selects"`
	Count    string              `json:"count"`
	Meta     string              `json:"meta"`
	Clusters []string            `json:"clusters"`
	Headings []string            `json:"headings"`
	Focus    string              `json:"focus"`
	Empty    []string            `json:"empty"`
	Disabled []string            `json:"disabled"`
	Shown    []string            `json:"shown"`
	Q        string              `json:"q"`
	Status   string              `json:"status"`
	Cards    []struct {
		Title    string   `json:"title"`
		Text     string   `json:"text"`
		Commands []string `json:"commands"`
		Links    []string `json:"links"`
	} `json:"cards"`
	Pressed   []string `json:"pressed"`
	Clipboard []string `json:"clipboard"`
	Plugins   struct {
		Headings []string `json:"headings"`
		Anchors  []string `json:"anchors"`
		Count    string   `json:"count"`
	} `json:"plugins"`
}

// runApp executes templates/app.js in node against a fake DOM and returns
// what it rendered. The test is skipped when node is not installed.
func runApp(t *testing.T, catalog map[string]any, hash string, click ...string) harnessOut {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; skipping the JavaScript behavior test")
	}
	in, err := json.Marshal(map[string]any{"catalog": catalog, "hash": hash, "click": click})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, filepath.Join("testdata", "harness.js"), filepath.Join("templates", "app.js"))
	cmd.Stdin = bytes.NewReader(in)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("node: %v\n%s", err, stderr.String())
	}
	var out harnessOut
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("harness output: %v\n%s", err, stdout.String())
	}
	return out
}

func plugin(name string, extra map[string]any) map[string]any {
	p := map[string]any{"name": name, "description": "d " + name, "status": "active", "owner": "@a/b"}
	for k, v := range extra {
		p[k] = v
	}
	return p
}

func TestAppHandlesPrototypeNames(t *testing.T) {
	names := []string{"constructor", "toString", "__proto__", "hasOwnProperty", "valueOf", "plain", "alone"}
	var ps []any
	for _, n := range names {
		ps = append(ps, plugin(n, map[string]any{"tags": []string{n}, "category": n, "owner": "@own/" + n}))
	}
	ps[0].(map[string]any)["overlaps_with"] = []string{"toString", "ghost", "isPrototypeOf"}
	ps[2].(map[string]any)["overlaps_with"] = []string{"hasOwnProperty"}
	ps[5].(map[string]any)["overlaps_with"] = []string{"valueOf", "constructor"}
	cat := map[string]any{"version": 1, "title": "t", "plugins": ps, "profiles": []any{}}

	out := runApp(t, cat, "", "Overlaps")
	want := []string{"__proto__ / hasOwnProperty", "constructor / plain / toString / valueOf"}
	if !reflect.DeepEqual(out.Clusters, want) {
		t.Errorf("clusters = %q, want %q", out.Clusters, want)
	}
	if !reflect.DeepEqual(out.Plugins.Headings, sortedByStatusName(names)) {
		t.Errorf("plugin cards = %q", out.Plugins.Headings)
	}
	for _, k := range []string{"category", "tag"} {
		got := out.Selects[k]
		if len(got) != len(names) {
			t.Errorf("%s options = %q, want all %d names (including __proto__)", k, got, len(names))
		}
	}
	if len(out.Selects["owner"]) != len(names) {
		t.Errorf("owner options = %q", out.Selects["owner"])
	}

	// Filtering by a name that is also an Object.prototype member.
	for _, n := range []string{"__proto__", "constructor", "toString"} {
		o := runApp(t, cat, "tag="+n)
		if o.Plugins.Count != "1 of 7 plugins" || len(o.Plugins.Headings) != 1 || o.Plugins.Headings[0] != n {
			t.Errorf("tag filter %q: %q %q", n, o.Plugins.Count, o.Plugins.Headings)
		}
	}
}

func sortedByStatusName(names []string) []string {
	out := append([]string(nil), names...)
	// All are active: the app sorts by name with plain code unit order.
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestAppSafeHref(t *testing.T) {
	long := "https://a.example/" + strings.Repeat("x", 2040)
	tests := []struct {
		raw  string
		want string // "" means no link
	}{
		{"https://docs.example.com/a?b=c#d", "https://docs.example.com/a?b=c#d"},
		{"http://docs.example.com", "http://docs.example.com/"},
		{"HTTPS://Docs.Example.com/x", "https://docs.example.com/x"},
		{"javascript:alert(1)", ""},
		{"JaVaScRiPt:alert(1)", ""},
		{"data:text/html,x", ""},
		{"ftp://a.example/", ""},
		{"file:///etc/passwd", ""},
		{"//a.example/x", ""},
		{"a.example/x", ""},
		{"https://user@a.example/", ""},
		{"https://user:pw@a.example/", ""},
		{"https://:pw@a.example/", ""},
		{"https://a.example/\x01", ""},
		{"https://a.example/\x00", ""},
		{"https://a.example/ x", ""},
		{" https://a.example/", ""},
		{"https://a.example/\t", ""},
		{"https://a.example/\n", ""},
		{"https://a.example/\u007f", ""},
		{"https://a.example/é", "https://a.example/%C3%A9"},
		{long[:2048], long[:2048]},
		{long[:2049], ""},
		{"", ""},
	}
	var ps []any
	for i, tt := range tests {
		ps = append(ps, plugin("p"+string(rune('a'+i)), map[string]any{"docs": tt.raw}))
	}
	// Every link of every card, in card order (cards are sorted by name).
	out := runApp(t, map[string]any{"version": 1, "plugins": ps}, "")
	var want []string
	for _, tt := range tests {
		if tt.want != "" {
			want = append(want, tt.want)
		}
	}
	if !reflect.DeepEqual(out.Plugins.Anchors, want) {
		t.Errorf("anchors:\n got %q\nwant %q", out.Plugins.Anchors, want)
	}
	// Non-string values are never links.
	out = runApp(t, map[string]any{"version": 1, "plugins": []any{plugin("x", map[string]any{"docs": 5, "homepage": []string{"https://a.example"}, "repository": nil})}}, "")
	if len(out.Plugins.Anchors) != 0 {
		t.Errorf("non-string links rendered: %q", out.Plugins.Anchors)
	}
}

func TestAppRendersWithoutPlugins(t *testing.T) {
	out := runApp(t, map[string]any{"version": 1, "plugins": []any{}}, "")
	if out.Plugins.Count != "0 of 0 plugins" {
		t.Errorf("count = %q", out.Plugins.Count)
	}
}

func overlapCatalog() map[string]any {
	return map[string]any{"version": 1, "plugins": []any{
		plugin("alpha", map[string]any{"tags": []string{"web"}, "overlaps_with": []string{"beta"}}),
		plugin("beta", map[string]any{"status": "deprecated", "superseded_by": "alpha"}),
	}, "profiles": []any{map[string]any{"name": "p1"}}}
}

func TestAppKeepsFocus(t *testing.T) {
	for _, tt := range []struct {
		name  string
		steps []string
		want  string
	}{
		{"view tab", []string{"Overlaps"}, "BUTTON Overlaps"},
		{"second view tab", []string{"Overlaps", "Plugins"}, "BUTTON Plugins"},
		{"overlap chip", []string{"chip:beta"}, "results"},
		{"tag chip", []string{"chip:web"}, "results"},
		{"replacement link", []string{"chip:alpha"}, "results"},
	} {
		if got := runApp(t, overlapCatalog(), "", tt.steps...).Focus; got != tt.want {
			t.Errorf("%s: focus = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestAppTagChipIsASwitch(t *testing.T) {
	all := runApp(t, overlapCatalog(), "")
	if slices.Contains(all.Pressed, "web true") || !slices.Contains(all.Pressed, "web false") {
		t.Errorf("without a filter, pressed = %q", all.Pressed)
	}
	if got := runApp(t, overlapCatalog(), "", "chip:web").Pressed; !slices.Contains(got, "web true") {
		t.Errorf("with the filter, pressed = %q", got)
	}
	if got := runApp(t, overlapCatalog(), "", "chip:web", "chip:web"); !reflect.DeepEqual(got.Headings, all.Headings) {
		t.Errorf("a second press must clear the filter: headings = %q, want %q", got.Headings, all.Headings)
	}
}

func TestAppChipClearsFilters(t *testing.T) {
	// The overlap chip of alpha must show beta, which lacks the tag filter.
	out := runApp(t, overlapCatalog(), "tag=web", "chip:beta")
	if !reflect.DeepEqual(out.Headings, []string{"beta"}) || out.Q != "beta" {
		t.Errorf("headings = %q, q = %q, count = %q", out.Headings, out.Q, out.Count)
	}
}

func TestAppEmptyStatesAndCounts(t *testing.T) {
	out := runApp(t, overlapCatalog(), "", "Overlaps")
	if out.Count != "1 group of overlapping plugins" {
		t.Errorf("count = %q", out.Count)
	}
	out = runApp(t, overlapCatalog(), "view=overlaps&q=zzz")
	if len(out.Empty) != 1 || !strings.HasPrefix(out.Empty[0], "No overlap group matches") {
		t.Errorf("filtered empty text = %q", out.Empty)
	}
	out = runApp(t, map[string]any{"version": 1, "plugins": []any{plugin("solo", nil)}}, "view=overlaps")
	if !reflect.DeepEqual(out.Empty, []string{"No plugin declares an overlap."}) {
		t.Errorf("no overlaps text = %q", out.Empty)
	}
	if out.Meta != "1 plugin" {
		t.Errorf("meta = %q", out.Meta)
	}
}

func TestAppProfilesViewDisablesPluginFilters(t *testing.T) {
	out := runApp(t, overlapCatalog(), "status=deprecated", "Profiles")
	if len(out.Disabled) != 4 {
		t.Errorf("disabled selects = %q, want all four", out.Disabled)
	}
	if out.Count != "1 of 1 profile. The category, tag, status and owner filters apply to plugins only." {
		t.Errorf("count = %q", out.Count)
	}
	if out = runApp(t, overlapCatalog(), "", "Profiles", "Plugins"); len(out.Disabled) != 0 {
		t.Errorf("selects stay disabled: %q", out.Disabled)
	}
}

func TestAppHashReplacesState(t *testing.T) {
	out := runApp(t, overlapCatalog(), "view=overlaps&q=zzz", "hash:view=overlaps&status=active")
	if out.Q != "" || len(out.Clusters) != 1 {
		t.Errorf("an old search survived the new address: q = %q, clusters = %q", out.Q, out.Clusters)
	}
	// The skip link is an anchor and does not change the state.
	out = runApp(t, overlapCatalog(), "q=beta", "hash:results")
	if out.Q != "beta" || out.Count != "1 of 2 plugins" {
		t.Errorf("anchor reset the state: q = %q, count = %q", out.Q, out.Count)
	}
}

func TestSearchControlsNeedScript(t *testing.T) {
	page := fileMap(t, fixtureCatalog(t))["index.html"]
	for _, need := range []string{`aria-label="Search and filter plugins" hidden>`, `<span id="hint" hidden>`} {
		if !strings.Contains(page, need) {
			t.Errorf("index.html lacks %q", need)
		}
	}
	if css := fileMap(t, fixtureCatalog(t))["style.css"]; !strings.Contains(css, "[hidden] { display: none !important; }") {
		t.Error("style.css can show a hidden element")
	}
	if out := runApp(t, overlapCatalog(), ""); !reflect.DeepEqual(out.Shown, []string{"controls", "hint"}) {
		t.Errorf("the script did not unhide the controls: %q", out.Shown)
	}
}

func linkedCatalog() map[string]any {
	return map[string]any{"version": 1, "plugins": []any{
		plugin("design-kit", map[string]any{"marketplace": "acme", "display_name": "Design Kit"}),
		plugin("old", map[string]any{"marketplace": "acme", "status": "deprecated"}),
		plugin("x; rm -rf", map[string]any{"marketplace": "acme"}),
	}, "profiles": []any{
		map[string]any{"name": "base", "plugins": []string{}, "adds_nothing": true},
		// No plugins, but MCP servers or instructions: still worth a run.
		map[string]any{"name": "mcp-only", "plugins": []string{}},
		map[string]any{"name": "mcp-parent", "plugins": []string{}},
		map[string]any{"name": "mcp-child", "extends": []string{"mcp-parent"}, "plugins": []string{}},
		// Adds nothing, but nothing extends it either.
		map[string]any{"name": "lonely", "plugins": []string{}, "adds_nothing": true},
		map[string]any{"name": "frontend", "extends": []string{"base"}, "plugins": []string{"design-kit@acme", "tool@other"}},
		map[string]any{"name": "old-one", "plugins": []string{"old@acme"}},
		map[string]any{"name": "bad$(id)", "plugins": []string{"design-kit@acme"}},
		map[string]any{"name": "unknown"},
	}}
}

func TestAppPluginCardsLeadToInstallAndProfiles(t *testing.T) {
	out := runApp(t, linkedCatalog(), "q=design-kit")
	if len(out.Cards) != 1 {
		t.Fatalf("cards = %+v", out.Cards)
	}
	c := out.Cards[0]
	if !reflect.DeepEqual(c.Commands, []string{"/plugin install design-kit@acme"}) {
		t.Errorf("commands = %q", c.Commands)
	}
	if !strings.Contains(c.Text, "after you add the marketplace acme.") {
		t.Errorf("card does not say to add the marketplace: %q", c.Text)
	}
	want := []string{"frontend #view=profiles&q=frontend", "bad$(id) #view=profiles&q=bad%24%28id%29"}
	if !reflect.DeepEqual(c.Links, want) {
		t.Errorf("profile links = %q, want %q", c.Links, want)
	}
	// A name that is not safe to paste gets no command.
	if o := runApp(t, linkedCatalog(), "q=rm"); len(o.Cards) != 1 || len(o.Cards[0].Commands) != 0 {
		t.Errorf("unsafe name got a command: %+v", o.Cards)
	}
	// A link to a deprecated plugin still shows it first.
	if o := runApp(t, linkedCatalog(), "q=old"); o.Cards[0].Title != "old" {
		t.Errorf("first card = %q", o.Cards[0].Title)
	}
}

func TestAppProfileCards(t *testing.T) {
	out := runApp(t, linkedCatalog(), "view=profiles")
	cards := map[string]int{}
	for i, c := range out.Cards {
		cards[c.Title] = i
	}
	base := out.Cards[cards["base"]]
	if len(base.Commands) != 0 || !strings.Contains(base.Text, "It is a base for other profiles:") ||
		!reflect.DeepEqual(base.Links, []string{"frontend #view=profiles&q=frontend"}) {
		t.Errorf("base card = %+v", base)
	}
	front := out.Cards[cards["frontend"]]
	if !reflect.DeepEqual(front.Commands, []string{"ccshelf run frontend"}) ||
		!strings.Contains(front.Text, "run ccshelf init and then ccshelf trust frontend.") ||
		!reflect.DeepEqual(front.Links, []string{"design-kit@acme #q=design-kit"}) ||
		!strings.Contains(front.Text, "tool@other") {
		t.Errorf("frontend card = %+v", front)
	}
	if c := out.Cards[cards["bad$(id)"]]; len(c.Commands) != 0 {
		t.Errorf("unsafe profile name got a command: %q", c.Commands)
	}
	if c := out.Cards[cards["unknown"]]; !reflect.DeepEqual(c.Commands, []string{"ccshelf run unknown"}) || strings.Contains(c.Text, "no plugins") {
		t.Errorf("profile with unknown plugins = %+v", c)
	}
	// A search for a plugin name finds the profiles that include it.
	for _, q := range []string{"design-kit", "Design+Kit"} {
		if o := runApp(t, linkedCatalog(), "view=profiles&q="+q); o.Count != "2 of 9 profiles" {
			t.Errorf("q=%s: count = %q", q, o.Count)
		}
	}
}

func TestAppProfileWithoutPluginsCanRun(t *testing.T) {
	out := runApp(t, linkedCatalog(), "view=profiles")
	got := map[string]int{}
	for _, c := range out.Cards {
		got[c.Title] = len(c.Commands)
	}
	for _, n := range []string{"mcp-only", "mcp-parent", "mcp-child", "lonely"} {
		if got[n] != 1 {
			t.Errorf("%s: %d run commands, want 1", n, got[n])
		}
	}
	if got["base"] != 0 {
		t.Errorf("base: %d run commands, want none", got["base"])
	}
}

func TestAppDeprecatedInstallIsLabelled(t *testing.T) {
	const label = "Deprecated: install it only if you still need it."
	if o := runApp(t, linkedCatalog(), "q=old"); !strings.Contains(o.Cards[0].Text, label) {
		t.Errorf("deprecated card = %q", o.Cards[0].Text)
	}
	if o := runApp(t, linkedCatalog(), "q=design-kit"); strings.Contains(o.Cards[0].Text, label) {
		t.Errorf("active card = %q", o.Cards[0].Text)
	}
}

func TestAppCopyFallbackNamesNoKey(t *testing.T) {
	js := fileMap(t, fixtureCatalog(t))["app.js"]
	if strings.Contains(js, "Ctrl+C") || !strings.Contains(js, "Selected. Copy the selected text.") {
		t.Error("the fallback message must not name a key of one platform")
	}
}

func TestAppCopyCommand(t *testing.T) {
	out := runApp(t, linkedCatalog(), "q=design-kit", "chip:Copy command: /plugin install design-kit@acme")
	if !reflect.DeepEqual(out.Clipboard, []string{"/plugin install design-kit@acme"}) || out.Status != "Copied" {
		t.Errorf("clipboard = %q, status = %q", out.Clipboard, out.Status)
	}
}

func TestHarnessPresent(t *testing.T) {
	if _, err := os.Stat(filepath.Join("testdata", "harness.js")); err != nil {
		t.Fatal(err)
	}
}
