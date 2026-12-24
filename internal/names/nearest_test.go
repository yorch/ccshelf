package names

import "testing"

func TestNearest(t *testing.T) {
	list := []string{"sre-kit", "design-kit", "seo", "legacy-helper", "notes", "motes"}
	for name, want := range map[string]string{
		"sre-kti":       "sre-kit",       // swap
		"srekit":        "sre-kit",       // missing character
		"desing-kitt":   "design-kit",    // two edits in a long name
		"Legacy-Helper": "legacy-helper", // case
		"sea":           "seo",
		"votes":         "motes", // a tie: the first in sorted order
		"se":            "seo",
		"xy":            "",
		"dev-kit":       "", // two edits are too many for seven characters
		"completely":    "",
		"":              "",
	} {
		if got := Nearest(name, list); got != want {
			t.Errorf("Nearest(%q) = %q, want %q", name, got, want)
		}
	}
	if got := Nearest("seo", []string{"seo"}); got != "" {
		t.Errorf("an equal name is no suggestion: %q", got)
	}
}

func TestNearestPluginID(t *testing.T) {
	list := []string{"sre-kit@acme", "seo@claude-plugins-official"}
	for id, want := range map[string]string{
		"sre-kti@acme":                "sre-kit@acme",
		"sre-kit@acm":                 "sre-kit@acme",
		"srekit@amce":                 "sre-kit@acme",
		"abc@claude-plugins-official": "", // a long marketplace name does not help
		"sre-kit@other":               "",
	} {
		if got := NearestPluginID(id, list); got != want {
			t.Errorf("NearestPluginID(%q) = %q, want %q", id, got, want)
		}
	}
}
