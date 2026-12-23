package cobrahelp

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// Execute runs root like root.Execute, and also fails on an unknown subcommand
// of a group. Cobra reports an unknown command only directly under root: for
// "tool items nosuch" it prints the help of "tool items" on stdout and returns
// no error, so a script takes the help page for the answer.
//
// A group that has its own help function or its own Run is left alone. The
// caller prints the returned error, also when root does not silence errors.
func Execute(root *cobra.Command) error {
	var unknown error
	help := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		// Without args the help was asked for ("tool help items").
		if err := unknownSubcommand(cmd); err != nil && len(args) > 0 {
			unknown = err
			return
		}
		help(cmd, args)
	})
	defer root.SetHelpFunc(help)

	if err := root.Execute(); err != nil {
		return err
	}
	return unknown
}

// ExecuteContext is Execute for a tool that passes a context to its commands.
func ExecuteContext(ctx context.Context, root *cobra.Command) error {
	root.SetContext(ctx)
	return Execute(root)
}

// unknownSubcommand returns an error when the help of a group is about to be
// printed because of a word after its name, not because the caller asked.
func unknownSubcommand(cmd *cobra.Command) error {
	args := cmd.Flags().Args()
	if cmd.Runnable() || !cmd.HasSubCommands() || len(args) == 0 || cmd.Flags().Changed("help") {
		return nil
	}
	var names []string
	for _, sub := range cmd.Commands() {
		if sub.IsAvailableCommand() {
			names = append(names, sub.Name())
		}
	}
	return fmt.Errorf("unknown command %q for %q; it has: %s", args[0], cmd.CommandPath(), strings.Join(names, ", "))
}
