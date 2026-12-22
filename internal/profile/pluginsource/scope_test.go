package pluginsource

import (
	"context"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/claude"
)

func TestPrepareWithOneRowPerScope(t *testing.T) {
	row := func(scope string, enabled bool) claude.Plugin {
		return claude.Plugin{ID: "a@b", Scope: scope, Enabled: enabled, InstallPath: t.TempDir(), Version: scope}
	}
	for name, tt := range map[string]struct {
		rows          []claude.Plugin
		version, fail string
	}{
		"project before user":        {[]claude.Plugin{row("project", true), row("user", true)}, "user", ""},
		"local before managed":       {[]claude.Plugin{row("local", true), row("managed", true)}, "managed", ""},
		"user before project":        {[]claude.Plugin{row("user", true), row("project", true)}, "user", ""},
		"project only":               {[]claude.Plugin{row("project", true)}, "", `scope "project"`},
		"project and disabled user":  {[]claude.Plugin{row("project", true), row("user", false)}, "", "not enabled"},
		"disabled user then project": {[]claude.Plugin{row("user", false), row("project", true)}, "", "not enabled"},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := New(Options{Plugin: "a@b", Installed: list(tt.rows...)})
			if err != nil {
				t.Fatal(err)
			}
			err = s.Prepare(context.Background())
			if tt.fail != "" {
				if err == nil || !strings.Contains(err.Error(), tt.fail) {
					t.Fatalf("err = %v, want %q", err, tt.fail)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if s.Ref() != tt.version {
				t.Errorf("used the row of scope %q, want %q", s.Ref(), tt.version)
			}
		})
	}
}
