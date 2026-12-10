package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/spf13/cobra"

	"github.com/zigamedved/dotenv-doctor/internal/classify"
	"github.com/zigamedved/dotenv-doctor/internal/discover"
	"github.com/zigamedved/dotenv-doctor/internal/framework"
	"github.com/zigamedved/dotenv-doctor/internal/git"
	"github.com/zigamedved/dotenv-doctor/internal/parse"
	"github.com/zigamedved/dotenv-doctor/internal/render"
)

// schemaVersion is the JSON contract version. Bump it only for breaking
// changes. Adding fields is compatible; consumers should ignore unknown keys.
const schemaVersion = 1

func jsonMode(cmd *cobra.Command) bool {
	v, _ := cmd.Flags().GetBool("json")
	return v
}

// writeJSON emits one indented document to stdout. HTML escaping is off so
// paths, emails, and URLs stay literal. Encode appends a trailing newline.
func writeJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

type commandErrorDoc struct {
	SchemaVersion int    `json:"schema_version"`
	Command       string `json:"command"`
	Error         string `json:"error"`
}

func writeCommandError(command string, err error) error {
	return writeJSON(commandErrorDoc{
		SchemaVersion: schemaVersion,
		Command:       command,
		Error:         err.Error(),
	})
}

type listDoc struct {
	SchemaVersion int           `json:"schema_version"`
	Command       string        `json:"command"`
	ScanPaths     []string      `json:"scan_paths"`
	Projects      []projectJSON `json:"projects"`
	Summary       listSummary   `json:"summary"`
	Error         string        `json:"error,omitempty"`
}

type listSummary struct {
	Projects    int `json:"projects"`
	Leaks       int `json:"leaks"`
	MissingKeys int `json:"missing_keys"`
}

type projectJSON struct {
	Name      string      `json:"name"`
	Dir       string      `json:"dir"`
	Framework string      `json:"framework"`
	File      string      `json:"file"`
	Keys      int         `json:"keys"`
	Missing   *int        `json:"missing"`
	Issues    []issueJSON `json:"issues"`
}

type issueJSON struct {
	Severity string `json:"severity"`
	Label    string `json:"label"`
}

func writeListJSON(paths []string, projects []discover.Project, runErr error) error {
	items := make([]projectJSON, 0, len(projects))
	totalLeaks := 0
	totalMissing := 0
	for _, p := range projects {
		fw := framework.Detect(p.Dir)
		missingN := missingKeyCount(p)
		totalMissing += missingN
		leaks := quickLeakCount(p)
		totalLeaks += leaks
		var missing *int
		if p.ExampleFile != "" {
			missing = intPtr(missingN)
		}
		items = append(items, projectJSON{
			Name:      p.Name,
			Dir:       p.Dir,
			Framework: string(fw),
			File:      primaryFile(p),
			Keys:      totalKeys(p),
			Missing:   missing,
			Issues:    issuesJSON(projectIssues(p, fw)),
		})
	}
	doc := listDoc{
		SchemaVersion: schemaVersion,
		Command:       "envs",
		ScanPaths:     absolutePaths(paths),
		Projects:      items,
		Summary: listSummary{
			Projects:    len(projects),
			Leaks:       totalLeaks,
			MissingKeys: totalMissing,
		},
	}
	if runErr != nil {
		doc.Error = runErr.Error()
	}
	return writeJSON(doc)
}

func issuesJSON(issues []render.Issue) []issueJSON {
	out := make([]issueJSON, 0, len(issues))
	for _, iss := range issues {
		out = append(out, issueJSON{Severity: iss.Severity, Label: iss.Label})
	}
	return out
}

type checkDoc struct {
	SchemaVersion int                `json:"schema_version"`
	Command       string             `json:"command"`
	OK            bool               `json:"ok"`
	Strict        bool               `json:"strict"`
	Message       string             `json:"message"`
	Problems      []checkProblemJSON `json:"problems"`
	Error         string             `json:"error,omitempty"`
}

type checkProblemJSON struct {
	Project     string   `json:"project"`
	Reason      string   `json:"reason"`
	MissingKeys []string `json:"missing_keys"`
}

func writeCheckJSON(strict bool, outcome checkOutcome, runErr error) error {
	problems := make([]checkProblemJSON, 0, len(outcome.Problems))
	for _, p := range outcome.Problems {
		problems = append(problems, checkProblemJSON{
			Project:     p.Project,
			Reason:      p.Reason,
			MissingKeys: nonNilStrings(p.MissingKeys),
		})
	}
	doc := checkDoc{
		SchemaVersion: schemaVersion,
		Command:       "check",
		OK:            runErr == nil && len(outcome.Problems) == 0,
		Strict:        strict,
		Problems:      problems,
	}
	if runErr != nil {
		doc.Error = runErr.Error()
	} else {
		doc.Message = outcome.message(strict)
	}
	return writeJSON(doc)
}

type leaksDoc struct {
	SchemaVersion int          `json:"schema_version"`
	Command       string       `json:"command"`
	Limit         int          `json:"limit"`
	Repos         []repoJSON   `json:"repos"`
	Summary       leaksSummary `json:"summary"`
	Message       string       `json:"message"`
	Error         string       `json:"error,omitempty"`
}

type leaksSummary struct {
	Leaks int `json:"leaks"`
	Repos int `json:"repos"`
}

type repoJSON struct {
	Repo                 string     `json:"repo"`
	Leaks                []leakJSON `json:"leaks"`
	Remediation          string     `json:"remediation"`
	GitHubSecretScanning string     `json:"github_secret_scanning"`
	Error                string     `json:"error,omitempty"`
}

type leakJSON struct {
	Path     string        `json:"path"`
	Commit   string        `json:"commit"`
	ShortSHA string        `json:"short_sha"`
	Date     string        `json:"date"`
	Author   string        `json:"author"`
	Subject  string        `json:"subject"`
	Findings []findingJSON `json:"findings"`
	AtHead   bool          `json:"at_head"`
}

type findingJSON struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Severity string `json:"severity"`
}

func writeLeaksJSON(scans []repoScan, limit int, runErr error) error {
	repos := make([]repoJSON, 0, len(scans))
	totalLeaks := 0
	reposWithLeaks := 0
	failed := 0
	for _, s := range scans {
		leaks := append([]git.Leak(nil), s.Leaks...)
		sort.SliceStable(leaks, func(i, j int) bool {
			if leaks[i].When != leaks[j].When {
				return leaks[i].When > leaks[j].When
			}
			if leaks[i].Path != leaks[j].Path {
				return leaks[i].Path < leaks[j].Path
			}
			return leaks[i].Commit < leaks[j].Commit
		})
		items := make([]leakJSON, 0, len(leaks))
		for _, l := range leaks {
			items = append(items, leakJSON{
				Path:     l.Path,
				Commit:   l.Commit,
				ShortSHA: l.ShortSHA,
				Date:     l.When,
				Author:   l.Author,
				Subject:  l.Subject,
				Findings: findingsJSON(l.Findings),
				AtHead:   l.StillExists,
			})
		}
		repo := repoJSON{
			Repo:                 s.Repo,
			Leaks:                items,
			GitHubSecretScanning: githubSecretScanningLink(s.Repo),
		}
		if s.Err != "" {
			repo.Error = s.Err
			failed++
		}
		if len(items) > 0 {
			totalLeaks += len(items)
			reposWithLeaks++
			// pickWorst uses scan order, matching the human report's tie break.
			repo.Remediation = git.RemediationHint(pickWorst(s.Leaks))
		}
		repos = append(repos, repo)
	}
	doc := leaksDoc{
		SchemaVersion: schemaVersion,
		Command:       "leaks",
		Limit:         limit,
		Repos:         repos,
		Summary: leaksSummary{
			Leaks: totalLeaks,
			Repos: reposWithLeaks,
		},
	}
	if runErr != nil {
		doc.Error = runErr.Error()
	} else {
		switch {
		case len(scans) == 0:
			doc.Message = leaksMsgNoRepos
		case totalLeaks == 0 && failed == 0:
			doc.Message = leaksMsgClean
		}
	}
	return writeJSON(doc)
}

// findingsJSON copies rule metadata only. Finding.Match is the raw secret
// text; human output shows the rule name, so JSON omits the match entirely.
func findingsJSON(findings []classify.Finding) []findingJSON {
	out := make([]findingJSON, 0, len(findings))
	seen := map[string]struct{}{}
	for _, f := range findings {
		if _, ok := seen[f.Rule.ID]; ok {
			continue
		}
		seen[f.Rule.ID] = struct{}{}
		out = append(out, findingJSON{
			ID:       f.Rule.ID,
			Name:     f.Rule.Name,
			Severity: f.Rule.Severity.String(),
		})
	}
	return out
}

type showDoc struct {
	SchemaVersion int              `json:"schema_version"`
	Command       string           `json:"command"`
	Project       *showProjectJSON `json:"project,omitempty"`
	Error         string           `json:"error,omitempty"`
}

type showProjectJSON struct {
	Name      string         `json:"name"`
	Dir       string         `json:"dir"`
	Framework string         `json:"framework"`
	GitRoot   string         `json:"git_root"`
	Example   string         `json:"example"`
	Files     []showFileJSON `json:"files"`
}

type showFileJSON struct {
	Name        string        `json:"name"`
	Path        string        `json:"path"`
	Keys        []showKeyJSON `json:"keys"`
	MissingKeys []string      `json:"missing_keys"`
	Error       string        `json:"error,omitempty"`
}

type showKeyJSON struct {
	Line  int        `json:"line"`
	Key   string     `json:"key"`
	Value string     `json:"value"`
	Notes []noteJSON `json:"notes"`
}

type noteJSON struct {
	Severity string `json:"severity"`
	Label    string `json:"label"`
	Alert    bool   `json:"alert"`
}

func writeShowError(err error) error {
	return writeJSON(showDoc{
		SchemaVersion: schemaVersion,
		Command:       "show",
		Error:         err.Error(),
	})
}

func writeShowJSON(p discover.Project) error {
	fw := framework.Detect(p.Dir)
	exampleKeys := exampleKeySet(p)
	files := make([]showFileJSON, 0, len(p.EnvFiles))
	for _, f := range p.EnvFiles {
		sf := showFileJSON{
			Name:        filepath.Base(f),
			Path:        f,
			Keys:        []showKeyJSON{},
			MissingKeys: []string{},
		}
		parsed, err := parse.ParseFile(f)
		if err != nil {
			sf.Error = err.Error()
			files = append(files, sf)
			continue
		}
		isExample := f == p.ExampleFile
		keys := make([]showKeyJSON, 0, len(parsed.Entries))
		for _, e := range parsed.Entries {
			// Rune mask matches Mask for ASCII and never splits a
			// multibyte character. --reveal does not apply.
			keys = append(keys, showKeyJSON{
				Line:  e.Line,
				Key:   e.Key,
				Value: parse.MaskRunes(e.Value),
				Notes: notesJSON(keyNoteList(fw, e, exampleKeys, isExample)),
			})
		}
		sf.Keys = keys
		if !isExample {
			sf.MissingKeys = nonNilStrings(missingKeys(parsed, exampleKeys))
		}
		files = append(files, sf)
	}
	example := ""
	if p.ExampleFile != "" {
		example = filepath.Base(p.ExampleFile)
	}
	return writeJSON(showDoc{
		SchemaVersion: schemaVersion,
		Command:       "show",
		Project: &showProjectJSON{
			Name:      p.Name,
			Dir:       p.Dir,
			Framework: string(fw),
			GitRoot:   p.GitRoot,
			Example:   example,
			Files:     files,
		},
	})
}

func notesJSON(notes []keyNote) []noteJSON {
	out := make([]noteJSON, 0, len(notes))
	for _, n := range notes {
		out = append(out, noteJSON{Severity: n.Severity, Label: n.Label, Alert: n.Alert})
	}
	return out
}

func intPtr(n int) *int { return &n }

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// absolutePaths makes scan_paths absolute. filepath.Abs cleans "." and
// other relative --path values; paths that are already absolute stay put.
func absolutePaths(paths []string) []string {
	if len(paths) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			out = append(out, p)
			continue
		}
		out = append(out, abs)
	}
	return out
}

// finishJSON records a command error that was already written as JSON.
// The message goes to stderr once. exitErr keeps execute from writing a
// second document and from cobra printing "Error: exit 1".
func finishJSON(err error) error {
	if err == nil {
		return nil
	}
	fmt.Fprintln(os.Stderr, err.Error())
	return cobraExit(1)
}
