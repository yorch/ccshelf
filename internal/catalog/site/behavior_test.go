package site

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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
	Plugins  struct {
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

func TestHarnessPresent(t *testing.T) {
	if _, err := os.Stat(filepath.Join("testdata", "harness.js")); err != nil {
		t.Fatal(err)
	}
}
