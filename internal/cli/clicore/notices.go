package clicore

import (
	"bytes"
	"io"
	"strings"
	"sync"
)

// Notices holds the text that a command writes to the error stream while --json
// is set. The error of a --json command is one JSON document on the error
// stream, so text around it would break a parser. After a success, Flush writes
// the text as it is. After a failure, Take gives it to the error document.
type Notices struct {
	mu  sync.Mutex
	buf bytes.Buffer
	w   io.Writer
}

// NewNotices returns Notices that Flush writes to w.
func NewNotices(w io.Writer) *Notices { return &Notices{w: w} }

// Write implements io.Writer.
func (n *Notices) Write(p []byte) (int, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.buf.Write(p)
}

// Flush writes the held text to the error stream.
func (n *Notices) Flush() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.w != nil {
		_, _ = n.buf.WriteTo(n.w)
	}
	n.buf.Reset()
}

// Take returns the held lines and forgets them. warnings are the lines that
// start with "warn:", without that word. other are the rest.
func (n *Notices) Take() (warnings, other []string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, l := range strings.Split(n.buf.String(), "\n") {
		l = strings.TrimRight(l, " \r")
		if l == "" {
			continue
		}
		if w, ok := strings.CutPrefix(l, "warn: "); ok {
			warnings = append(warnings, w)
		} else {
			other = append(other, l)
		}
	}
	n.buf.Reset()
	return warnings, other
}

// FlushNotices writes the notices that --json holds back. A command calls it
// before it gives the terminal to another program.
func (c *Context) FlushNotices() {
	if n, ok := c.Streams.Err.(*Notices); ok {
		n.Flush()
	}
}
