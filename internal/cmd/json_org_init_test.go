package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ── validate ─────────────────────────────────────────────────────────────────

func TestValidateJSON_AFileWithProblemsIsTheResultAndStillFails(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	body := "[app]\nname = \"web\"\nmemroy_mb = 3\n\n[deploy]\nport = 70000\n"
	if err := os.WriteFile("hero.toml", []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runUnder(t, t.Context(), validateCmd(), "", "validate", "--json")
	if r.err == nil {
		t.Fatal("a file with problems must exit non-zero")
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, "file", "valid", "app_name", "errors")
	hasFields(t, m, map[string]any{"file": "hero.toml", "valid": false, "app_name": "web"})
	errs, _ := m["errors"].([]any)
	if len(errs) < 2 {
		t.Fatalf("errors = %v, want one text per problem", m["errors"])
	}
	var joined []string
	for _, e := range errs {
		line, _ := e.(string)
		if strings.Contains(line, "\n") || !strings.HasPrefix(line, "hero.toml: ") {
			t.Errorf("error %q is not one problem line of hero.toml", line)
		}
		joined = append(joined, line)
	}
	// The same problems are on stderr, in the error the command returns.
	if r.err.Error() != strings.Join(joined, "\n") {
		t.Errorf("err = %q\nerrors = %q", r.err, joined)
	}
	mustContain(t, "errors", strings.Join(joined, "\n"), "app.memroy_mb", "port must be between 1 and 65535")
}

func TestValidateJSON_AFileThatCannotBeParsedHasNoName(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("hero.toml", []byte("[app\nname = "), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runUnder(t, t.Context(), validateCmd(), "", "validate", "--json")
	if r.err == nil {
		t.Fatal("exit 0")
	}
	m := jsonObject(t, r.stdout)
	hasFields(t, m, map[string]any{"valid": false, "app_name": nil})
	if errs, _ := m["errors"].([]any); len(errs) != 1 {
		t.Errorf("errors = %v", m["errors"])
	}
}

func TestValidateJSON_AFileThatCannotBeReadHasNoResult(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, tc := range []struct{ name, arg string }{{"missing", "nothing.toml"}, {"a directory", "."}} {
		t.Run(tc.name, func(t *testing.T) {
			r := runUnder(t, t.Context(), validateCmd(), "", "validate", tc.arg, "--json")
			if r.err == nil || r.stdout != "" {
				t.Fatalf("err = %v, stdout = %q", r.err, r.stdout)
			}
		})
	}
}

func TestValidateJSON_TheTextOfTheErrorsIsUnchanged(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("hero.toml", []byte("[app]\nname = \"web\"\nmemroy_mb = 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := runUnder(t, t.Context(), validateCmd(), "", "validate")
	asJSON := runUnder(t, t.Context(), validateCmd(), "", "validate", "--json")
	if text.err == nil || asJSON.err == nil || text.err.Error() != asJSON.err.Error() {
		t.Errorf("text: %v\njson: %v", text.err, asJSON.err)
	}
	if text.stdout != "" {
		t.Errorf("stdout = %q", text.stdout)
	}
}

// ── init ─────────────────────────────────────────────────────────────────────

func TestInitJSON_ProgressGoesToStderrAndTheFilesAreListed(t *testing.T) {
	c := caseNamed(t, orgCases(), "init")
	api := c.prepare(t)
	r := runOrg(t, api, "init", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	m := jsonObject(t, r.stdout)
	files, _ := m["files"].([]any)
	want := []string{".dockerignore", ".github/workflows/deploy.yml", ".github/workflows/preview.yml", ".gitignore", ".pre-commit-config.yaml",
		"Dockerfile", "README.md", "go.mod", "hero.toml", "main.go"}
	if len(files) != len(want) {
		t.Fatalf("files = %v", files)
	}
	for i, w := range want {
		if files[i] != w {
			t.Errorf("files[%d] = %v, want %s", i, files[i], w)
		}
		if _, err := os.Stat(filepath.Join(api.dir, w)); err != nil {
			t.Errorf("%s was not written: %v", w, err)
		}
	}
	mustContain(t, "stderr", r.stderr, "Wrote hero.toml", "Next:", "heroctl deploy --project app")
	mustNotContain(t, "stdout", r.stdout, "Wrote", "Next:")
}

func TestInitJSON_WithoutAProjectItIsNull(t *testing.T) {
	api := newAppAPI(t)
	t.Chdir(api.dir)
	r := api.run(t, noDeps(initCmd), "", "--name", "shop", "--no-git", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	m := jsonObject(t, r.stdout)
	hasFields(t, m, map[string]any{"project": nil, "lang": "static", "name": "shop"})
	files, _ := m["files"].([]any)
	for _, f := range files {
		if strings.HasPrefix(f.(string), ".github") {
			t.Errorf("a workflow was written without a project: %v", f)
		}
	}
}

func TestInitJSON_ReportsTheGitRepositoryItMade(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	api := newAppAPI(t)
	t.Chdir(api.dir)
	r := api.run(t, noDeps(initCmd), "", "--name", "shop", "--json")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.stderr)
	}
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"git_initialized": true})
	if _, err := os.Stat(filepath.Join(api.dir, ".git")); err != nil {
		t.Errorf("no repository: %v", err)
	}
	mustContain(t, "stderr", r.stderr, "Ran git init")
	// A second run finds the repository and does not make one.
	r = api.run(t, noDeps(initCmd), "", "--name", "shop", "--force", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"git_initialized": false})
}

func TestInitJSON_AFailureAfterSomeFilesKeepsTheResult(t *testing.T) {
	api := newAppAPI(t)
	t.Chdir(api.dir)
	// Dockerfile is a folder, so writing it fails, after the files that sort before it.
	if err := os.Mkdir(filepath.Join(api.dir, "Dockerfile"), 0o750); err != nil {
		t.Fatal(err)
	}
	r := api.run(t, noDeps(initCmd), "", "--name", "shop", "--lang", "go", "--project", "app", "--no-git", "--force", "--json")
	if r.err == nil {
		t.Fatal("exit 0")
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, "name", "lang", "directory", "project", "files", "git_initialized", "error")
	hasFields(t, m, map[string]any{"git_initialized": false, "project": "app"})
	files, _ := m["files"].([]any)
	want := []any{".dockerignore", ".github/workflows/deploy.yml", ".github/workflows/preview.yml", ".gitignore", ".pre-commit-config.yaml"}
	if len(files) != len(want) {
		t.Fatalf("files = %v, want %v", files, want)
	}
	for i := range want {
		if files[i] != want[i] {
			t.Errorf("files[%d] = %v, want %v", i, files[i], want[i])
		}
	}
	if e, _ := m["error"].(string); e != r.err.Error() {
		t.Errorf("error = %q, want %q", e, r.err)
	}
}

func TestInitJSON_RefusedBeforeWritingHasNoResult(t *testing.T) {
	api := newAppAPI(t)
	t.Chdir(api.dir)
	if err := os.WriteFile(filepath.Join(api.dir, "hero.toml"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--no-git"}, {"--lang", "cobol"}, {"--name", "Bad Name!"}} {
		r := api.run(t, noDeps(initCmd), "", append(args, "--json")...)
		if r.err == nil || r.stdout != "" {
			t.Errorf("%v: err = %v, stdout = %q", args, r.err, r.stdout)
		}
	}
}
