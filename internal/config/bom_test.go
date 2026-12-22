package config

import "testing"

func TestParseSkipsByteOrderMark(t *testing.T) {
	cfg, err := Parse([]byte("\xef\xbb\xbf[ui]\ncolor = \"never\"\n"), "c")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UI.Color != ColorNever {
		t.Errorf("color %q", cfg.UI.Color)
	}
}
