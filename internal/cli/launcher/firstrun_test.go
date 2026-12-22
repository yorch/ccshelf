package launcher

import (
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The commands that a new user copies first must work in order, with no org
// source and no account that the text does not create.
func TestFirstRunExamplesWorkForASoloUser(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "..", "..", "site", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)<pre id="c-use"><code>(.*?)</code>`).FindSubmatch(page)
	if block == nil {
		t.Fatal(`site/index.html has no <pre id="c-use"> block`)
	}
	example := func(h *harness, name string) string {
		for _, c := range h.build().Commands() {
			if c.Name() == name {
				return c.Example
			}
		}
		t.Fatalf("no command %q", name)
		return ""
	}
	// A comment such as `# After "ccshelf account add x":` names a step that
	// the reader takes first, so the test takes it too.
	step := regexp.MustCompile(`"ccshelf ([^"]+)"`)
	runLines := func(h *harness, text string) {
		t.Helper()
		for line := range strings.Lines(strings.ReplaceAll(text, "\r\n", "\n")) {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "#") {
				if m := step.FindStringSubmatch(line); m != nil {
					h.mustRun(exampleArgs(m[1])...)
				}
				continue
			}
			if line != "" {
				h.mustRun(exampleArgs(strings.TrimPrefix(line, "ccshelf "))...)
			}
		}
	}

	t.Run("home page", func(t *testing.T) {
		h := newHarness(t)
		h.mustRun("init")
		runLines(h, html.UnescapeString(string(block[1])))
	})
	t.Run("help", func(t *testing.T) {
		h := newHarness(t)
		h.mustRun("init")
		runLines(h, example(h, "new"))
		runLines(h, example(h, "run"))
	})
}

// exampleArgs splits an example command line at spaces outside double quotes.
func exampleArgs(line string) []string {
	var args []string
	for _, m := range regexp.MustCompile(`"([^"]*)"|(\S+)`).FindAllStringSubmatch(line, -1) {
		args = append(args, m[1]+m[2])
	}
	return args
}
