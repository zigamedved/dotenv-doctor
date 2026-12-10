package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/zigamedved/dotenv-doctor/internal/classify"
	"github.com/zigamedved/dotenv-doctor/internal/parse"
)

// Sentinel values planted only in .env values. JSON output must never contain
// them, including under --reveal. They are fake; none is a live credential.
const (
	secretAWS    = "AKIATESTSECRETKEY999"
	secretStripe = "sk_live_CLIENTSENTINELVALUE99xxxx"
	secretPlain  = "super-secret-db-password-value"
	secretShort  = "s3cr"
	secretDB     = "postgres://localhost/app"
)

func secretFixtures() []string {
	return []string{secretAWS, secretStripe, secretPlain, secretShort, secretDB}
}

func TestSchemaVersion(t *testing.T) {
	if schemaVersion != 1 {
		t.Fatalf("schemaVersion constant = %d, want 1", schemaVersion)
	}
	dir := writeFixture(t)
	synced := writeSyncedProject(t)
	none := writeNoExample(t)

	cases := []struct {
		name string
		args []string
	}{
		{"envs", []string{"--json", "--path", dir}},
		{"list", []string{"list", "--json", "--path", dir}},
		{"check", []string{"check", "--json", "--path", dir}},
		{"check-ok", []string{"check", "--json", "--path", synced}},
		{"check-none", []string{"check", "--json", "--path", none}},
		{"leaks", []string{"leaks", "--json", "--path", dir}},
		{"show", []string{"show", "frontend", "--json", "--path", dir}},
		{"project", []string{"frontend", "--json", "--path", dir}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stdout, _, _ := runCLI(t, tc.args...)
			assertSchemaV1(t, stdout)
		})
	}

	cfg := filepath.Join(t.TempDir(), "bad.toml")
	if err := os.WriteFile(cfg, []byte("scan_paths = [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, _, code := runCLIConfig(t, cfg, "check", "--json")
	if code != 2 {
		t.Fatalf("internal error exit = %d, want 2\n%s", code, stdout)
	}
	assertSchemaV1(t, stdout)
	var doc checkDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.OK || doc.Error == "" {
		t.Fatalf("internal error document = %+v", doc)
	}
}

func TestGoldenJSON(t *testing.T) {
	dir := writeFixture(t)
	cases := []struct {
		name string
		args []string
		code int
	}{
		{name: "envs.json", args: []string{"--json", "--path", dir}, code: 0},
		{name: "check.json", args: []string{"check", "--json", "--path", dir}, code: 1},
		{name: "leaks.json", args: []string{"leaks", "--json", "--path", dir}, code: 0},
		{name: "show.json", args: []string{"show", "frontend", "--json", "--path", dir}, code: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stdout, _, code := runCLI(t, tc.args...)
			if code != tc.code {
				t.Fatalf("exit %d, want %d\n%s", code, tc.code, stdout)
			}
			got := normalizePaths(stdout, dir)
			again, _, code2 := runCLI(t, tc.args...)
			if code2 != tc.code || normalizePaths(again, dir) != got {
				t.Fatal("JSON output is not deterministic")
			}
			assertNoSecrets(t, got, secretFixtures())
			compareGolden(t, tc.name, got)
		})
	}
}

func TestJSONAliasesMatch(t *testing.T) {
	dir := writeFixture(t)
	dash, _, code := runCLI(t, "--json", "--path", dir)
	if code != 0 {
		t.Fatalf("envs --json exit %d\n%s", code, dash)
	}
	list, _, code := runCLI(t, "list", "--json", "--path", dir)
	if code != 0 {
		t.Fatalf("envs list --json exit %d\n%s", code, list)
	}
	if dash != list {
		t.Fatalf("envs --json and envs list --json differ\n%s\n%s", dash, list)
	}
	show, _, code := runCLI(t, "show", "frontend", "--json", "--path", dir)
	if code != 0 {
		t.Fatalf("show exit %d\n%s", code, show)
	}
	project, _, code := runCLI(t, "frontend", "--json", "--path", dir)
	if code != 0 {
		t.Fatalf("project exit %d\n%s", code, project)
	}
	if show != project {
		t.Fatalf("envs show and envs <project> JSON differ\n%s\n%s", show, project)
	}
}

func TestJSONOmitsRawSecrets(t *testing.T) {
	dir := writeFixture(t)
	cases := [][]string{
		{"--json", "--path", dir},
		{"list", "--json", "--path", dir},
		{"check", "--json", "--path", dir},
		{"check", "--json", "--strict", "--path", dir},
		{"leaks", "--json", "--path", dir},
		{"show", "frontend", "--json", "--path", dir},
		{"frontend", "--json", "--path", dir},
		{"show", "frontend", "--json", "--reveal", "--path", dir},
		{"frontend", "--json", "--reveal", "--path", dir},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			stdout, stderr, _ := runCLI(t, args...)
			assertSchemaV1(t, stdout)
			assertNoSecrets(t, stdout, secretFixtures())
			assertNoSecrets(t, stderr, secretFixtures())
		})
	}
}

func TestShowJSONMasksLikeHuman(t *testing.T) {
	dir := writeFixture(t)
	plain, _, code := runCLI(t, "show", "frontend", "--json", "--path", dir)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, plain)
	}
	revealed, _, code := runCLI(t, "show", "frontend", "--json", "--reveal", "--path", dir)
	if code != 0 {
		t.Fatalf("reveal exit %d\n%s", code, revealed)
	}
	if plain != revealed {
		t.Fatalf("--reveal changed JSON output\nwithout:\n%s\nwith:\n%s", plain, revealed)
	}

	var doc showDoc
	if err := json.Unmarshal([]byte(plain), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Project == nil {
		t.Fatal("missing project")
	}
	got := map[string]string{}
	for _, f := range doc.Project.Files {
		if f.Name != ".env" {
			continue
		}
		for _, k := range f.Keys {
			got[k.Key] = k.Value
		}
	}
	want := map[string]string{
		"AWS_ACCESS_KEY_ID":      parse.Mask(secretAWS),
		"NEXT_PUBLIC_STRIPE_KEY": parse.Mask(secretStripe),
		"PLAIN_SECRET":           parse.Mask(secretPlain),
		"PIN":                    parse.Mask(secretShort),
		"DATABASE_URL":           parse.Mask(secretDB),
		"NEXT_PUBLIC_API_URL":    parse.Mask("https://example.com"),
	}
	for key, masked := range want {
		if got[key] != masked {
			t.Errorf("%s = %q, want mask %q", key, got[key], masked)
		}
		if got[key] == "" {
			t.Errorf("%s missing from JSON", key)
		}
	}
}

func TestFindingsJSONDropsMatch(t *testing.T) {
	findings := classify.ClassifyText(secretAWS + "\n" + secretStripe)
	if len(findings) < 2 {
		t.Fatalf("expected classifier hits, got %d", len(findings))
	}
	raw, err := json.Marshal(findingsJSON(findings))
	if err != nil {
		t.Fatal(err)
	}
	assertNoSecrets(t, string(raw), []string{secretAWS, secretStripe})
	if strings.Contains(string(raw), `"match"`) {
		t.Fatalf("findings JSON includes match: %s", raw)
	}
}

func TestCheckJSONExitCodes(t *testing.T) {
	dir := writeFixture(t)

	stdout, stderr, code := runCLI(t, "check", "--json", "--path", dir)
	if code != 1 {
		t.Fatalf("missing keys exit = %d, want 1\n%s", code, stdout)
	}
	if stderr != "" {
		t.Fatalf("check --json stderr = %q, want empty", stderr)
	}
	var failed checkDoc
	if err := json.Unmarshal([]byte(stdout), &failed); err != nil {
		t.Fatal(err)
	}
	if failed.OK || failed.Strict || len(failed.Problems) != 2 {
		t.Fatalf("doc = %+v", failed)
	}
	if failed.Problems[0].Project != "backend" || failed.Problems[1].Project != "frontend" {
		t.Fatalf("problem order = %+v", failed.Problems)
	}

	stdout, _, code = runCLI(t, "check", "--json", "--strict", "--path", dir)
	if code != 1 {
		t.Fatalf("strict exit = %d, want 1\n%s", code, stdout)
	}
	var strict checkDoc
	if err := json.Unmarshal([]byte(stdout), &strict); err != nil {
		t.Fatal(err)
	}
	if !strict.Strict || len(strict.Problems) != 3 || strict.Problems[2].Reason != "no .env.example" {
		t.Fatalf("strict doc = %+v", strict)
	}

	synced := writeSyncedProject(t)
	stdout, _, code = runCLI(t, "check", "--json", "--path", synced)
	if code != 0 {
		t.Fatalf("in sync exit = %d, want 0\n%s", code, stdout)
	}
	var okDoc checkDoc
	if err := json.Unmarshal([]byte(stdout), &okDoc); err != nil {
		t.Fatal(err)
	}
	if !okDoc.OK || okDoc.Message != checkMsgInSync || len(okDoc.Problems) != 0 {
		t.Fatalf("ok doc = %+v", okDoc)
	}

	none := writeNoExample(t)
	stdout, _, code = runCLI(t, "check", "--json", "--path", none)
	if code != 0 {
		t.Fatalf("no example exit = %d, want 0\n%s", code, stdout)
	}
	var empty checkDoc
	if err := json.Unmarshal([]byte(stdout), &empty); err != nil {
		t.Fatal(err)
	}
	if !empty.OK || empty.Message != checkMsgNoProjects {
		t.Fatalf("empty doc = %+v", empty)
	}
}

func TestHumanOutputStaysText(t *testing.T) {
	dir := writeFixture(t)
	stdout, _, code := runCLI(t, "check", "--path", dir)
	if code != 1 {
		t.Fatalf("exit %d\n%s", code, stdout)
	}
	for _, want := range []string{"FAIL", "backend", "REDIS_URL", "frontend", "API_TOKEN"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("human check missing %q\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "schema_version") || strings.HasPrefix(strings.TrimSpace(stdout), "{") {
		t.Fatalf("human check printed JSON:\n%s", stdout)
	}
	assertNoSecrets(t, stdout, secretFixtures())

	stdout, _, code = runCLI(t, "--path", dir)
	if code != 0 {
		t.Fatalf("envs exit %d\n%s", code, stdout)
	}
	if strings.Contains(stdout, "schema_version") {
		t.Fatalf("human dashboard printed JSON:\n%s", stdout)
	}
	assertNoSecrets(t, stdout, secretFixtures())

	stdout, stderr, code := runCLI(t, "leaks", "--path", dir)
	if code != 0 {
		t.Fatalf("leaks exit %d\n%s", code, stdout)
	}
	if !strings.Contains(stdout, "AWS Access Key ID") && !strings.Contains(stdout, "FINDINGS") {
		t.Fatalf("human leaks missing report:\n%s", stdout)
	}
	if strings.Contains(stdout, "schema_version") {
		t.Fatalf("human leaks printed JSON:\n%s", stdout)
	}
	assertNoSecrets(t, stdout, secretFixtures())
	assertNoSecrets(t, stderr, secretFixtures())

	stdout, _, code = runCLI(t, "show", "frontend", "--path", dir)
	if code != 0 {
		t.Fatalf("show exit %d\n%s", code, stdout)
	}
	assertNoSecrets(t, stdout, secretFixtures())
	if !strings.Contains(stdout, parse.Mask(secretAWS)) {
		t.Fatalf("human show did not mask AWS key:\n%s", stdout)
	}
}

func TestInitRejectsJSON(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "should-not-exist.toml")
	stdout, stderr, code := runCLIConfig(t, cfg, "init", "--json")
	if code == 0 {
		t.Fatal("expected init --json to fail")
	}
	assertSchemaV1(t, stdout)
	if !strings.Contains(stdout, "not supported") {
		t.Fatalf("stdout = %s", stdout)
	}
	if strings.Contains(stdout, "Where should envs scan") || strings.Contains(stderr, "Where should envs scan") {
		t.Fatal("init --json prompted")
	}
	if _, err := os.Stat(cfg); !os.IsNotExist(err) {
		t.Fatalf("init wrote a config file: %v", err)
	}
}

func TestJSONDoesNotPromptFromHome(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", cwd)
	stdout, stderr, code := runCLI(t, "--json")
	if code == 0 {
		t.Fatalf("expected an error from home, got success\n%s", stdout)
	}
	assertSchemaV1(t, stdout)
	if strings.Contains(stdout, "Where should envs scan") || strings.Contains(stderr, "Where should envs scan") {
		t.Fatal("envs --json prompted for setup")
	}
	var doc listDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Error == "" || len(doc.Projects) != 0 {
		t.Fatalf("doc = %+v", doc)
	}
}

func TestLeaksJSONProgressOnStderr(t *testing.T) {
	dir := writeFixture(t)
	stdout, stderr, code := runCLI(t, "leaks", "--json", "--path", dir)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stdout)
	}
	assertSchemaV1(t, stdout)
	if strings.Contains(stdout, "scanning ") {
		t.Fatalf("progress leaked onto stdout:\n%s", stdout)
	}
	if !strings.Contains(stderr, "scanning ") || !strings.Contains(stderr, dir) {
		t.Fatalf("stderr missing scan log: %q", stderr)
	}
	assertNoSecrets(t, stderr, secretFixtures())
}

func TestShowJSONMaskRunes(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "app")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(proj, ".env"), "EMOJI=😀😀\nSHORT=čšž\nASCII=abcde\n")
	stdout, _, code := runCLI(t, "show", "app", "--json", "--path", dir)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stdout)
	}
	if !utf8.ValidString(stdout) {
		t.Fatal("JSON is not valid UTF-8")
	}
	if strings.Contains(stdout, "😀") || strings.Contains(stdout, "čšž") || strings.Contains(stdout, "abcde") {
		t.Fatalf("raw value leaked:\n%s", stdout)
	}
	if strings.Contains(stdout, "\uFFFD") {
		t.Fatalf("replacement char from a split rune:\n%s", stdout)
	}
	var doc showDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range doc.Project.Files {
		for _, k := range f.Keys {
			got[k.Key] = k.Value
		}
	}
	if got["EMOJI"] != "••" || got["SHORT"] != "•••" || got["ASCII"] != parse.Mask("abcde") {
		t.Fatalf("masks = %#v", got)
	}
}

func TestJSONFlagAndUsageErrors(t *testing.T) {
	cases := []struct {
		args    []string
		command string
		snippet string
	}{
		{args: []string{"--json", "--no-such"}, command: "envs", snippet: "unknown flag"},
		{args: []string{"leaks", "--json", "--limit", "abc"}, command: "leaks", snippet: "invalid argument"},
		{args: []string{"show", "--json"}, command: "show", snippet: "accepts 1 arg"},
		{args: []string{"--path", ".", "--json", "--no-such"}, command: "envs", snippet: "unknown flag"},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			stdout, stderr, code := runCLI(t, tc.args...)
			if code != 1 {
				t.Fatalf("exit %d, want 1\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
			assertSchemaV1(t, stdout)
			var doc commandErrorDoc
			if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
				t.Fatal(err)
			}
			if doc.Command != tc.command {
				t.Fatalf("command = %q, want %q\n%s", doc.Command, tc.command, stdout)
			}
			if !strings.Contains(doc.Error, tc.snippet) {
				t.Fatalf("error %q does not contain %q", doc.Error, tc.snippet)
			}
			if strings.Count(stderr, tc.snippet) != 1 {
				t.Fatalf("stderr should contain the error once, got %q", stderr)
			}
			assertNoSecrets(t, stdout, secretFixtures())
		})
	}
}

func TestJSONScanPathsAreAbsolute(t *testing.T) {
	dir := writeFixture(t)
	t.Chdir(dir)
	stdout, _, code := runCLI(t, "--json", "--path", ".")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stdout)
	}
	abs, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	var doc listDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.ScanPaths) != 1 || doc.ScanPaths[0] != abs || !filepath.IsAbs(doc.ScanPaths[0]) {
		t.Fatalf("scan_paths = %#v, want [%s]", doc.ScanPaths, abs)
	}
	if strings.Contains(stdout, `"scan_paths": [".]`) || strings.Contains(stdout, `["."]`) {
		t.Fatalf("relative scan path leaked:\n%s", stdout)
	}
	for _, p := range doc.Projects {
		if !filepath.IsAbs(p.Dir) {
			t.Fatalf("project dir %q is not absolute", p.Dir)
		}
	}
}

func assertSchemaV1(t *testing.T, stdout string) {
	t.Helper()
	if !strings.HasPrefix(stdout, "{\n  \"schema_version\": 1") {
		t.Fatalf("schema_version is not the first key or is not the number 1:\n%s", stdout)
	}
	dec := json.NewDecoder(strings.NewReader(stdout))
	var head struct {
		SchemaVersion int `json:"schema_version"`
	}
	if err := dec.Decode(&head); err != nil {
		t.Fatalf("decode: %v\n%s", err, stdout)
	}
	if head.SchemaVersion != 1 {
		t.Fatalf("schema_version = %d, want 1", head.SchemaVersion)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		t.Fatalf("expected a single JSON document, err=%v extra=%v", err, extra)
	}
}

func assertNoSecrets(t *testing.T, out string, secrets []string) {
	t.Helper()
	for _, secret := range secrets {
		if secret != "" && strings.Contains(out, secret) {
			t.Errorf("raw secret %q appeared in output:\n%s", secret, out)
		}
		if len(secret) >= 12 {
			mid := secret[2 : len(secret)-2]
			if strings.Contains(out, mid) {
				t.Errorf("unmasked interior %q of secret appeared in output:\n%s", mid, out)
			}
		}
	}
}

func compareGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name)
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("updated %s", path)
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v (set UPDATE_GOLDEN=1 to create)", path, err)
	}
	if got != string(want) {
		t.Errorf("golden %s mismatch\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func normalizePaths(s, root string) string {
	paths := []string{root}
	if abs, err := filepath.Abs(root); err == nil {
		paths = append(paths, abs)
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		paths = append(paths, resolved)
	}
	sort.Slice(paths, func(i, j int) bool { return len(paths[i]) > len(paths[j]) })
	seen := map[string]bool{}
	for _, p := range paths {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		s = strings.ReplaceAll(s, p, "$ROOT")
	}
	return s
}

func runCLI(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	return runCLIConfig(t, "", args...)
}

func runCLIConfig(t *testing.T, configPath string, args ...string) (string, string, int) {
	t.Helper()
	if configPath == "" {
		configPath = filepath.Join(t.TempDir(), "no-config.toml")
	}
	t.Setenv("DOTENV_DOCTOR_CONFIG", configPath)

	var code int
	stdout, stderr := captureStdio(t, func() {
		code = execute(args)
	})
	return stdout, stderr, code
}

func captureStdio(t *testing.T, fn func()) (string, string) {
	t.Helper()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = inW.Close()

	oldOut, oldErr, oldIn := os.Stdout, os.Stderr, os.Stdin
	os.Stdout, os.Stderr, os.Stdin = outW, errW, inR

	var outBuf, errBuf bytes.Buffer
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(&outBuf, outR)
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(&errBuf, errR)
	}()

	// Return values are evaluated before defers run, so drain the pipes
	// before reading the buffers. The defer only covers a panic/Goexit.
	drained := false
	defer func() {
		if !drained {
			_ = outW.Close()
			_ = errW.Close()
			wg.Wait()
			_ = inR.Close()
		}
		os.Stdout, os.Stderr, os.Stdin = oldOut, oldErr, oldIn
	}()

	fn()
	_ = outW.Close()
	_ = errW.Close()
	wg.Wait()
	_ = inR.Close()
	drained = true
	return outBuf.String(), errBuf.String()
}

func writeSyncedProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	proj := filepath.Join(dir, "app")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(proj, ".env.example"), "PORT=\n")
	mustWrite(t, filepath.Join(proj, ".env"), "PORT=3000\n")
	return dir
}

func writeNoExample(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	proj := filepath.Join(dir, "scratch")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(proj, ".env"), "FOO=bar\n")
	return dir
}

func writeFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	frontend := filepath.Join(dir, "frontend")
	backend := filepath.Join(dir, "backend")
	scratch := filepath.Join(dir, "scratch")
	for _, d := range []string{frontend, backend, scratch} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, filepath.Join(frontend, "package.json"), "{\"dependencies\":{\"next\":\"14.2.5\"}}\n")
	mustWrite(t, filepath.Join(frontend, ".env.example"), "DATABASE_URL=\nAPI_TOKEN=\nNEXT_PUBLIC_API_URL=\n")
	mustWrite(t, filepath.Join(frontend, ".env"), strings.Join([]string{
		"DATABASE_URL=" + secretDB,
		"NEXT_PUBLIC_API_URL=https://example.com",
		"NEXT_PUBLIC_STRIPE_KEY=" + secretStripe,
		"AWS_ACCESS_KEY_ID=" + secretAWS,
		"PLAIN_SECRET=" + secretPlain,
		"PIN=" + secretShort,
		"",
	}, "\n"))
	mustWrite(t, filepath.Join(backend, "package.json"), "{\"dependencies\":{\"express\":\"4.19.2\"}}\n")
	mustWrite(t, filepath.Join(backend, ".env.example"), "PORT=\nREDIS_URL=\n")
	mustWrite(t, filepath.Join(backend, ".env"), "PORT=3000\n")
	mustWrite(t, filepath.Join(scratch, ".env"), "FOO=bar\n")

	repo, err := gogit.PlainInit(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wt.Add("frontend/.env"); err != nil {
		t.Fatal(err)
	}
	when := time.Date(2024, 3, 12, 12, 0, 0, 0, time.UTC)
	sig := &object.Signature{Name: "Test", Email: "test@example.com", When: when}
	if _, err := wt.Commit("commit frontend env", &gogit.CommitOptions{Author: sig, Committer: sig}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
}
