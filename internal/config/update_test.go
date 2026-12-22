package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUpdateDefaults(t *testing.T) {
	var u Update
	if u.Present() {
		t.Error("the zero Update must not be Present")
	}
	if got := u.EffectiveMode(); got != UpdateOff {
		t.Errorf("default mode = %q, want off", got)
	}
	if got := u.EffectiveInterval(); got != 24*time.Hour {
		t.Errorf("default interval = %s", got)
	}
	if got := Default().Update.EffectiveMode(); got != UpdateOff {
		t.Errorf("Default() mode = %q", got)
	}
	if !(Update{Mode: "notify"}).Present() || !(Update{BaseURL: "x"}).Present() || !(Update{Interval: "2h"}).Present() {
		t.Error("any set field must make the section Present")
	}
}

func TestEffectiveInterval(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want time.Duration
	}{
		{"", 24 * time.Hour},
		{"1h", time.Hour},
		{"36h", 36 * time.Hour},
		{"90m", 90 * time.Minute},
		{"59m", 24 * time.Hour},      // below the minimum: default (Validate reports it)
		{"9000h", 24 * time.Hour},    // above the maximum
		{"nonsense", 24 * time.Hour}, // invalid
	} {
		if got := (Update{Interval: tc.in}).EffectiveInterval(); got != tc.want {
			t.Errorf("EffectiveInterval(%q) = %s, want %s", tc.in, got, tc.want)
		}
	}
}

func loadString(t *testing.T, body string) (*Config, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(p)
}

func TestLoadUpdateSection(t *testing.T) {
	cfg, err := loadString(t, "[update]\nmode = \"install\"\ninterval = \"48h\"\nbase_url = \"https://ghe.example.com/tools/ccshelf\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Update.Mode != "install" || cfg.Update.EffectiveInterval() != 48*time.Hour || cfg.Update.BaseURL != "https://ghe.example.com/tools/ccshelf" {
		t.Errorf("got %+v", cfg.Update)
	}
	cfg, err = loadString(t, "")
	if err != nil || cfg.Update.Present() {
		t.Errorf("an empty file must leave [update] absent: %+v %v", cfg.Update, err)
	}
}

func TestLoadUpdateRejects(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"bad mode":        {"[update]\nmode = \"auto\"\n", "update.mode"},
		"mode case":       {"[update]\nmode = \"Notify\"\n", "update.mode"},
		"channel":         {"[update]\nchannel = \"beta\"\n", "channel"},
		"interval text":   {"[update]\ninterval = \"daily\"\n", "update.interval"},
		"interval low":    {"[update]\ninterval = \"30m\"\n", "minimum"},
		"interval high":   {"[update]\ninterval = \"9000h\"\n", "maximum"},
		"key case":        {"[update]\nMode = \"notify\"\n", "must be spelled"},
		"http":            {"[update]\nbase_url = \"http://ghe.example.com\"\n", "https"},
		"http loopback":   {"[update]\nbase_url = \"http://127.0.0.1:8080\"\n", "https"},
		"userinfo":        {"[update]\nbase_url = \"https://user:pw@ghe.example.com\"\n", "user information"},
		"token":           {"[update]\nbase_url = \"https://ghe.example.com/ghp_abc/x\"\n", "credential"},
		"query":           {"[update]\nbase_url = \"https://ghe.example.com/?a=b\"\n", "query"},
		"fragment":        {"[update]\nbase_url = \"https://ghe.example.com/#x\"\n", "query"},
		"deep path":       {"[update]\nbase_url = \"https://ghe.example.com/a/b/c\"\n", "/owner/repo"},
		"file scheme":     {"[update]\nbase_url = \"file://h/tmp\"\n", "https"},
		"space":           {"[update]\nbase_url = \"https://ghe.example.com /x\"\n", "whitespace"},
		"empty base":      {"[update]\nbase_url = \"\"\nmode = \"off\"\n", ""},
		"interval plus":   {"[update]\ninterval = \"+2h\"\n", "update.interval"},
		"interval bare":   {"[update]\ninterval = \".5h\"\n", "update.interval"},
		"interval micro":  {"[update]\ninterval = \"3600000000µs\"\n", "update.interval"},
		"signer url":      {"[update]\ncosign_identity_repo = \"https://github.com/a/b\"\n", "owner/repo"},
		"signer host":     {"[update]\ncosign_identity_repo = \"ghe.example.com/a/b\"\n", "owner/repo"},
		"signer ref":      {"[update]\ncosign_identity_repo = \"a/b@refs/heads/x\"\n", "owner/repo"},
		"signer wildcard": {"[update]\ncosign_identity_repo = \"a/*\"\n", "owner/repo"},
		"signer case key": {"[update]\nCosign_identity_repo = \"a/b\"\n", "must be spelled"},
		"asset scheme":    {"[update]\nasset_hosts = [\"https://a.example.com\"]\n", "asset_hosts"},
		"asset wildcard":  {"[update]\nasset_hosts = [\"*.example.com\"]\n", "asset_hosts"},
		"asset port":      {"[update]\nasset_hosts = [\"a.example.com:443\"]\n", "asset_hosts"},
		"asset ip":        {"[update]\nasset_hosts = [\"10.0.0.1\"]\n", "asset_hosts"},
		"asset dup":       {"[update]\nasset_hosts = [\"a.example.com\", \"a.example.com\"]\n", "listed twice"},
		"asset upper":     {"[update]\nasset_hosts = [\"A.example.com\"]\n", "asset_hosts"},
		"asset many":      {"[update]\nasset_hosts = [\"a.example.com\",\"b.example.com\",\"c.example.com\",\"d.example.com\",\"e.example.com\",\"f.example.com\",\"g.example.com\",\"h.example.com\",\"i.example.com\"]\n", "at most"},
		"interval number": {"[update]\ninterval = 24\n", "interval"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := loadString(t, tc.body)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestValidateUpdateBaseURL(t *testing.T) {
	good := []string{
		"https://github.com", "https://ghe.example.com", "https://ghe.example.com/", "https://ghe.example.com:8443",
		"https://ghe.example.com/tools/ccshelf", "https://ghe.example.com/tools/ccshelf/",
	}
	for _, g := range good {
		if err := ValidateUpdateBaseURL(g, false); err != nil {
			t.Errorf("%q: %v", g, err)
		}
	}
	for _, loop := range []string{"http://127.0.0.1:9", "http://localhost:80", "http://[::1]:5"} {
		if err := ValidateUpdateBaseURL(loop, false); err == nil {
			t.Errorf("%q must be rejected without the loopback allowance", loop)
		}
		if err := ValidateUpdateBaseURL(loop, true); err != nil {
			t.Errorf("%q must be accepted with the allowance: %v", loop, err)
		}
	}
	if err := ValidateUpdateBaseURL("http://ghe.example.com", true); err == nil {
		t.Error("a non-loopback http URL must be rejected even with the allowance")
	}
	if err := ValidateUpdateBaseURL("http://127.0.0.1.evil.example.com", true); err == nil {
		t.Error("a lookalike host must not count as loopback")
	}
	if err := ValidateUpdateBaseURL("", false); err == nil {
		t.Error("empty must be rejected")
	}
}

func TestLoopbackAllowanceIsOffInThisBuild(t *testing.T) {
	// The unit tests are never built with -tags e2eloopback; if this fails the
	// production guard has been broken.
	if LoopbackHTTPAllowed {
		t.Fatal("LoopbackHTTPAllowed must be false unless built with -tags e2eloopback")
	}
}

func TestSaveOmitsAbsentUpdateSection(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := Save(p, Default()); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "update") {
		t.Errorf("a default config must not write [update]:\n%s", b)
	}
	cfg := Default()
	cfg.Update = Update{Mode: UpdateNotify}
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(p)
	if !strings.Contains(string(b), "[update]") || !strings.Contains(string(b), `mode = 'notify'`) && !strings.Contains(string(b), `mode = "notify"`) {
		t.Errorf("[update] mode not written:\n%s", b)
	}
}

// ParseUpdate must read [update] whatever is wrong elsewhere, and must never
// accept something in [update] that Parse refuses.
func TestParseUpdate(t *testing.T) {
	const good = "[update]\nbase_url = \"https://ghe.example.com\"\ncosign_identity_repo = \"acme/ccshelf\"\nrequire_signature = true\n"
	for name, other := range map[string]string{
		"nothing":         "",
		"unknown key":     "[launch]\nbogus = 1\n",
		"unknown nested":  "[ui]\nbogus = 1\n",
		"wrong type":      "[trust]\nrequire_pin = \"yes\"\n",
		"bad value":       "[ui]\ncolor = \"red\"\n",
		"misspelled case": "[Ui]\ncolor = \"auto\"\n",
		"sources":         "[[sources]]\ntype = \"ftp\"\nbogus = 1\n",
	} {
		u, err := ParseUpdate([]byte(good+other), "c.toml")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if u.BaseURL != "https://ghe.example.com" || u.CosignIdentityRepo != "acme/ccshelf" || !u.RequireSignature {
			t.Errorf("%s: update = %+v", name, u)
		}
	}
	if u, err := ParseUpdate([]byte("[launch]\nbogus = 1\n"), "c.toml"); err != nil || u.Present() {
		t.Errorf("no [update]: %+v %v", u, err)
	}
	for name, body := range map[string]string{
		"syntax":           "[update]\nmode = \"off\"\n[launch\n",
		"unknown key":      "[update]\nbase_urll = \"https://ghe.example.com\"\n[launch]\nbogus = 1\n",
		"unknown table":    "[update.extra]\nx = 1\n",
		"key spelling":     "[update]\nBase_URL = \"https://ghe.example.com\"\n",
		"section spelling": "[Update]\nbase_url = \"https://ghe.example.com\"\n",
		"unknown in caps":  "[UPDATE]\nbogus = 1\n",
		"wrong type":       "[update]\nrequire_signature = \"true\"\n",
		"not a table":      "update = 1\n",
		"bad value":        "[update]\nbase_url = \"http://ghe.example.com\"\n",
	} {
		if u, err := ParseUpdate([]byte(body), "c.toml"); err == nil {
			t.Errorf("%s: accepted as %+v", name, u)
		}
		if _, err := Parse([]byte(body), "c.toml"); err == nil {
			t.Errorf("%s: Parse accepts it, so the case tests nothing", name)
		}
	}
}

func TestLoadUpdateAcceptsSignerAndAssetHosts(t *testing.T) {
	cfg, err := loadString(t, "[update]\ncosign_identity_repo = \"acme/ccshelf-fork\"\nasset_hosts = [\"assets.ghe.example.com\", \"s3.ghe.example.com\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Update.CosignIdentityRepo != "acme/ccshelf-fork" || len(cfg.Update.AssetHosts) != 2 || !cfg.Update.Present() {
		t.Errorf("update = %+v", cfg.Update)
	}
	if (Update{CosignIdentityRepo: "a/b"}).Present() == false || (Update{AssetHosts: []string{"a.b.c"}}).Present() == false {
		t.Error("Present must see the new keys")
	}
}

// The schema pattern and the Go parser must agree on what an interval is.
func TestParseUpdateIntervalAgreesWithSchema(t *testing.T) {
	for s, ok := range map[string]bool{
		"24h": true, "1h30m": true, "36h": true, "1.5h": true, "90m": true, "3600s": true,
		"+2h": false, "-2h": false, ".5h": false, "1.h": false, "2": false, "": false, "daily": false, "2H": false, " 2h": false, "3600000000µs": false,
	} {
		_, err := ParseUpdateInterval(s)
		if (err == nil) != ok {
			t.Errorf("ParseUpdateInterval(%q) error = %v, want ok=%v", s, err, ok)
		}
	}
}
