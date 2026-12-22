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

func TestParseUpdateAcceptsUTF8BOM(t *testing.T) {
	u, err := ParseUpdate([]byte("\xef\xbb\xbf[update]\nrequire_signature = true\n[launch]\nbogus = 1\n"), "c")
	if err != nil || !u.RequireSignature {
		t.Fatalf("update %+v, err %v", u, err)
	}
}
