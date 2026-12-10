# dotenv-doctor

**The dashboard for `.env` files you've lost track of — with built-in leak detection.**

![demo](assets/demo.gif)

Every developer has 20 `.env` files scattered across projects, zero idea what's in them,
and a recurring fear they committed one to git. `envs` gives you a port-whisperer-style
table of every project, every key, and every leak — in one local, dependency-free CLI.

```text
$ envs

╭──────────────────────────────────────────────────╮
│  envs · dotenv-doctor                            │
│  the .env files you've lost track of             │
╰──────────────────────────────────────────────────╯

┌──────────────┬───────────┬──────┬──────┬─────────┬────────────────────────────────┐
│ PROJECT      │ FRAMEWORK │ FILE │ KEYS │ MISSING │ ISSUES                         │
├──────────────┼───────────┼──────┼──────┼─────────┼────────────────────────────────┤
│ frontend     │ Next.js   │ .env │ 14   │ 2       │ ! AWS_SECRET committed once    │
│ backend-api  │ Express   │ .env │ 31   │ 0       │ —                              │
│ scratch      │ —         │ .env │ 8    │ —       │ no .env.example                │
│ side-project │ Next.js   │ .env │ 22   │ 5       │ ! exposed secret in client     │
└──────────────┴───────────┴──────┴──────┴─────────┴────────────────────────────────┘

  4 projects  ·  1 leak  ·  7 missing keys  ·  envs <project> for detail
```

## Install

```bash
# macOS / Linux via Homebrew
brew install zigamedved/tap/dotenv-doctor

# any platform with Go
go install github.com/zigamedved/dotenv-doctor/cmd/envs@latest
```

## Usage

```bash
envs                       # the dashboard
envs <project>             # detail view: every key, masked, with notes
envs leaks                 # scan git history for committed .env files
envs check                 # CI-friendly: exit 1 if any project missing keys vs .env.example
envs init                  # one-time setup wizard
envs --json                # dashboard as one JSON document
envs check --json          # same check, for scripts and CI
envs leaks --json          # same leak scan, for scripts and CI
```

### `envs leaks` — the moment everyone shares

```text
$ envs leaks

▾ /Users/me/code/frontend
┌──────┬─────────┬────────────┬───────────────────────────┬──────────────────────┬──────────┐
│ PATH │ COMMIT  │ DATE       │ AUTHOR                    │ FINDINGS             │ AT HEAD  │
├──────┼─────────┼────────────┼───────────────────────────┼──────────────────────┼──────────┤
│ .env │ a3f2b91 │ 2024-03-12 │ me <me@example.com>       │ AWS Access Key ID    │ no       │
└──────┴─────────┴────────────┴───────────────────────────┴──────────────────────┴──────────┘
  remediation:
    File is no longer at HEAD but remains in history.
      Rotate the leaked credentials immediately.
      Rewrite history: git filter-repo --path .env --invert-paths
  GitHub secret scanning: https://github.com/me/frontend/security/secret-scanning
```

## What it actually does

- **Discovers** every `.env`-style file under your scan paths (skipping
  `node_modules`, `.git`, `vendor`, `dist`, `build`, etc.) up to a configurable depth.
- **Parses** them — handles quoted values, multiline strings, escapes, `export` prefixes,
  and trailing comments.
- **Classifies** values against a curated set of secret patterns (AWS, GitHub, Stripe,
  OpenAI, Anthropic, Google, Slack, Discord, Twilio, JWTs, PEM headers, ...).
- **Detects frameworks** from `package.json` / `requirements.txt` / `manage.py` and
  flags secrets exposed in `NEXT_PUBLIC_*` / `VITE_*` / `REACT_APP_*` — the most
  common production footgun.
- **Walks git history** with pure-Go go-git (no system git binary needed) to find
  any `.env` ever committed, with the commit SHA, author, and remediation steps.
- **Compares** against `.env.example` to flag missing keys per project, suitable
  for CI via `envs check`.

## Privacy

- **Zero network calls.** Ever. Everything stays local.
- **Mask by default.** Values display as `AW••••••••EY`. Unmasking via `--reveal`
  requires you to type the project name as confirmation.
- **Read-only v0.1.** No writes anywhere except `~/.config/envs/config.toml`,
  and only via the explicit `envs init` wizard.
- **No telemetry.** None. Audit the source — it's small.

## Comparison

|                            | dotenv-doctor      | gitleaks       | dotenv-linter  | Doppler / Phase |
| -------------------------- | ------------------ | -------------- | -------------- | --------------- |
| Glanceable dashboard       | yes                | no             | no             | yes (web)       |
| Built for developers       | yes                | security teams | yes            | yes             |
| Leak detection in history  | yes                | yes (deeper)   | no             | n/a             |
| Framework-aware exposure   | yes                | no             | no             | partial         |
| Replaces `.env` files      | no                 | no             | no             | yes             |
| Local-only / no account    | yes                | yes            | yes            | no (paid SaaS)  |
| Single static binary       | yes                | yes            | yes            | no              |

`dotenv-doctor` fills the gap between "security scanner" and "secret manager":
a friendly developer dashboard for the `.env` files you actually have.

## Configuration

Optional. Stored at `~/.config/envs/config.toml` (or `$XDG_CONFIG_HOME/envs/config.toml`):

```toml
scan_paths = ["~/code", "~/work"]
max_depth  = 4
skip_dirs  = ["legacy-monorepo"]
```

If no config exists and you run `envs` from outside a git project, the
`init` wizard runs automatically.

## CI usage

```yaml
# .github/workflows/check-envs.yml
- run: |
    go install github.com/zigamedved/dotenv-doctor/cmd/envs@latest
    envs check --path . --strict
```

Exit codes:

- `0` — all projects in sync with their `.env.example`
- `1` — at least one project is missing keys
- `2` — internal error

`envs check --json` prints that same result as one JSON document. See [JSON output](#json-output).

## JSON output

`envs`, `envs check`, and `envs leaks` accept `--json` (so does `envs <project>` / `envs show`). The contract:

- stdout is a single JSON document, indented by two spaces, with a trailing newline. `schema_version` is the number `1` and the first key.
- Progress and other logs go to stderr. `envs leaks --json` writes a `scanning <repo>` line per repository there.
- Exit codes are unchanged. `envs check` is still the command that fails the build (`0` / `1` / `2`). `envs` and `envs leaks` exit `0` after a successful scan, including when they find leaks, and `1` on an internal error.
- Secret values are never printed. `envs` and `envs check` do not include values at all. `envs leaks` findings are the rule id, name, and severity — the matched text is omitted. `envs <project>` masks values in the same shape as the terminal, counted in Unicode code points: empty stays empty, four or fewer runes become bullets, otherwise the first two runes, up to eight `•`, and the last two. Counting runes keeps the document valid UTF-8. The terminal mask is unchanged and still counts bytes. `--reveal` does not unmask JSON and does not prompt.
- Key order is stable. Adding fields is compatible; bump `schema_version` only for a breaking change. Ignore unknown keys.
- `envs init` does not support `--json` (it is interactive). With no config, no `--path`, and the working directory at `$HOME`, `--json` returns an error document instead of starting the setup wizard.
- If `--json` is set and flag parsing or argument checks fail (unknown flag, invalid value, missing argument), stdout is still one JSON document (`schema_version`, `command`, `error`) and the message is printed once on stderr. The exit code is `1`.

`scan_paths`, project directories, and other paths in the document are absolute, including when `--path` was relative. `missing` is a number when the project has a `.env.example` and `null` when it does not. On the dashboard, `summary.leaks` counts `.env` files tracked at `HEAD` only; the full history walk is `envs leaks`.

### `envs --json`

```json
{
  "schema_version": 1,
  "command": "envs",
  "scan_paths": ["/code"],
  "projects": [
    {
      "name": "frontend",
      "dir": "/code/frontend",
      "framework": "Next.js",
      "file": ".env",
      "keys": 14,
      "missing": 2,
      "issues": [
        {"severity": "high", "label": "exposed secret in client bundle"}
      ]
    }
  ],
  "summary": {"projects": 1, "leaks": 0, "missing_keys": 2}
}
```

`framework` is an empty string when undetected. `issues[].severity` is `high`, `medium`, or `low`. An internal error adds `"error"` and still exits `1`.

### `envs check --json`

```json
{
  "schema_version": 1,
  "command": "check",
  "ok": false,
  "strict": false,
  "message": "",
  "problems": [
    {
      "project": "frontend",
      "reason": "missing 2 key(s): API_URL, DATABASE_URL",
      "missing_keys": ["API_URL", "DATABASE_URL"]
    }
  ]
}
```

`message` is `ok — every project is in sync with its .env.example` or `ok — no projects with .env.example to check` when `ok` is true, and `""` when it is not. `problems` is `[]` on success. An internal error sets `ok` to false, adds `"error"`, and exits `2`. `--strict` also reports projects that have no `.env.example` (`reason` is `no .env.example`, `missing_keys` is `[]`).

### `envs leaks --json`

```json
{
  "schema_version": 1,
  "command": "leaks",
  "limit": 5000,
  "repos": [
    {
      "repo": "/code/frontend",
      "leaks": [
        {
          "path": ".env",
          "commit": "a3f2b91c0d4e5f67890123456789abcdef01234567",
          "short_sha": "a3f2b91",
          "date": "2024-03-12",
          "author": "me <me@example.com>",
          "subject": "add env",
          "findings": [
            {"id": "aws-access-key-id", "name": "AWS Access Key ID", "severity": "high"}
          ],
          "at_head": false
        }
      ],
      "remediation": "File is no longer at HEAD but remains in history.\n  Rotate the leaked credentials immediately.\n  Rewrite history: git filter-repo --path .env --invert-paths\n  Or use BFG: bfg --delete-files .env",
      "github_secret_scanning": "https://github.com/me/frontend/security/secret-scanning"
    }
  ],
  "summary": {"leaks": 1, "repos": 1},
  "message": ""
}
```

`repos` lists every repository that was scanned. `summary.repos` counts only repositories that have at least one leak. Leaks are ordered by date descending. `message` is `No git repos found in scan paths.` or `No committed .env files found in history. You're clean.` when there is nothing to report. `github_secret_scanning` is empty when `origin` is not a GitHub remote. A scan error sets `error` on that repo and is also printed to stderr.

### `envs <project> --json`

Same document as `envs show <project> --json`. `command` is `"show"`. Each key's `value` is masked. `notes` use `severity`, `label`, and `alert` (`alert` is true when the terminal would print the note as a failure).

### GitHub Actions

```yaml
name: env check
on: [push, pull_request]
jobs:
  envs:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version: "1.25"
      - name: Install dotenv-doctor
        run: go install github.com/zigamedved/dotenv-doctor/cmd/envs@latest
      - name: Check .env files against examples
        run: envs check --path . --strict --json > "$GITHUB_WORKSPACE/env-check.json"
      - name: Upload the report
        if: always()
        uses: actions/upload-artifact@v4
        with:
          name: env-check
          path: env-check.json
```

The redirect keeps stdout as the JSON document, so a missing-key failure still fails the step (exit `1`). Read it with `jq`, for example `jq -r '.problems[] | "\(.project): \(.reason)"' env-check.json`.

To archive history leaks without failing the job on findings (that command exits `0` when the scan itself succeeds):

```yaml
- name: Record git-history leaks
  run: envs leaks --path . --json > "$GITHUB_WORKSPACE/env-leaks.json"
```

### pre-commit

A hook that blocks the commit when keys are missing. stdout is the JSON report; a non-zero exit aborts the commit.

```bash
#!/bin/sh
# .git/hooks/pre-commit
envs check --path . --strict --json
```

The same check as a local [pre-commit](https://pre-commit.com) hook:

```yaml
# .pre-commit-config.yaml
repos:
  - repo: local
    hooks:
      - id: dotenv-doctor
        name: dotenv-doctor check
        entry: envs check --path . --strict --json
        language: system
        pass_filenames: false
        always_run: true
```

## Development

```bash
git clone https://github.com/zigamedved/dotenv-doctor.git
cd dotenv-doctor
go build ./...
go test ./...
```

The codebase is small and well-tested (~65 unit tests across the parsing,
discovery, classification, and git modules). PRs welcome — keep the rule set
curated and the scope narrow.

## License

MIT. See [LICENSE](LICENSE).
