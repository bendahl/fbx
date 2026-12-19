package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

func nameOrAll(all *bool) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if (*all && len(args) != 0) || (!*all && len(args) != 1) {
			return errors.New("specify one name or --all")
		}
		return nil
	}
}

func confirm(cmd *cobra.Command, what string) error {
	if !ask(cmd, bufio.NewReader(cmd.InOrStdin()), "Delete all "+what+"?") {
		return errors.New("cancelled")
	}
	return nil
}

func ask(cmd *cobra.Command, input *bufio.Reader, question string) bool {
	fmt.Fprintf(cmd.ErrOrStderr(), "%s [y/N] ", question)
	line, _ := input.ReadString('\n')
	return strings.EqualFold(strings.TrimSpace(line), "y")
}

// Keep the double-dash spellings of legacy short flags out of generated help.
func hiddenBoolAlias(cmd *cobra.Command, name string, value *bool) {
	cmd.Flags().BoolVar(value, name, false, "")
	_ = cmd.Flags().MarkHidden(name)
}
