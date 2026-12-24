package config

import (
	"fmt"
	"os"
)

// EnvConfigDir is the variable Claude Code reads for its configuration directory.
const EnvConfigDir = "CLAUDE_CONFIG_DIR"

// ClaudeDefaultAccount is the reserved account name for the directory that
// Claude Code uses without CLAUDE_CONFIG_DIR. An account that a configuration
// already has under this name wins, so an older configuration keeps working.
const ClaudeDefaultAccount = "claude-default"

// AccountChoice is the outcome of ResolveAccount.
type AccountChoice struct {
	// Name is the account name; empty when none or when FromEnv.
	Name string
	// Account is the configured account (zero when Name is empty).
	Account Account
	// Source is "flag", "env", "profile", "default" or "none".
	Source string
	// FromEnv is true when CLAUDE_CONFIG_DIR was already set and is honored.
	FromEnv bool
	// SetEnv is true when the launcher must set CLAUDE_CONFIG_DIR to
	// Account.ConfigDir for the child. It is never true with FromEnv.
	SetEnv bool
	// UnsetEnv is true when the launcher must remove CLAUDE_CONFIG_DIR from the
	// environment of the child, because --account names the default directory of
	// Claude Code. The variable cannot be set to that directory instead: with the
	// variable, Claude Code keeps the login and .claude.json in another place.
	UnsetEnv bool
	// OverridesEnv is true when an explicit --account replaces an existing
	// CLAUDE_CONFIG_DIR. The explicit flag wins because it is the user's
	// stated intent for this run. A Note says so, and callers should show it.
	OverridesEnv bool
	// Notes lists what the caller should tell the user: an implicit choice
	// that was ignored because CLAUDE_CONFIG_DIR is set, or an explicit
	// --account that replaced it (then OverridesEnv is also set).
	Notes []string
}

// ResolveAccount picks the account for a run. See the package documentation
// for the precedence. env may be nil (os.Getenv). For an unknown explicit
// name, ResolveAccount returns an error that lists the known account names.
func ResolveAccount(flag, profileAccount string, cfg *Config, env func(string) string) (AccountChoice, error) {
	if env == nil {
		env = os.Getenv
	}
	if cfg == nil {
		cfg = Default()
	}
	envDir := env(EnvConfigDir)
	lookup := func(name, from string) (AccountChoice, error) {
		a, ok := cfg.Accounts[name]
		if !ok && name == ClaudeDefaultAccount {
			return AccountChoice{Name: name, Source: from}, nil
		}
		if !ok {
			return AccountChoice{}, fmt.Errorf("unknown account %q from %s (known: %s). The name %s selects the default directory of Claude Code", name, from, knownList(cfg.Accounts), ClaudeDefaultAccount)
		}
		return AccountChoice{Name: name, Account: a, Source: from, SetEnv: true}, nil
	}

	if flag != "" {
		c, err := lookup(flag, "flag")
		if err != nil {
			return c, err
		}
		if envDir != "" {
			c.OverridesEnv = true
			c.UnsetEnv = !c.SetEnv
			c.Notes = append(c.Notes, fmt.Sprintf("--account %s overrides %s from the environment (an explicit flag wins over the environment)", flag, EnvConfigDir))
		}
		return c, nil
	}
	implicit, from := profileAccount, "profile"
	if implicit == "" {
		implicit, from = cfg.DefaultAccount, "default"
	}
	if envDir != "" {
		c := AccountChoice{Source: "env", FromEnv: true}
		if implicit != "" {
			c.Notes = append(c.Notes, fmt.Sprintf("%s is set. Ignoring account %q from %s", EnvConfigDir, implicit, from))
		}
		return c, nil
	}
	if implicit == "" {
		return AccountChoice{Source: "none"}, nil
	}
	return lookup(implicit, from)
}
