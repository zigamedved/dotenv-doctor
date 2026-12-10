package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/zigamedved/dotenv-doctor/internal/discover"
	"github.com/zigamedved/dotenv-doctor/internal/parse"
	"github.com/zigamedved/dotenv-doctor/internal/render"
)

const (
	checkMsgNoProjects = "ok — no projects with .env.example to check"
	checkMsgInSync     = "ok — every project is in sync with its .env.example"
)

func newCheckCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "check",
		Short: "CI-friendly: exit non-zero if any project is missing keys vs .env.example",
		Long: `Designed to be a pre-commit/CI check. Walks the same scan paths as the
dashboard, but only inspects projects that have a .env.example. For each
such project, ensures every key in .env.example is present in at least one
non-example .env file in the same directory.

Exit codes:
  0 — all projects are in sync
  1 — at least one project is missing keys
  2 — internal error

--json prints this result as one JSON document on stdout (schema_version 1).
Logs go to stderr. Exit codes stay the same. Secret values are never printed.`,
		RunE:          runCheck,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	cmd.Flags().Bool("strict", false, "in strict mode, also fail when a project has no .env.example")
	return cmd
}

func runCheck(cmd *cobra.Command, _ []string) error {
	noColor, _ := cmd.Flags().GetBool("no-color")
	strict, _ := cmd.Flags().GetBool("strict")
	asJSON := jsonMode(cmd)
	theme := render.DefaultTheme(noColor || !render.IsTTY())

	projects, _, err := resolveProjects(cmd)
	if err != nil {
		// We use exit code 2 for internal errors. cobra would exit with 1
		// otherwise; we want this distinction for CI consumers.
		if asJSON {
			if werr := writeCheckJSON(strict, checkOutcome{}, err); werr != nil {
				fmt.Fprintln(os.Stderr, werr)
			}
			fmt.Fprintln(os.Stderr, err.Error())
		} else {
			fmt.Println(theme.Bad.Render("! " + err.Error()))
		}
		return cobraExit(2)
	}

	outcome := collectCheckProblems(projects, strict)
	if asJSON {
		if werr := writeCheckJSON(strict, outcome, nil); werr != nil {
			fmt.Fprintln(os.Stderr, werr)
			return cobraExit(2)
		}
		if len(outcome.Problems) > 0 {
			return cobraExit(1)
		}
		return nil
	}

	if len(outcome.Problems) == 0 {
		if !outcome.Checked && !strict {
			fmt.Println(theme.Muted.Render(checkMsgNoProjects))
			return nil
		}
		fmt.Println(theme.OK.Render("● " + checkMsgInSync))
		return nil
	}

	for _, pr := range outcome.Problems {
		fmt.Printf("%s  %s — %s\n",
			theme.Bad.Render("FAIL"),
			theme.Accent.Render(pr.Project),
			pr.Reason,
		)
	}
	return cobraExit(1)
}

type checkProblem struct {
	Project     string
	Reason      string
	MissingKeys []string
}

type checkOutcome struct {
	Problems []checkProblem
	Checked  bool
}

func (o checkOutcome) message(strict bool) string {
	if len(o.Problems) > 0 {
		return ""
	}
	// Match the human branch: strict with nothing to inspect still reports
	// in sync, because the "no projects" line is only for the non-strict case.
	if !o.Checked && !strict {
		return checkMsgNoProjects
	}
	return checkMsgInSync
}

func collectCheckProblems(projects []discover.Project, strict bool) checkOutcome {
	var out checkOutcome
	for _, p := range projects {
		if p.ExampleFile == "" {
			if strict {
				out.Problems = append(out.Problems, checkProblem{
					Project:     p.Name,
					Reason:      "no .env.example",
					MissingKeys: []string{},
				})
			}
			continue
		}
		out.Checked = true

		example, err := parse.ParseFile(p.ExampleFile)
		if err != nil {
			out.Problems = append(out.Problems, checkProblem{
				Project:     p.Name,
				Reason:      fmt.Sprintf("parse %s: %v", filepath.Base(p.ExampleFile), err),
				MissingKeys: []string{},
			})
			continue
		}
		have := map[string]struct{}{}
		for _, f := range p.EnvFiles {
			if f == p.ExampleFile {
				continue
			}
			parsed, err := parse.ParseFile(f)
			if err != nil {
				continue
			}
			for _, e := range parsed.Entries {
				have[e.Key] = struct{}{}
			}
		}
		var missing []string
		for _, e := range example.Entries {
			if _, ok := have[e.Key]; !ok {
				missing = append(missing, e.Key)
			}
		}
		sort.Strings(missing)
		if len(missing) > 0 {
			out.Problems = append(out.Problems, checkProblem{
				Project:     p.Name,
				Reason:      fmt.Sprintf("missing %d key(s): %s", len(missing), strings.Join(missing, ", ")),
				MissingKeys: missing,
			})
		}
	}
	return out
}

// cobraExit returns an error that will cause cobra to exit with the given code.
// We don't call os.Exit directly so tests can capture behavior.
type exitErr struct{ code int }

func (e exitErr) Error() string { return fmt.Sprintf("exit %d", e.code) }
func (e exitErr) ExitCode() int { return e.code }

func cobraExit(code int) error { return exitErr{code: code} }
