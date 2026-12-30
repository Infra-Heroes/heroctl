package cmd

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// auditFile has the three mistakes the audit found: a port out of range, an HTTP
// health path without a slash, and a misspelled key.
const auditFile = `[app]
name = "web"

[deploy]
cpu = 1
memroy_mb = 256
port = 99999
health_path = "healthz"
`

func writeHeroToml(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, "hero.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runValidate(t *testing.T, args ...string) error {
	t.Helper()
	return execCmd(t, validateCmd(&Deps{}), args...)
}

func TestValidateRejectsTheAuditFile(t *testing.T) {
	path := writeHeroToml(t, t.TempDir(), auditFile)
	err := runValidate(t, path)
	if err == nil {
		t.Fatal("validate accepted the file")
	}
	for _, want := range []string{
		path + ": unknown key deploy.memroy_mb",
		"did you mean memory_mb?",
		path + ": [deploy] port must be between 1 and 65535 (got 99999)",
		path + ": [deploy] health_path must start with / for an HTTP health check (got \"healthz\")",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "validation failed") {
		t.Errorf("the file name is repeated in a wrapper:\n%v", err)
	}
}

func TestValidateAppliesTheDeployChecksToEnvLabelsAndName(t *testing.T) {
	for name, body := range map[string]string{
		"env key":     "[app]\nname = \"web\"\n[deploy]\nhealth_path = \"/\"\n[env]\n\"1BAD-KEY\" = \"x\"\n",
		"empty label": "[app]\nname = \"web\"\n[deploy]\nhealth_path = \"/\"\n[labels]\n\"\" = \"x\"\n",
		"long name":   "[app]\nname = \"" + strings.Repeat("a", 64) + "\"\n[deploy]\nhealth_path = \"/\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := writeHeroToml(t, t.TempDir(), body)
			err := runValidate(t, path)
			if err == nil || !strings.HasPrefix(err.Error(), path+": ") {
				t.Fatalf("err = %v", err)
			}
			t.Log(err)
		})
	}
}

func TestValidateAcceptsValidFiles(t *testing.T) {
	for name, body := range map[string]string{
		"tcp check":      "[app]\nname = \"db-proxy\"\n[deploy]\nport = 5432\nhealth_path = \"ignored\"\nhealth_check_type = \"tcp\"\nhealth_check_port = 9090\n",
		"worker":         "[app]\nname = \"queue\"\n[deploy]\nworker = true\n[[jobs]]\nname = \"tick\"\nschedule = \"* * * * *\"\ncommand = \"./tick\"\n",
		"env and labels": "[app]\nname = \"web\"\n[deploy]\nhealth_path = \"/up\"\n[env]\nMY_VAR = \"1\"\nTOKEN = \"secret:token\"\n[labels]\n\"hero.autoscaler/cpu\" = \"70\"\n\"odd key!\" = \"x\"\n",
		"network":        "[app]\nname = \"web\"\n[deploy]\nhealth_path = \"/\"\n[network]\nmode = \"allow\"\nrules = [\"api.example.org:443/tcp\"]\n",
	} {
		t.Run(name, func(t *testing.T) {
			if err := runValidate(t, writeHeroToml(t, t.TempDir(), body)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestValidateAcceptsEveryStarter(t *testing.T) {
	for _, lang := range initLanguages() {
		t.Run(lang, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "starter")
			if _, err := runInit(t, dir, "--lang", lang, "--no-git"); err != nil {
				t.Fatal(err)
			}
			if err := runValidate(t, filepath.Join(dir, "hero.toml")); err != nil {
				t.Fatalf("the generated hero.toml does not validate: %v", err)
			}
		})
	}
}

// An invalid hero.toml makes deploy stop with the diagnostic validate gives, before
// the container engine runs and before any request reaches the platform.
func TestDeployRejectsAnInvalidConfigBeforeBuildOrRequest(t *testing.T) {
	dir := t.TempDir()
	writeHeroToml(t, dir, auditFile)
	t.Chdir(dir)

	var requests, engineCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	orig := runEngine
	defer func() { runEngine = orig }()
	runEngine = func(context.Context, io.Writer, string, string, ...string) error {
		engineCalls.Add(1)
		return nil
	}

	want := runValidate(t, "hero.toml")
	if want == nil {
		t.Fatal("validate accepted the file")
	}
	// Without --image the deploy would build; with it, it would submit.
	for _, args := range [][]string{
		{"--project", "app", "--yes"},
		{"--project", "app", "--yes", "--image", "docker.io/library/nginx:1.31"},
		{"--project", "app", "--yes", "--stage"},
	} {
		err := execCmd(t, deployCmd(newTestDeps(srv)), args...)
		if err == nil {
			t.Fatalf("deploy %v accepted the file", args)
		}
		if err.Error() != want.Error() {
			t.Errorf("deploy %v\n%v\ndiffers from validate\n%v", args, err, want)
		}
	}
	if n := engineCalls.Load(); n != 0 {
		t.Errorf("the container engine ran %d times", n)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("%d requests reached the server", n)
	}
}

func TestDeployRejectsABadEnvKeyBeforeBuildOrRequest(t *testing.T) {
	dir := t.TempDir()
	writeHeroToml(t, dir, "[app]\nname = \"web\"\n[deploy]\nhealth_path = \"/\"\n[env]\n\"BAD-KEY\" = \"x\"\n")
	t.Chdir(dir)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	err := execCmd(t, deployCmd(newTestDeps(srv)), "--project", "app", "--yes", "--image", "x/y:1")
	if err == nil || !strings.Contains(err.Error(), `hero.toml: [env]: env key "BAD-KEY" is invalid`) {
		t.Fatalf("err = %v", err)
	}
	if requests.Load() != 0 {
		t.Errorf("%d requests reached the server", requests.Load())
	}
}

func TestValidateWarnsAboutARemovedKeyAndPasses(t *testing.T) {
	path := writeHeroToml(t, t.TempDir(), "[app]\nname = \"web\"\n\n[deploy]\nhealth_path = \"/\"\npublic = true\n")
	cmd := validateCmd(&Deps{})
	var out, errOut strings.Builder
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	if err := execCmd(t, cmd, path); err != nil {
		t.Fatalf("validate failed on a removed key: %v", err)
	}
	if !strings.Contains(errOut.String(), "Warning: "+path+": deploy.public is no longer supported and is ignored") {
		t.Errorf("stderr lacks the warning:\n%s", errOut.String())
	}
	if !strings.Contains(out.String(), "is valid") {
		t.Errorf("stdout = %q, want the file reported valid", out.String())
	}
}

// Through the root, as the program runs: an invalid file is reported before the login is
// looked at and before the maintenance question, the first request of every command.
func TestDeployChecksTheFileBeforeTheLogin(t *testing.T) {
	seedWorkspaces(t) // the login of "acme" is empty: nobody is logged in
	t.Setenv("HERO_TOKEN", "")
	t.Setenv("HERO_NO_MAINTENANCE_WARNING", "")
	api := newAppAPI(t).on("GET /api/v1/maintenance", map[string]any{"windows": []any{}})
	t.Setenv("HERO_API_URL", api.srv.URL)
	dir := t.TempDir()
	t.Chdir(dir)

	writeHeroToml(t, dir, auditFile)
	want := runValidate(t, "hero.toml")
	for _, extra := range [][]string{nil, {"--dry-run"}, {"--image", "nginx:1"}} {
		_, err := runWS(t, append([]string{"deploy", "--project", "app"}, extra...)...)
		if err == nil || err.Error() != want.Error() {
			t.Errorf("%v: err = %v\nwant %v", extra, err, want)
		}
	}
	if c := api.all(); len(c) != 0 {
		t.Errorf("an invalid file sent %v", c)
	}

	// A valid one still needs the login, and asks about maintenance as before.
	writeHeroToml(t, dir, "[app]\nname = \"web\"\n[deploy]\nhealth_path = \"/\"\n")
	if _, err := runWS(t, "deploy", "--project", "app", "--image", "nginx:1"); err == nil || !strings.Contains(err.Error(), "heroctl login") {
		t.Errorf("logged out with a valid file: %v", err)
	}
	if c := api.all(); len(c) != 1 || c[0] != "GET /api/v1/maintenance" {
		t.Errorf("sent %v", c)
	}
	// With a login the deploy goes on to the platform.
	t.Setenv("HERO_TOKEN", "tok")
	if _, err := runWS(t, "deploy", "--project", "app", "--image", "nginx:1"); err == nil || !strings.Contains(err.Error(), "get org") {
		t.Errorf("logged in: %v", err)
	}
}
