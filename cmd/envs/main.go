package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

// Version is set at build time via -ldflags.
var Version = "dev"

func main() {
	os.Exit(execute(os.Args[1:]))
}

// execute runs the CLI. When --json is present, flag and usage errors that
// fire before a command runs still produce one JSON document on stdout, and
// the message is printed once on stderr. Commands that already wrote JSON
// return exitErr so this does not write a second document.
func execute(args []string) int {
	root := newRootCmd()
	root.SetArgs(args)
	jsonOn := argsRequestJSON(args)
	if jsonOn {
		// Cobra would also print the error, and main used to print it again.
		root.SilenceErrors = true
	}
	err := root.Execute()
	if err == nil {
		return 0
	}
	if ec, ok := err.(interface{ ExitCode() int }); ok {
		return ec.ExitCode()
	}
	if jsonOn {
		if werr := writeCommandError(commandFromArgs(args), err); werr != nil {
			fmt.Fprintln(os.Stderr, werr)
		}
	}
	fmt.Fprintln(os.Stderr, err)
	return 1
}

// argsRequestJSON reports whether --json was requested. The last explicit
// value wins, matching pflag. This works even when parsing itself fails.
func argsRequestJSON(args []string) bool {
	on := false
	for _, a := range args {
		switch a {
		case "--json", "--json=true", "--json=1":
			on = true
		case "--json=false", "--json=0":
			on = false
		}
	}
	return on
}

// commandFromArgs picks the JSON "command" for an error that happens before
// RunE. Known subcommands pass through; a positional project is "show".
func commandFromArgs(args []string) string {
	skipNext := false
	for _, a := range args {
		if skipNext {
			skipNext = false
			continue
		}
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "--") {
			name, _, hasValue := strings.Cut(strings.TrimPrefix(a, "--"), "=")
			if !hasValue && flagTakesValue(name) {
				skipNext = true
			}
			continue
		}
		if strings.HasPrefix(a, "-") {
			continue
		}
		switch a {
		case "list", "show", "leaks", "check", "init", "help", "completion":
			return a
		default:
			return "show"
		}
	}
	return "envs"
}

func flagTakesValue(name string) bool {
	switch name {
	case "path", "limit":
		return true
	default:
		return false
	}
}

func newRootCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "envs [project]",
		Short: "The dashboard for .env files you've lost track of",
		Long: `envs (dotenv-doctor) — a glanceable dashboard for every .env file across
your projects, with built-in git-history leak detection.

Privacy: zero network calls. Everything stays local.

Pass --json on envs, envs check, or envs leaks for one JSON document on
stdout (schema_version 1). Secret values are masked or omitted. Logs go
to stderr. Exit codes are unchanged.`,
		Version:       Version,
		SilenceUsage:  true,
		SilenceErrors: false,
		Args:          cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				return runDetail(cmd, args)
			}
			return runList(cmd, args)
		},
	}

	cmd.PersistentFlags().Bool("no-color", false, "disable colored output")
	cmd.PersistentFlags().Bool("reveal", false, "reveal masked secret values (requires confirmation)")
	cmd.PersistentFlags().Bool("json", false, "print one JSON document to stdout (schema_version 1); logs go to stderr")
	cmd.PersistentFlags().StringSlice("path", nil, "override scan path (can be repeated); skips config")

	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newDetailCmd())
	cmd.AddCommand(newLeaksCmd())
	cmd.AddCommand(newCheckCmd())
	cmd.AddCommand(newInitCmd())

	return cmd
}
