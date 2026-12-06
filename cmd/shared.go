package cmd

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
)

func flags(name string) *flag.FlagSet { return flag.NewFlagSet(name, flag.ContinueOnError) }
func confirm(what string) error {
	fmt.Fprintf(os.Stderr, "Delete all %s? [y/N] ", what)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	if !strings.EqualFold(strings.TrimSpace(line), "y") {
		return errors.New("cancelled")
	}
	return nil
}

// Move positional arguments after flags so the documented name-first form also works.
func parse(fs *flag.FlagSet, args []string) error {
	var options, position []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			position = append(position, args[i+1:]...)
			break
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			position = append(position, a)
			continue
		}
		options = append(options, a)
		name, _, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		f := fs.Lookup(name)
		if f == nil || hasValue {
			continue
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			continue
		}
		if i+1 < len(args) {
			i++
			options = append(options, args[i])
		}
	}
	options = append(options, "--")
	return fs.Parse(append(options, position...))
}
