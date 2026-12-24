package clicore

import (
	"bytes"
	"slices"
	"testing"

	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/ui"
)

// The original login works only when claude does not see the directory of
// another account, so the variable must be absent and not empty.
func TestAccountEnviron(t *testing.T) {
	c := &Context{Env: &Env{Environ: func() []string { return []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=/work"} }}}
	tests := []struct {
		name   string
		choice config.AccountChoice
		extra  map[string]string
		want   []string
	}{
		{"no account keeps the environment", config.AccountChoice{}, nil, []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=/work"}},
		{"another account replaces the directory", config.AccountChoice{SetEnv: true}, map[string]string{"CLAUDE_CONFIG_DIR": "/home/me"}, []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=/home/me"}},
		{"the original login removes the directory", config.AccountChoice{UnsetEnv: true}, nil, []string{"PATH=/bin"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := c.AccountEnviron(tt.choice, tt.extra)
			slices.Sort(got)
			slices.Sort(tt.want)
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// A line reaches the user once: on the error stream after a success, or in the
// error document after a failure.
func TestNotices(t *testing.T) {
	var out bytes.Buffer
	n := NewNotices(&out)
	c := &Context{Env: &Env{Streams: ui.Streams{Err: n}}}
	_, _ = n.Write([]byte("warn: source 1 is unavailable\n"))
	if out.Len() != 0 {
		t.Fatalf("written too early: %q", out.String())
	}
	c.FlushNotices()
	c.FlushNotices()
	if got := out.String(); got != "warn: source 1 is unavailable\n" {
		t.Errorf("after a success: %q", got)
	}

	_, _ = n.Write([]byte("warn: a\r\n\nplain\nwarn: b\n"))
	warnings, other := n.Take()
	if !slices.Equal(warnings, []string{"a", "b"}) || !slices.Equal(other, []string{"plain"}) {
		t.Errorf("Take = %q, %q", warnings, other)
	}
	out.Reset()
	c.FlushNotices()
	if out.Len() != 0 {
		t.Errorf("a taken line is written again: %q", out.String())
	}
}
