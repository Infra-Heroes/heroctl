package cmd

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/toml"
)

// runInitInput runs heroctl init with stdin, and stdout and stderr apart.
func runInitInput(t *testing.T, input string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut strings.Builder
	cmd := initCmd(&Deps{})
	// --json belongs to the root command; jsonMode reads it from the command's flags.
	cmd.Flags().Bool("json", false, "")
	cmd.SetIn(strings.NewReader(input))
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}

func readHeroToml(t *testing.T, dir string) (*toml.HeroConfig, string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "hero.toml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := toml.Parse(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("the written hero.toml is invalid: %v\n%s", err, raw)
	}
	return cfg, string(raw)
}

// Enter on every question gives the hero.toml init writes without -i, setting for
// setting, for every language.
func TestInitInteractiveDefaultsMatchTheTemplate(t *testing.T) {
	for _, lang := range initLanguages() {
		t.Run(lang, func(t *testing.T) {
			base := t.TempDir()
			plain, asked := filepath.Join(base, "plain"), filepath.Join(base, "asked")
			if _, _, err := runInitInput(t, "", plain, "--name", "shop", "--lang", lang, "--no-git"); err != nil {
				t.Fatal(err)
			}
			if _, _, err := runInitInput(t, strings.Repeat("\n", 20), asked, "--name", "shop", "--lang", lang, "--no-git", "-i"); err != nil {
				t.Fatal(err)
			}
			want, _ := readHeroToml(t, plain)
			got, raw := readHeroToml(t, asked)
			if got.App.Name != want.App.Name || got.Deploy != want.Deploy {
				t.Errorf("name/deploy = %q %+v, want %q %+v", got.App.Name, got.Deploy, want.App.Name, want.Deploy)
			}
			if len(got.Env) != len(want.Env) {
				t.Errorf("env = %v, want %v", got.Env, want.Env)
			}
			for k, v := range want.Env {
				if got.Env[k] != v {
					t.Errorf("env %s = %q, want %q\n%s", k, got.Env[k], v, raw)
				}
			}
			if len(got.Databases) != 0 {
				t.Errorf("a database was added by default: %+v", got.Databases)
			}
		})
	}
}

func TestInitInteractiveWritesTheAnswers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "x")
	input := strings.Join([]string{
		"shop-api",           // name
		"go",                 // language
		"shop",               // project
		"2",                  // vCPUs
		"1024",               // memory
		"9000",               // port
		"healthz", "/health", // health path, the first one refused
		"y",               // scale to zero
		"LOG_LEVEL=debug", // replaces the template's
		"FEATURE_X=on",    //
		"",                // end of variables
		"STRIPE_KEY",      // secrets
		"SMTP_PASSWORD",   //
		"",                // end of secrets
		"postgres",        // database
		"",                // advanced
	}, "\n") + "\n"
	stdout, _, err := runInitInput(t, input, dir, "--no-git", "-i")
	if err != nil {
		t.Fatal(err)
	}
	cfg, raw := readHeroToml(t, dir)
	d := cfg.Deploy
	if cfg.App.Name != "shop-api" || d.CPU != 2 || d.MemoryMB != 1024 || d.Port != 9000 || d.HealthPath != "/health" || !d.ScaleToZero {
		t.Errorf("deploy settings not taken:\n%s", raw)
	}
	for k, v := range map[string]string{
		"LOG_LEVEL": "debug", "FEATURE_X": "on", "PORT": "9000",
		"STRIPE_KEY": "secret:STRIPE_KEY", "SMTP_PASSWORD": "secret:SMTP_PASSWORD",
	} {
		if cfg.Env[k] != v {
			t.Errorf("env %s = %q, want %q", k, cfg.Env[k], v)
		}
	}
	if len(cfg.Databases) != 1 || cfg.Databases[0].Engine != "postgres" {
		t.Errorf("databases = %+v, want one postgres", cfg.Databases)
	}
	if !strings.Contains(raw, "heroctl secrets set STRIPE_KEY --project shop") {
		t.Errorf("hero.toml lacks the secrets set hint:\n%s", raw)
	}
	for _, want := range []string{"heroctl deploy --project shop", "heroctl secrets set SMTP_PASSWORD --project shop"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("next steps lack %q:\n%s", want, stdout)
		}
	}
	src, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal("the go starter was not written")
	}
	if !strings.Contains(string(src), `"/health"`) || strings.Contains(string(src), "/healthz") {
		t.Error("main.go does not answer the health check on /health")
	}
	if !strings.Contains(stdout, `"healthz"`) {
		t.Error("the health path without / was not explained")
	}
	if _, err := os.Stat(filepath.Join(dir, ".github", "workflows", "deploy.yml")); err != nil {
		t.Error("the project's workflows were not written")
	}
}

// Wrong answers are explained and asked again; they never reach the file.
func TestInitInteractiveAsksAgainUntilValid(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "x")
	input := strings.Join([]string{
		"My App", "my-app", // name
		"cobol", "static", // language
		"",       // project
		"0", "1", // vCPUs
		"64", "256", // memory; static asks no port
		"maybe", "n", // scale to zero
		"no-equals", "", // variables
		"stripe-key", "STRIPE_KEY", "", // secrets
		"oracle", "none", // database
		"n", // advanced
	}, "\n") + "\n"
	stdout, _, err := runInitInput(t, input, dir, "--no-git", "-i")
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := readHeroToml(t, dir)
	if cfg.App.Name != "my-app" || cfg.Deploy.MemoryMB != 256 || cfg.Env["STRIPE_KEY"] != "secret:STRIPE_KEY" || len(cfg.Databases) != 0 {
		t.Errorf("unexpected result: %+v %+v", cfg.App, cfg.Env)
	}
	for _, reason := range []string{`"My App"`, "choose one of", "from 1 to 16", "from 128 to 16384", "answer y or n", `"no-equals"`, `"stripe-key"`} {
		if !strings.Contains(stdout, reason) {
			t.Errorf("no explanation containing %q:\n%s", reason, stdout)
		}
	}
	if !strings.Contains(stdout, "Port 80 and health check path /healthz: the static starter always serves these") {
		t.Errorf("the static starter's fixed port and path were not shown:\n%s", stdout)
	}
	if _, set := cfg.Env["PORT"]; set {
		t.Error("PORT must not be set for the static starter")
	}
	if !strings.Contains(stdout, "heroctl secrets set STRIPE_KEY --project <project>") {
		t.Errorf("without a project the hint must use <project>:\n%s", stdout)
	}
}

func TestInitInteractiveWritesNothingWhenTheInputEnds(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "x")
	_, _, err := runInitInput(t, "my-app\ngo\n", dir, "--no-git", "-i")
	if !errors.Is(err, errInitInputEnded) {
		t.Fatalf("err = %v, want errInitInputEnded", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("files were written although the questions were not all answered")
	}
}

// With --json the questions go to stderr and stdout holds only the result.
func TestInitInteractiveJSONKeepsStdoutClean(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "x")
	stdout, stderr, err := runInitInput(t, strings.Repeat("\n", 20), dir, "--name", "app", "--no-git", "-i", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var res initJSON
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("stdout is not one JSON result: %v\n%s", err, stdout)
	}
	if res.Name != "app" || !strings.Contains(stderr, "App name") {
		t.Errorf("name %q; questions on stderr: %v", res.Name, strings.Contains(stderr, "App name"))
	}
}

func TestInitInteractiveAgentKeepsItsSecrets(t *testing.T) {
	a, err := initDefaultsFor("bot", "agent-anthropic")
	if err != nil {
		t.Fatal(err)
	}
	if !a.ScaleToZero || len(a.Secrets) != 2 {
		t.Fatalf("defaults = %+v, want scale to zero and the two secrets", a)
	}
	cfg, err := toml.Parse(strings.NewReader(renderInitHeroToml(a)))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range a.Secrets {
		if cfg.Env[s] != "secret:"+s {
			t.Errorf("secret %s lost: %v", s, cfg.Env)
		}
	}
}

func TestRenderInitHeroTomlQuotesValues(t *testing.T) {
	a := initAnswers{Name: "x", CPU: 1, MemoryMB: 256, Port: 80, HealthPath: "/",
		Env: []initEnvVar{{"GREETING", `say "hi" \ grüß`}, {"EMPTY", ""}}, Database: "redis"}
	cfg, err := toml.Parse(strings.NewReader(renderInitHeroToml(a)))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Env["GREETING"] != `say "hi" \ grüß` || cfg.Env["EMPTY"] != "" {
		t.Errorf("values changed on the way: %q", cfg.Env)
	}
	if !strings.Contains(renderInitHeroToml(a), "REDIS_URL") {
		t.Error("redis must name REDIS_URL")
	}
}

func TestInitDefaultsForAnUnknownLanguage(t *testing.T) {
	if _, err := initDefaultsFor("x", "cobol"); err == nil {
		t.Fatal("want an error")
	}
}

// Whichever question the input ends at, the answer is errInitInputEnded.
func TestAskInitAnswersStopsAtEveryQuestion(t *testing.T) {
	full := []string{"app", "static", "", "1", "256", "n", "", "", "none", "n"}
	for n := 0; n < len(full); n++ {
		p, _ := prompterFor(strings.Join(full[:n], "\n") + strings.Repeat("\n", min(n, 1)))
		if _, err := askInitAnswers(p, "app", "static", ""); !errors.Is(err, errInitInputEnded) {
			t.Errorf("input ends after %d answers: err = %v", n, err)
		}
	}
	p, _ := prompterFor(strings.Join(full, "\n") + "\n")
	if _, err := askInitAnswers(p, "app", "static", ""); err != nil {
		t.Fatalf("all answers given: %v", err)
	}
}

// A secret named twice, or one the template has already, is listed once; a name
// that is a variable already is refused.
func TestAskInitEnvSecretsAreUnique(t *testing.T) {
	a := initAnswers{Env: []initEnvVar{{"LOG_LEVEL", "info"}}, Secrets: []string{"API_KEY"}}
	p, out := prompterFor("\nAPI_KEY\nTOKEN\nTOKEN\nLOG_LEVEL\n\n")
	if err := askInitEnv(p, &a); err != nil {
		t.Fatal(err)
	}
	if strings.Join(a.Secrets, ",") != "API_KEY,TOKEN" {
		t.Errorf("secrets = %v, want [API_KEY TOKEN]", a.Secrets)
	}
	if !strings.Contains(out.String(), "LOG_LEVEL is a variable already") {
		t.Errorf("a secret named like a variable was not refused:\n%s", out.String())
	}
}

// The default port needs no PORT: the starters fall back to it themselves.
func TestInitInteractiveKeepsPORTOutForTheDefaultPort(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "x")
	if _, _, err := runInitInput(t, strings.Repeat("\n", 20), dir, "--name", "app", "--lang", "node", "--no-git", "-i"); err != nil {
		t.Fatal(err)
	}
	if cfg, raw := readHeroToml(t, dir); cfg.Env["PORT"] != "" {
		t.Errorf("PORT set for the default port:\n%s", raw)
	}
}

func TestInitOrNone(t *testing.T) {
	if initOrNone("") != "none" || initOrNone("redis") != "redis" {
		t.Error("initOrNone")
	}
}

// The default path leaves the starter's files as they are, and so does the
// static starter, whose path is fixed.
func TestInitApplyAnswersOnlyTouchesAChangedPath(t *testing.T) {
	for _, tc := range []struct {
		lang, path string
		changed    bool
	}{{"python", "/healthz", false}, {"python", "/ping", true}, {"node", "/up", true}, {"static", "/ping", false}} {
		tmpl := initTemplates[tc.lang]
		files := initFiles("app", "", tmpl)
		before := files["README.md"]
		initApplyAnswers(files, tmpl, initAnswers{Name: "app", Lang: tc.lang, CPU: 1, MemoryMB: 256, Port: 8080, HealthPath: tc.path})
		changed := false
		for rel := range tmpl.source {
			if strings.Contains(files[rel], tc.path) && tc.path != "/healthz" {
				changed = true
			}
		}
		if changed != tc.changed {
			t.Errorf("%s %s: source changed = %v, want %v", tc.lang, tc.path, changed, tc.changed)
		}
		if !tc.changed && files["README.md"] != before {
			t.Errorf("%s %s: README changed", tc.lang, tc.path)
		}
	}
}
