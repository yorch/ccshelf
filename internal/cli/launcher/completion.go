package launcher

import (
	"context"
	"io"
	"slices"
	"sort"

	"github.com/spf13/cobra"

	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/profile"
	"github.com/yorch/ccshelf/internal/shellinit"
)

// completer is the type cobra takes for argument and flag completion.
type completer = func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective)

// Completion reads local data only: it fetches nothing, asks nothing and writes
// nothing. An error gives no candidates.

func candidates(names []string) ([]string, cobra.ShellCompDirective) {
	sort.Strings(names)
	return slices.Compact(names), cobra.ShellCompDirectiveNoFileComp
}

// completeProfiles offers the profile names of the local directory sources (and
// of a trusted project folder). personalOnly limits it to your own profiles.
func (l *launcher) completeProfiles(ctx context.Context, personalOnly bool) []string {
	var sources []profile.Source
	if personalOnly {
		dir, err := profile.PersonalDir()
		if err != nil {
			return nil
		}
		sources = []profile.Source{profile.DirSource(profile.KindPersonal, dir)}
	} else {
		cc, err := l.get()
		if err != nil {
			return nil
		}
		// Warnings would corrupt the completion output of the shell.
		env := *cc.Env
		env.Streams.Err = io.Discard
		quiet := *cc
		quiet.Env = &env
		if ctx == nil {
			ctx = context.Background()
		}
		s, err := l.open(ctx, &quiet, false)
		if err != nil {
			return nil
		}
		sources = s.sources
	}
	var out []string
	for _, src := range sources {
		names, err := src.Names()
		if err != nil {
			continue
		}
		for _, n := range names {
			// A file name can hold anything. Only valid names are printed.
			if shellinit.ValidProfileName(n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// profileArgs completes the first max positional arguments with profile names.
func (l *launcher) profileArgs(max int, personalOnly bool) completer {
	return func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		if len(args) >= max {
			// The later arguments of run are for claude: leave them to the shell.
			return nil, cobra.ShellCompDirectiveDefault
		}
		return candidates(l.completeProfiles(cmd.Context(), personalOnly))
	}
}

// CompleteAccounts completes the names of the configured accounts for the
// --account flag. When there are any, it adds config.ClaudeDefaultAccount.
func CompleteAccounts(get clicore.Provider) completer { return completeAccounts(get, true) }

func completeAccounts(get clicore.Provider, reserved bool) completer {
	return func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		cc, err := get()
		if err != nil {
			return candidates(nil)
		}
		cfg, _, err := cc.LoadConfig()
		if err != nil {
			return candidates(nil)
		}
		var names []string
		for n := range cfg.Accounts {
			if config.ValidAccountName(n) {
				names = append(names, n)
			}
		}
		if reserved && len(names) > 0 && !slices.Contains(names, config.ClaudeDefaultAccount) {
			names = append(names, config.ClaudeDefaultAccount)
		}
		return candidates(names)
	}
}

// addCompletions binds the name completion to the commands that take a name.
func (l *launcher) addCompletions(cmds []*cobra.Command) {
	all := func(cmd *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return candidates(l.completeProfiles(cmd.Context(), false))
	}
	for _, c := range cmds {
		switch c.Name() {
		case "run", "dry-run", "show", "trust":
			c.ValidArgsFunction = l.profileArgs(1, false)
		case "diff":
			c.ValidArgsFunction = l.profileArgs(2, false)
		case "edit":
			c.ValidArgsFunction = l.profileArgs(1, true)
		case "new":
			_ = c.RegisterFlagCompletionFunc("from", all)
		case "shell-init":
			_ = c.RegisterFlagCompletionFunc("profile", all)
		case "account":
			for _, sub := range c.Commands() {
				if sub.Name() == "rm" {
					sub.ValidArgsFunction = func(cmd *cobra.Command, args []string, s string) ([]string, cobra.ShellCompDirective) {
						if len(args) > 0 {
							return candidates(nil)
						}
						return completeAccounts(l.get, false)(cmd, args, s)
					}
				}
			}
		}
	}
}
