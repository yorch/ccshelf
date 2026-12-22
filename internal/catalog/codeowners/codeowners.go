package codeowners

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strings"

	"github.com/yorch/ccshelf/internal/catalog/safepath"
)

// MaxSize is GitHub's size limit for a CODEOWNERS file (3 MB).
const MaxSize = 3 << 20

// Locations are the places GitHub looks for CODEOWNERS, in order.
func Locations() []string {
	return []string{".github/CODEOWNERS", "CODEOWNERS", "docs/CODEOWNERS"}
}

// Rule is one parsed CODEOWNERS line.
type Rule struct {
	// Line is the 1-based line number.
	Line int
	// Pattern is the pattern as written (with \# unescaped).
	Pattern string
	// Owners may be empty, which removes ownership for matching paths.
	Owners []string
	re     *regexp.Regexp
	// direct is set for a pattern whose last segment has a wildcard next to
	// other characters ("/plugins/sre-*"). It matches only the entries that the
	// pattern names, not the files below them. See LostTo.
	direct *regexp.Regexp
}

// Issue is a line GitHub would reject.
type Issue struct {
	Line    int
	Message string
}

// File is a parsed CODEOWNERS file.
type File struct {
	Rules  []Rule
	Issues []Issue
}

var ownerRe = regexp.MustCompile(`^(@[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)?|[^@\s]+@[^@\s]+\.[^@\s]+)$`)

// Parse parses CODEOWNERS content. It fails only when the input is larger
// than MaxSize. It reports syntax problems in File.Issues.
func Parse(data []byte) (*File, error) {
	if len(data) > MaxSize {
		return nil, fmt.Errorf("CODEOWNERS is larger than %d bytes", MaxSize)
	}
	f := &File{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), MaxSize)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		pattern := fields[0]
		var owners []string
		for _, tok := range fields[1:] {
			if strings.HasPrefix(tok, "#") {
				break
			}
			owners = append(owners, tok)
		}
		bad := false
		for _, o := range owners {
			if !ownerRe.MatchString(o) {
				f.Issues = append(f.Issues, Issue{n, fmt.Sprintf("invalid owner %q (use @user, @org/team or an email address)", o)})
				bad = true
			}
		}
		re, direct, msg := compile(pattern)
		if msg != "" {
			f.Issues = append(f.Issues, Issue{n, msg})
			bad = true
		}
		if bad {
			continue
		}
		f.Rules = append(f.Rules, Rule{Line: n, Pattern: unescapeHash(pattern), Owners: owners, re: re, direct: direct})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read CODEOWNERS: %w", err)
	}
	return f, nil
}

// Find loads the CODEOWNERS file of a repository from the first of
// Locations() that exists. It returns a nil File and an empty path when there
// is none.
func Find(root string) (*File, string, error) {
	for _, loc := range Locations() {
		data, err := safepath.ReadFile(root, loc, MaxSize)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, safepath.ErrNotRegular) {
			continue
		}
		if err != nil {
			return nil, loc, fmt.Errorf("read %s: %w", loc, err)
		}
		f, err := Parse(data)
		if err != nil {
			return nil, loc, fmt.Errorf("%s: %w", loc, err)
		}
		return f, loc, nil
	}
	return nil, "", nil
}

// Match returns the last rule that matches path, or false. path is a
// slash-separated file path relative to the repository root. To ask about a
// directory, pass a file path inside it.
func (f *File) Match(path string) (Rule, bool) {
	path = normalize(path)
	for i := len(f.Rules) - 1; i >= 0; i-- {
		if f.Rules[i].re.MatchString(path) {
			return f.Rules[i], true
		}
	}
	return Rule{}, false
}

// Owners returns the owners of path (nil when no rule matches or the last
// matching rule has no owners).
func (f *File) Owners(path string) []string {
	r, ok := f.Match(path)
	if !ok || len(r.Owners) == 0 {
		return nil
	}
	return append([]string(nil), r.Owners...)
}

// LostTo reports whether path may go to owners that ok does not accept, and
// returns those owners (nil when no rule gives path an owner).
//
// GitHub documents that a last segment of "*" ("docs/*") does not reach nested
// files, unlike gitignore. It does not say whether that also holds for a
// segment such as "sre-*". gitignore semantics, which GitHub says it mostly
// follows, make "/plugins/sre-*" own everything below plugins/sre-kit/, so
// Match and Owners use that reading. LostTo errs towards a report: when such a
// rule reaches path only through a directory, both readings must give path to
// accepted owners.
func (f *File) LostTo(path string, ok func(owners []string) bool) ([]string, bool) {
	path = normalize(path)
	for i := len(f.Rules) - 1; i >= 0; i-- {
		r := f.Rules[i]
		if !r.re.MatchString(path) {
			continue
		}
		if !ok(r.Owners) {
			return append([]string(nil), r.Owners...), true
		}
		if r.direct == nil || r.direct.MatchString(path) {
			return nil, false
		}
		// In the other reading this rule does not match, so an earlier one decides.
	}
	return nil, true
}

// Covers reports whether path has at least one owner.
func (f *File) Covers(path string) bool { return len(f.Owners(path)) > 0 }

func normalize(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	for strings.HasPrefix(p, "./") {
		p = p[2:]
	}
	return strings.TrimRight(strings.TrimLeft(p, "/"), "/")
}

func unescapeHash(p string) string {
	if strings.HasPrefix(p, `\#`) {
		return p[1:]
	}
	return p
}

// compile turns a CODEOWNERS pattern into an anchored regular expression over
// slash-separated paths. direct is non-nil only when GitHub does not document
// whether the pattern reaches files below a matching directory (see
// Rule.direct). A non-empty message means the pattern is invalid.
func compile(pattern string) (re, direct *regexp.Regexp, msg string) {
	p := unescapeHash(pattern)
	if strings.HasPrefix(p, "!") {
		return nil, nil, fmt.Sprintf("pattern %q: CODEOWNERS does not support negation with !", pattern)
	}
	if hasUnescaped(p, "[]") {
		return nil, nil, fmt.Sprintf("pattern %q: CODEOWNERS does not support character ranges with [ ]", pattern)
	}
	dirOnly := strings.HasSuffix(p, "/")
	p = strings.TrimRight(p, "/")
	anchored := strings.HasPrefix(p, "/")
	p = strings.TrimLeft(p, "/")
	if p == "" {
		if dirOnly || anchored {
			return regexp.MustCompile(`^.+$`), nil, "" // "/" owns the whole repository
		}
		return nil, nil, fmt.Sprintf("pattern %q is empty", pattern)
	}
	segs := strings.Split(p, "/")
	if len(segs) > 1 {
		anchored = true
	}
	var b strings.Builder
	b.WriteString("^")
	if !anchored {
		b.WriteString("(?:.*/)?")
	}
	lastWild, lastStar := false, false
	for i, seg := range segs {
		last := i == len(segs)-1
		if seg == "**" {
			if last {
				b.WriteString(".+")
			} else {
				b.WriteString("(?:[^/]+/)*")
			}
			continue
		}
		wild := false
		for j := 0; j < len(seg); j++ {
			c := seg[j]
			switch c {
			case '*':
				for j+1 < len(seg) && seg[j+1] == '*' {
					j++
				}
				b.WriteString("[^/]*")
				wild = true
			case '?':
				b.WriteString("[^/]")
				wild = true
			case '\\':
				if j+1 < len(seg) {
					j++
					b.WriteString(regexp.QuoteMeta(string(seg[j])))
				}
			default:
				b.WriteString(regexp.QuoteMeta(string(c)))
			}
		}
		if last {
			lastWild = wild
			lastStar = strings.Trim(seg, "*") == ""
		} else {
			b.WriteString("/")
		}
	}
	base := b.String()
	tail := "(?:/.+)?$"
	switch {
	case dirOnly:
		tail = "/.+$"
	case lastStar || segs[len(segs)-1] == "**":
		// Only a segment that is exactly "*" stops at direct children.
		tail = "$"
	}
	re, err := regexp.Compile(base + tail)
	if err == nil && lastWild && !lastStar && !dirOnly {
		direct, err = regexp.Compile(base + "$")
	}
	if err != nil {
		return nil, nil, fmt.Sprintf("pattern %q cannot be compiled: %v", pattern, err)
	}
	return re, direct, ""
}

func hasUnescaped(p, chars string) bool {
	for i := 0; i < len(p); i++ {
		if p[i] == '\\' {
			i++
			continue
		}
		if strings.IndexByte(chars, p[i]) >= 0 {
			return true
		}
	}
	return false
}
