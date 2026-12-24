package lint

import (
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/catalog/catalogtest"
)

// Claude Code shows the author of plugin.json when the marketplace entry has
// none, so lint accepts it there for a local plugin.
func TestAuthorInPluginJSON(t *testing.T) {
	const mkt = ".claude-plugin/marketplace.json"
	for _, tc := range []struct {
		name, manifest string
		warn           bool
	}{
		{"object", `{"name": "new-kit", "author": {"name": "Acme Data"}}`, false},
		{"string", `{"name": "new-kit", "author": "Acme Data"}`, false},
		{"none", `{"name": "new-kit"}`, true},
		{"null", `{"name": "new-kit", "author": null}`, true},
		{"empty object", `{"name": "new-kit", "author": {}}`, true},
		{"wrong type", `{"name": "new-kit", "author": 7}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := mutated(t, nil, func(root string) {
				catalogtest.Replace(t, root, mkt, `"plugins": [`, `"plugins": [
    {"name": "new-kit", "source": "./plugins/new-kit", "description": "A plugin that names its author in plugin.json only."},`)
				catalogtest.Write(t, root, "plugins/new-kit/.claude-plugin/plugin.json", tc.manifest)
			})
			if got := has(r, "CAT007", Warning, "new-kit", ""); got != tc.warn {
				t.Errorf("CAT007 = %v, want %v:\n%s", got, tc.warn, FormatText(r))
			}
			if has(r, "CAT033", Error, "new-kit", "") {
				t.Errorf("the author must not make plugin.json malformed:\n%s", FormatText(r))
			}
			if tc.warn && !strings.Contains(FormatText(r), "plugin.json of the plugin or to its marketplace entry") {
				t.Errorf("no hint where to add it:\n%s", FormatText(r))
			}
		})
	}
}

// The JSON of the CAT050 hint must pass lint when it is pasted.
func TestBundleHintPassesLint(t *testing.T) {
	const mkt = ".claude-plugin/marketplace.json"
	addProfile := func(root string) {
		catalogtest.Write(t, root, "profiles/qa.toml", "name = \"qa\"\n[plugins]\ninclude = [\"sre-kit@acme-tools\"]\n")
	}
	r := mutated(t, nil, addProfile)
	var entry string
	for _, f := range r.Findings {
		if f.Code == "CAT050" {
			entry = strings.TrimSuffix(strings.TrimPrefix(f.Hint, "add "), " to marketplace.json")
		}
	}
	if !strings.HasPrefix(entry, "{") {
		t.Fatalf("no JSON in the hint:\n%s", FormatText(r))
	}
	r = mutated(t, nil, func(root string) {
		addProfile(root)
		catalogtest.Replace(t, root, mkt, `"plugins": [`, `"plugins": [`+"\n"+entry+",")
		catalogtest.Write(t, root, "bundles/profile-qa/.claude-plugin/plugin.json", `{"name": "profile-qa", "dependencies": ["sre-kit"]}`)
	})
	for _, f := range r.Findings {
		if f.Plugin == "profile-qa" {
			t.Errorf("the pasted entry %s gives %s: %s", entry, f.Code, f.Message)
		}
	}
}
