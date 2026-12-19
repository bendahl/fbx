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
	fmt.Fprintf(cmd.ErrOrStderr(), "Delete all %s? [y/N] ", what)
	line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if !strings.EqualFold(strings.TrimSpace(line), "y") {
		return errors.New("cancelled")
	}
	return nil
}

// Keep the double-dash spellings of legacy short flags out of generated help.
func hiddenBoolAlias(cmd *cobra.Command, name string, value *bool) {
	cmd.Flags().BoolVar(value, name, false, "")
	_ = cmd.Flags().MarkHidden(name)
}
