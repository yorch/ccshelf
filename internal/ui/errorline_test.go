package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestErrorLine(t *testing.T) {
	join := errors.Join(errors.New("a: bad"), errors.New("b: \"x\nhint: forged\""))
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"nil":            {nil, ""},
		"join":           {fmt.Errorf("config p: %w", join), "config p: a: bad; b: \"x\uFFFDhint: forged\""},
		"exit code":      {Usage(fmt.Errorf("s: %w", join)), "s: a: bad; b: \"x\uFFFDhint: forged\""},
		"two wraps":      {fmt.Errorf("%w: %w", errors.New("invalid"), join), "invalid: a: bad; b: \"x\uFFFDhint: forged\""},
		"forged leaf":    {errors.New("a\nerror: b"), "a\uFFFDerror: b"},
		"forged prefix":  {fmt.Errorf("v\nw: %w", errors.New("c")), "v\uFFFDw: c"},
		"two newlines":   {fmt.Errorf("%w\n%w", errors.New("a"), errors.New("b")), "a; b"},
		"canceled":       {Failure(fmt.Errorf("listing: %w", context.Canceled)), "listing: interrupted"},
		"bare canceled":  {context.Canceled, "interrupted"},
		"aborted prompt": {ErrAborted, "interrupted"},
	} {
		if got := ErrorLine(tc.err); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestReportJoinedErrorIsOneLine(t *testing.T) {
	var b bytes.Buffer
	Report(&b, errors.Join(errors.New("one"), errors.New("two")), Mode{})
	if got := b.String(); got != "error: one; two\n" {
		t.Errorf("got %q", got)
	}
}

func TestDetectModeStderr(t *testing.T) {
	dir := t.TempDir()
	open := func() *os.File {
		f, err := os.CreateTemp(dir, "f")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	in, out, errf := open(), open(), open()
	oldT, oldW, oldV := isTerminal, terminalWidth, enableVT
	t.Cleanup(func() { isTerminal, terminalWidth, enableVT = oldT, oldW, oldV })
	errFD := errf.Fd()
	isTerminal = func(fd uintptr) bool { return fd != errFD }
	enableVT = func(*os.File) bool { return true }
	terminalWidth = func(uintptr) int { return 80 }

	m := DetectMode(envOf(nil), in, out, errf, ModeFlags{})
	if m.Interactive {
		t.Error("prompts would go to a redirected stderr")
	}
	if !m.Color {
		t.Error("stdout lost its color")
	}
	if got := Status(m, LevelWarn, "x"); strings.Contains(got, "\x1b") {
		t.Errorf("escape codes on a redirected stderr: %q", got)
	}
	m = DetectMode(envOf(nil), in, out, errf, ModeFlags{ConfigColor: "always"})
	if got := Status(m, LevelWarn, "x"); !strings.Contains(got, "\x1b") {
		t.Errorf("ui.color = always: %q", got)
	}
}
