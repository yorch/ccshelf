package claude

import (
	"strings"
	"testing"
)

func TestWithoutEnv(t *testing.T) {
	base := []string{"A=1", "Claude_Config_Dir=x", "CLAUDE_CONFIG_DIR=y", "=C:=C:\\w", "CLAUDE_CONFIG_DIR_2=z"}
	for goos, want := range map[string]string{
		"linux":   "A=1|Claude_Config_Dir=x|=C:=C:\\w|CLAUDE_CONFIG_DIR_2=z",
		"windows": "A=1|=C:=C:\\w|CLAUDE_CONFIG_DIR_2=z",
	} {
		if got := strings.Join(withoutEnv(goos, base, "CLAUDE_CONFIG_DIR"), "|"); got != want {
			t.Errorf("%s: %q, want %q", goos, got, want)
		}
	}
}
