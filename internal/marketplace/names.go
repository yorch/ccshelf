package marketplace

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// The reserved-name rules of "claude plugin validate" {V} (plugins reference,
// checked 2026-12-22).
var (
	reservedPrefixes = []string{"claude-", "anthropic-", "anthropics-", "cc-plugin-"}
	reservedNames    = []string{"claude", "anthropic", "anthropics", "claude-code", "claude-mods"}
)

// ReservedNameCheck reports whether a plugin name collides with a reserved
// name rule of "claude plugin validate". A name that passes as one of
// Anthropic's own is an error (isError true): a reserved prefix, a reserved
// name, or "official" beside "claude" or "anthropic". A name that has "claude",
// "anthropic" or "anthropics" as a whole word anywhere else is a warning
// (isError false). reason is empty when the name is fine. The check ignores
// case and treats any run of separators as one.
func ReservedNameCheck(name string) (reason string, isError bool) {
	words := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	norm := strings.Join(words, "-")
	if slices.Contains(reservedNames, norm) {
		return fmt.Sprintf("the name %q is reserved for Anthropic", norm), true
	}
	for _, p := range reservedPrefixes {
		if strings.HasPrefix(norm, p) {
			return fmt.Sprintf("name starts with the reserved prefix %q", p), true
		}
	}
	brand := func(i int) bool { return i >= 0 && i < len(words) && (words[i] == "claude" || words[i] == "anthropic") }
	for i, w := range words {
		if w == "official" && (brand(i-1) || brand(i+1)) {
			return `name puts "official" beside "claude" or "anthropic", which is reserved for Anthropic`, true
		}
	}
	for _, w := range words {
		if w == "claude" || w == "anthropic" || w == "anthropics" {
			return fmt.Sprintf("name contains the word %q, which is reserved for Anthropic", w), false
		}
	}
	return "", false
}

// ReservedNameReason returns why name is reserved, or "" when it is not. Use
// ReservedNameCheck to tell errors from warnings.
func ReservedNameReason(name string) string {
	r, _ := ReservedNameCheck(name)
	return r
}
