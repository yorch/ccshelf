package profile

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCheckInstructionsTextRefusesInvalidUTF8(t *testing.T) {
	for name, tt := range map[string]struct {
		text string
		line int
	}{
		"after an at sign":  {"ok\n@\xff", 2},
		"inside a token":    {"@ab\xe9", 1},
		"a Latin-1 word":    {"a\nb\ncaf\xe9\n", 3},
		"a truncated rune":  {"x \xe2\x82", 1},
		"after a valid one": {"é\n\ufffd\n\xff", 3},
	} {
		line, msg := CheckInstructionsText(tt.text)
		if line != tt.line || !strings.Contains(msg, "not valid UTF-8") {
			t.Errorf("%s: line %d %q, want line %d", name, line, msg, tt.line)
		}
	}
	// A replacement character that is really in the file is valid text.
	if line, msg := CheckInstructionsText("a \ufffd b\n"); line != 0 {
		t.Errorf("U+FFFD was refused: line %d %q", line, msg)
	}
}

func TestTokenAtAdvancesByTheDecodedWidth(t *testing.T) {
	for _, s := range []string{"@\xff", "@a\xff\xff", "@é", "@\xe2\x82"} {
		if got := tokenAt(s, 0); got != s {
			t.Errorf("tokenAt(%q) = %q", s, got)
		}
	}
}

func FuzzCheckInstructionsText(f *testing.F) {
	for _, s := range []string{"", "@", "@\xff", "@é", "a@b", "\\@x", "&#64;", "x\r", "---\n", "\ufeff", "@" + strings.Repeat("é", 50)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		line, msg := CheckInstructionsText(s)
		if (line == 0) != (msg == "") || line < 0 || line > strings.Count(s, "\n")+1 {
			t.Fatalf("%q: line %d, message %q", s, line, msg)
		}
		if line == 0 && !utf8.ValidString(s) {
			t.Fatalf("%q: invalid UTF-8 was accepted", s)
		}
		if !utf8.ValidString(msg) {
			t.Fatalf("%q: the message %q is not valid UTF-8", s, msg)
		}
	})
}

// Describe must be safe to print even for a value that the parser would
// refuse, because show prints it before any trust decision.
func TestDescribePrintsNoControlCharacters(t *testing.T) {
	r := &Resolved{Name: "x", Kind: KindOrg, Merged: Manifest{
		Description: "d\x1b[2J", Owner: "o\nTrust: trusted",
		Session: Session{Model: "m\u202e", AppendSystemPromptFile: "prompts/x\x1b[2Jz.md"},
	}}
	r.Instructions = []InstructionFile{{Path: "prompts/i\x1b[1A.md", Digest: strings.Repeat("a", 64)}}
	out := Describe(r)
	if strings.ContainsAny(out, "\x1b\u202e") {
		t.Errorf("a control character reached the output:\n%q", out)
	}
	if strings.Contains(out, "\nTrust: trusted") {
		t.Errorf("a value forged a line:\n%s", out)
	}
}
