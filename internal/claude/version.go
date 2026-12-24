package claude

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// versionTimeout bounds `claude --version` when the context has no deadline.
const versionTimeout = 10 * time.Second

var versionPattern = regexp.MustCompile(`\b[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}(?:-[0-9A-Za-z.]{1,40})?`)

// ErrVersionFormat is matched (errors.Is) by the error of [Version] when the
// command worked but its output holds no version number.
var ErrVersionFormat = errors.New("the output holds no version number")

// Version runs the read-only `claude --version` in dir and returns the version
// number. env is the child environment (nil inherits). When ctx has no
// deadline, a 10 second timeout applies.
func Version(ctx context.Context, bin, dir string, env []string) (string, error) {
	ctx, cancel := withDefaultTimeout(ctx, versionTimeout)
	defer cancel()
	var stdout, stderr limitedBuffer
	code, err := spawnDir(ctx, dir, bin, []string{"--version"}, env, nil, &stdout, &stderr)
	if err != nil {
		return "", fmt.Errorf("claude --version: %w", err)
	}
	if code != 0 {
		return "", fmt.Errorf("claude --version exited %d: %s", code, excerpt(stderr.String(), 300))
	}
	v := versionPattern.FindString(stdout.String())
	if v == "" {
		return "", fmt.Errorf("claude --version: %w: %q", ErrVersionFormat, excerpt(stdout.String(), 80))
	}
	return v, nil
}
