package clicore

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/yorch/ccshelf/internal/account"
	"github.com/yorch/ccshelf/internal/claude"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/ui"
)

// ConfigPath returns the user configuration file: --config, or the default
// location.
func (c *Context) ConfigPath() (string, error) {
	if c.G.ConfigPath != "" {
		return c.G.ConfigPath, nil
	}
	p, err := config.Path()
	if err != nil {
		return "", fmt.Errorf("locating the configuration file: %w", err)
	}
	return p, nil
}

// missingConfig says that --config names a file that does not exist.
type missingConfig struct{ path string }

// Error implements error.
func (e missingConfig) Error() string {
	return fmt.Sprintf("the --config file %s does not exist", ui.SanitizeLine(e.path))
}

// Hint says how to go on.
func (missingConfig) Hint() string {
	return "correct the --config path, or create the file with: ccshelf init (give the same --config)"
}

// ReadConfig reads the user configuration file for a command that uses its
// settings. A missing default file gives exists false, and the caller uses the
// defaults. A missing file that --config names is an error: the defaults have
// none of its sources, accounts and protected plugins, so a typo would drop
// them without a word.
func (c *Context) ReadConfig() (raw []byte, path string, exists bool, err error) {
	path, err = c.ConfigPath()
	if err != nil {
		return nil, "", false, err
	}
	// The errors of the config package already name the file.
	raw, err = config.ReadFile(path)
	switch {
	case err == nil:
		return raw, path, true, nil
	case !errors.Is(err, fs.ErrNotExist):
		return nil, "", false, err
	case c.G.ConfigPath != "":
		return nil, "", false, missingConfig{path}
	}
	return nil, path, false, nil
}

// LoadConfig reads the user configuration file. A missing default file gives
// the defaults. See ReadConfig for a missing --config file.
func (c *Context) LoadConfig() (*config.Config, string, error) {
	raw, p, exists, err := c.ReadConfig()
	if err != nil {
		return nil, "", err
	}
	if !exists {
		return config.Default(), p, nil
	}
	cfg, err := config.Parse(raw, p)
	if err != nil {
		return nil, "", invalidConfig{err}
	}
	return cfg, p, nil
}

// invalidConfig is a configuration that does not parse or validate.
type invalidConfig struct{ error }

// Unwrap returns the parse or validation error.
func (e invalidConfig) Unwrap() error { return e.error }

// Hint says how to repair the file.
func (invalidConfig) Hint() string {
	return "fix it with: ccshelf config edit (give the same --config, if you gave one)"
}

// AccountEnv resolves the account for a command that runs claude, with
// config.ResolveAccount: --account, then CLAUDE_CONFIG_DIR, then the profile
// account, then default_account. It returns the choice and the environment
// additions for the child process. Pass an empty profileAccount when no
// profile applies.
func (c *Context) AccountEnv(cfg *config.Config, profileAccount string) (config.AccountChoice, map[string]string, error) {
	choice, err := config.ResolveAccount(c.G.Account, profileAccount, cfg, c.Getenv)
	if err != nil {
		return choice, nil, ui.Usage(fmt.Errorf("account: %w", err))
	}
	extra := map[string]string{}
	if choice.SetEnv {
		list, err := account.Env(cfg, choice.Name)
		if err != nil {
			return choice, nil, fmt.Errorf("account %s: %w", choice.Name, err)
		}
		for _, e := range list {
			if k, v, ok := strings.Cut(e, "="); ok {
				extra[k] = v
			}
		}
	}
	return choice, extra, nil
}

// AccountEnviron returns the environment of a child process for the result of
// AccountEnv.
func (c *Context) AccountEnviron(choice config.AccountChoice, extra map[string]string) []string {
	base := c.Environ()
	if choice.UnsetEnv {
		base = claude.WithoutEnv(base, config.EnvConfigDir)
	}
	return claude.Env(base, extra)
}

// PrintAccountNotes prints, as warnings on the error stream, what an account
// choice ignored or overrode, so the choice is never silent.
func (c *Context) PrintAccountNotes(choice config.AccountChoice) {
	for _, n := range choice.Notes {
		fmt.Fprintln(c.Streams.Err, ui.Status(c.Mode, ui.LevelWarn, ui.Sanitize(n)))
	}
}
