package ui

import "testing"

func TestSanitize(t *testing.T) {
	tests := []struct{ in, want string }{
		{"plain", "plain"},
		{"a\tb\nc", "a\tb\nc"},
		{"esc\x1b[31m", "esc\uFFFD[31m"},
		{"cr\rx", "cr\uFFFDx"},
		{"nul\x00", "nul\uFFFD"},
		{"bad\xffutf", "bad\uFFFDutf"},
		{"bidi\u202Eevil", "bidi\uFFFDevil"},
		{"sep\u2028x", "sep\uFFFDx"},
		{"日本語", "日本語"},
	}
	for _, tt := range tests {
		if got := Sanitize(tt.in); got != tt.want {
			t.Errorf("Sanitize(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestDisplayWidthAndTruncate(t *testing.T) {
	widths := map[string]int{
		"abc": 3, "日本": 4, "e\u0301": 1, "": 0, "😀": 2, "a\u200Db": 2, "한글": 4, "Ａ": 2, "✅": 2, "✓": 1,
	}
	for s, w := range widths {
		if got := DisplayWidth(s); got != w {
			t.Errorf("DisplayWidth(%q) = %d, want %d", s, got, w)
		}
	}
	tests := []struct {
		in    string
		width int
		ascii bool
		want  string
	}{
		{"hello", 10, false, "hello"},
		{"hello world", 8, false, "hello w…"},
		{"hello world", 8, true, "hello..."},
		{"日本語です", 6, false, "日本…"},
		{"日本語です", 5, true, "日..."},
		{"hello", 1, false, "…"},
		{"hello", 2, true, ".."},
		{"hello", 0, false, ""},
		{"e\u0301e\u0301e\u0301", 2, false, "e\u0301…"},
	}
	for _, tt := range tests {
		got := Truncate(tt.in, tt.width, tt.ascii)
		if got != tt.want {
			t.Errorf("Truncate(%q, %d, %v) = %q, want %q", tt.in, tt.width, tt.ascii, got, tt.want)
		}
		if tt.width > 0 && DisplayWidth(got) > tt.width {
			t.Errorf("Truncate(%q, %d) too wide: %q", tt.in, tt.width, got)
		}
	}
}

// Characters that a terminal does not show can carry text that only the model
// reads (for example one byte per variation selector).
func TestSanitizeShowsInvisibleCharacters(t *testing.T) {
	for _, r := range []rune{
		0x00AD, 0x034F, 0x061C, 0x115F, 0x1160, 0x17B4, 0x17B5, 0x180B, 0x180C, 0x180D, 0x180E, 0x180F,
		0x200B, 0x200D, 0x2060, 0x2065, 0x206F, 0x3164, 0xFE00, 0xFE0E, 0xFE0F, 0xFEFF, 0xFFA0, 0xFFF0, 0xFFF8,
		0x1BCA0, 0x1D173, 0xE0000, 0xE0041, 0xE0080, 0xE00FF, 0xE0100, 0xE01EF, 0xE0FFF,
	} {
		in := "a" + string(r) + "b"
		if got := SanitizeLine(in); got != "a\uFFFDb" {
			t.Errorf("SanitizeLine with %U = %+q", r, got)
		}
		if !HasControl(in) {
			t.Errorf("HasControl misses %U", r)
		}
		if _, err := QuotePOSIX(in); err == nil {
			t.Errorf("QuotePOSIX accepts %U", r)
		}
	}
	for in, want := range map[string]string{
		"warn \u26A0\uFE0F ok":        "warn \u26A0\uFE0F ok",
		"love \u2764\uFE0F":           "love \u2764\uFE0F",
		"\U0001F6E0\uFE0F tools":      "\U0001F6E0\uFE0F tools",
		"1\uFE0F\u20E3 first":         "1\uFE0F\u20E3 first",
		"\u26A0\uFE0F\uFE0F":          "\u26A0\uFE0F\uFFFD",
		"\u26A0\uFE0E":                "\u26A0\uFFFD",
		"1\uFE0F":                     "1\uFFFD",
		"\uFE0F":                      "\uFFFD",
		"\U0001F600\U000E0150":        "\U0001F600\uFFFD",
		"\u00e9 e\u0301 \ud55c\uae00": "\u00e9 e\u0301 \ud55c\uae00",
	} {
		if got := Sanitize(in); got != want {
			t.Errorf("Sanitize(%+q) = %+q, want %+q", in, got, want)
		}
		if got := HasControl(in); got != (in != want) {
			t.Errorf("HasControl(%+q) = %v", in, got)
		}
	}
	if got := EscapeLine("a\uFE01b\U000E0100\tc \u26A0\uFE0F"); got != "a\\ufe01b\\U000e0100 c \u26A0\uFE0F" {
		t.Errorf("EscapeLine = %+q", got)
	}
}
