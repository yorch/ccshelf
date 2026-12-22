package clicore

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/yorch/ccshelf/internal/ui"
)

// Group makes c a command group: c alone and "c help [subcommand]" print help,
// and an argument that is not a subcommand is a usage error (exit 2). Cobra does not check the
// arguments of a command that it cannot run, so without this a typo exits 0.
func Group(c *cobra.Command) *cobra.Command {
	c.Args = func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 && args[0] == "help" {
			sub, rest, err := cmd.Find(args[1:])
			if err == nil && len(rest) == 0 {
				return nil
			}
			cmd, args = sub, rest
		}
		if len(args) == 0 {
			return nil
		}
		err := ui.Usage(fmt.Errorf("unknown command %q for %q", args[0], cmd.CommandPath()))
		if cmd.SuggestionsMinimumDistance <= 0 {
			cmd.SuggestionsMinimumDistance = 2
		}
		if s := cmd.SuggestionsFor(args[0]); len(s) > 0 {
			return groupError{error: err, hint: "did you mean: " + strings.Join(s, ", ")}
		}
		return err
	}
	c.RunE = func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 { // "help", which Args checked
			sub, _, err := cmd.Find(args[1:])
			if err != nil {
				return err
			}
			cmd = sub
		}
		return cmd.Help()
	}
	return c
}

type groupError struct {
	error
	hint string
}

// Unwrap keeps the exit code of the wrapped error.
func (e groupError) Unwrap() error { return e.error }

// Hint names the nearest subcommands.
func (e groupError) Hint() string { return e.hint }
