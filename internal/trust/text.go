package trust

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yorch/ccshelf/internal/ui"
)

// clean makes s safe to print on one line: control characters (including
// ESC, CR, backspace and the C1 range), invisible and bidirectional formatting
// characters, line separators and invalid UTF-8 become U+FFFD. So do the
// characters that look like a plain space but are another character, because
// they can hide a message. It never shortens the text: a long value is wrapped
// by the review, not cut, because what is hidden cannot be reviewed.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r != ' ' && unicode.Is(unicode.Zs, r), r == '\u2800', r == '\U0001D159':
			return '\ufffd'
		}
		return r
	}, ui.SanitizeLine(s))
}

// visibleSpace stands for a space that the reader must be able to count.
const visibleSpace = "\u2423"

var spaceRun = regexp.MustCompile(` {2,}`)

// showRuns makes each space of a run of spaces visible. Otherwise a value could
// use a run to move its own words to the place of a line of ccshelf.
func showRuns(s string) string {
	return spaceRun.ReplaceAllStringFunc(s, func(m string) string { return strings.Repeat(visibleSpace, len(m)) })
}

// NameText formats a name or path that a source chose (a file, an output
// style, a protected server). A name of ordinary characters stays as it is.
// Another one is quoted, with each space visible, so that it cannot look like
// several words of ccshelf.
func NameText(s string) string {
	s = clean(s)
	if s != "" && !strings.ContainsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(`._/@:+-~\`, r)
	}) {
		return s
	}
	return `"` + strings.NewReplacer(`"`, `\"`, " ", visibleSpace).Replace(s) + `"`
}

// quoteText quotes free text of a source, so that the reader sees where it
// ends. A value without a space or a quote stays as it is.
func quoteText(s string) string {
	s = clean(s)
	if !strings.ContainsAny(s, ` "`) {
		return s
	}
	return `"` + showRuns(strings.ReplaceAll(s, `"`, `\"`)) + `"`
}

// wrapWidth is the number of terminal columns the review uses at most.
const wrapWidth = 78

// lineWidth is the width to wrap at in a terminal of the given number of
// columns (0 when unknown). ccshelf breaks each line itself: when the terminal
// does it, the rest starts in the first column, where untrusted text could
// look like a line of ccshelf.
func lineWidth(terminal int) int {
	if terminal > 0 && terminal-1 < wrapWidth {
		return max(terminal-1, 20)
	}
	return wrapWidth
}

// columnsOf is the number of columns that r takes at most. Terminals disagree
// about the width of many symbols, so each one counts as two columns: a line
// must never be longer than expected.
func columnsOf(r rune) int {
	if r < 0x1100 {
		return ui.DisplayWidth(string(r))
	}
	return 2
}

// columnsIn is the number of columns that s takes at most.
func columnsIn(s string) int {
	n := 0
	for _, r := range s {
		n += columnsOf(r)
	}
	return n
}

// wrapText splits s into lines of at most width columns, preferring spaces and
// breaking inside a word only when it is longer than a line. No character is
// dropped except the single space a line is broken at.
func wrapText(s string, width int) []string {
	var lines []string
	for {
		end, space, columns := len(s), 0, 0
		for i, r := range s {
			columns += columnsOf(r)
			if columns > width && i > 0 {
				end = i
				if r == ' ' {
					space = i
				}
				break
			}
			if r == ' ' && i > 0 {
				space = i
			}
		}
		if end == len(s) {
			return append(lines, s)
		}
		if space > 0 {
			lines = append(lines, s[:space])
			s = s[space+1:]
			continue
		}
		lines = append(lines, s[:end])
		s = s[end:]
	}
}

// WriteItem writes one item for a terminal of the given number of columns (0
// when unknown). The first line starts with first, and the others with the same
// number of spaces, so untrusted text never starts a line. It sanitizes text
// and makes runs of spaces visible. When first leaves little room, it
// is wrapped too, and the text starts on the next line.
func WriteItem(w io.Writer, terminal int, first, text string) {
	width := lineWidth(terminal)
	lead := utf8.RuneCountInString(first)
	if body := strings.TrimLeft(first, " "); width-lead < 24 && strings.TrimSpace(body) != "" {
		indent := strings.Repeat(" ", lead-utf8.RuneCountInString(body))
		for i, line := range wrapText(strings.TrimRight(body, " "), max(width-len(indent)-2, 10)) {
			if i > 0 {
				line = "  " + line
			}
			_, _ = fmt.Fprintf(w, "%s%s\n", indent, line)
		}
		first = indent + "  "
		lead = len(first)
	}
	pad := strings.Repeat(" ", lead)
	for i, line := range wrapText(showRuns(clean(text)), max(width-lead, 10)) {
		lead := pad
		if i == 0 {
			lead = first
		}
		_, _ = fmt.Fprintf(w, "%s%s\n", lead, line)
	}
}

// quoteLead starts each printed line of text that comes from a file. A line of
// ccshelf never starts with it, so the text cannot imitate one.
const quoteLead = "      | "

// maxTextRows is how many rows of one text (or of its diff) the review shows
// without ReviewOptions.Full.
const maxTextRows = 40

// quoter prints untrusted lines and counts the rows. A limit of 0 means none.
type quoter struct {
	w     io.Writer
	width int
	limit int
	rows  int
}

// line prints one line after mark. It reports false when the line did not fit
// completely below the limit.
func (q *quoter) line(mark, text string) bool {
	width := max(q.width-len(quoteLead)-len(mark), 10)
	for _, part := range wrapText(clean(text), width) {
		if q.limit > 0 && q.rows >= q.limit {
			return false
		}
		q.rows++
		_, _ = fmt.Fprintln(q.w, strings.TrimRight(quoteLead+mark+part, " "))
	}
	return true
}

// splitLines splits a text into lines and reports whether the last one has a
// line end.
func splitLines(b []byte) (lines []string, closed bool) {
	if len(b) == 0 {
		return nil, true
	}
	s, closed := strings.CutSuffix(string(b), "\n")
	return strings.Split(s, "\n"), closed
}

// diffLine is one line of a diff: kind is ' ', '-' or '+'. No is the 1-based
// line number in the new text (for a removed line, of the line after it).
type diffLine struct {
	kind byte
	no   int
	text string
}

// maxDiffCells bounds the work of the line comparison. Above it, the changed
// middle part is shown as removed and then added.
const maxDiffCells = 1 << 20

// diffTexts compares two texts line by line.
func diffTexts(a, b []string) []diffLine {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	post := 0
	for post < len(a)-pre && post < len(b)-pre && a[len(a)-1-post] == b[len(b)-1-post] {
		post++
	}
	var out []diffLine
	no := 1
	keep := func(s string) { out = append(out, diffLine{' ', no, s}); no++ }
	del := func(s string) { out = append(out, diffLine{'-', no, s}) }
	add := func(s string) { out = append(out, diffLine{'+', no, s}); no++ }
	for _, s := range b[:pre] {
		keep(s)
	}
	x, y := a[pre:len(a)-post], b[pre:len(b)-post]
	i, j := 0, 0
	if len(x) > 0 && len(y) > 0 && len(x) <= maxDiffCells/len(y) {
		// common[i][j] is the length of the longest common sequence of x[i:]
		// and y[j:].
		common := make([][]int32, len(x)+1)
		for k := range common {
			common[k] = make([]int32, len(y)+1)
		}
		for i := len(x) - 1; i >= 0; i-- {
			for j := len(y) - 1; j >= 0; j-- {
				if x[i] == y[j] {
					common[i][j] = common[i+1][j+1] + 1
				} else {
					common[i][j] = max(common[i+1][j], common[i][j+1])
				}
			}
		}
		for i < len(x) && j < len(y) {
			switch {
			case x[i] == y[j]:
				keep(y[j])
				i, j = i+1, j+1
			case common[i+1][j] >= common[i][j+1]:
				del(x[i])
				i++
			default:
				add(y[j])
				j++
			}
		}
	}
	for ; i < len(x); i++ {
		del(x[i])
	}
	for ; j < len(y); j++ {
		add(y[j])
	}
	for _, s := range b[len(b)-post:] {
		keep(s)
	}
	return out
}

// diffContext is the number of unchanged lines around a change.
const diffContext = 2

// nearChange marks the lines of a diff that are a change or close to one.
func nearChange(d []diffLine) []bool {
	near := make([]bool, len(d))
	for i, l := range d {
		if l.kind == ' ' {
			continue
		}
		for k := max(0, i-diffContext); k <= min(len(d)-1, i+diffContext); k++ {
			near[k] = true
		}
	}
	return near
}
