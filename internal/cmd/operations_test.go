package cmd

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

var requestDays = map[string]any{"days": []map[string]any{
	{"day": "2026-12-13", "total": 10, "success": 8, "client_error": 1, "server_error": 1},
	{"day": "2026-12-14", "total": 1200, "success": 1190, "client_error": 10, "server_error": 0},
}}

func operationCases() []jsonCase {
	return []jsonCase{
		{
			name: "deployments requests", root: deploymentsCmd, args: []string{"requests", "web", "--project", "app", "--days", "2"},
			setup:  func(_ *testing.T, a *appAPI) { a.on("GET "+webPath+"/requests", requestDays) },
			keys:   ks("app_name", "project", "days"),
			fields: map[string]any{"app_name": "web", "project": "app"},
		},
		{
			name: "deployments autoscale", root: deploymentsCmd, args: []string{"autoscale", "web", "--project", "app", "--cpu", "70"},
			setup: func(_ *testing.T, a *appAPI) {
				a.on("PUT "+webPath+"/autoscale", map[string]any{"app_name": "web", "target_cpu_percent": 70, "scale_down_percent": 35})
			},
			keys:    ks("app_name", "project", "target_cpu_percent", "scale_down_percent"),
			fields:  map[string]any{"app_name": "web", "target_cpu_percent": 70.0, "scale_down_percent": 35.0},
			changes: []string{"PUT " + webPath + "/autoscale"},
		},
	}
}

func TestRequestsJSONDays(t *testing.T) {
	a := newAppAPI(t).on("GET "+webPath+"/requests", requestDays)
	r := a.run(t, deploymentsCmd, "", "requests", "web", "--project", "app", "--json")
	days := jsonObject(t, r.stdout)["days"].([]any)
	hasFields(t, days[0].(map[string]any), map[string]any{"day": "2026-12-13", "total": 10.0, "success": 8.0, "client_error": 1.0, "server_error": 1.0})
	for _, args := range [][]string{{"--days", "0"}, {"--project", "nope"}, {"--days", "500"}} {
		if len(args) == 2 && args[1] == "500" {
			a.routes["GET "+webPath+"/requests"] = appRoute{status: 400, body: map[string]any{"error": "days must be 1 to 90"}}
		}
		if _, err := runAPI(t, a, deploymentsCmd, append([]string{"requests", "web", "--project", "app"}, args...)...); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
}

func TestAutoscaleSendsTheTargetOrNull(t *testing.T) {
	route := "PUT " + webPath + "/autoscale"
	a := newAppAPI(t).on(route, map[string]any{"app_name": "web", "target_cpu_percent": nil, "scale_down_percent": nil})
	out, err := runAPI(t, a, deploymentsCmd, "autoscale", "web", "--project", "app", "--default")
	if err != nil || !strings.Contains(out, "platform's thresholds again") || a.bodies[route] != `{"target_cpu_percent":null}` {
		t.Errorf("--default: %v %q %s", err, out, a.bodies[route])
	}
	a.calls = nil
	for _, args := range [][]string{{}, {"--cpu", "70", "--default"}, {"--cpu", "70", "--project", "nope"}} {
		if _, err := runAPI(t, a, deploymentsCmd, append([]string{"autoscale", "web", "--project", "app"}, args...)...); err == nil || len(a.changes()) != 0 {
			t.Errorf("%v: %v, sent %v", args, err, a.changes())
		}
	}
	a.routes[route] = appRoute{status: 400, body: map[string]any{"error": "target_cpu_percent must be 20 to 95"}}
	if _, err := runAPI(t, a, deploymentsCmd, "autoscale", "web", "--project", "app", "--cpu", "5"); err == nil || !strings.Contains(err.Error(), "20 to 95") {
		t.Errorf("the API's bounds: %v", err)
	}
}

// ── completion ──────────────────────────────────────────────────────────────

// complete runs what a shell runs on TAB, through the real root command.
func complete(t *testing.T, a *appAPI, args ...string) string {
	t.Helper()
	t.Setenv("HERO_API_URL", a.srv.URL)
	t.Setenv("HERO_TOKEN", "tok")
	root := newRootCmd()
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(append([]string{cobra.ShellCompRequestCmd}, args...))
	if err := root.Execute(); err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return out.String()
}

func completionAPI(t *testing.T) *appAPI {
	seedWorkspaces(t)
	t.Setenv("HERO_WORKSPACE", "default")
	return newAppAPI(t).on("GET "+projPath+"/deployments", []map[string]any{
		{"app_name": "web", "status": "running"}, {"app_name": "worker", "status": "stopped"}, {"app_name": "api", "status": "running"}})
}

func TestCompletionOfNames(t *testing.T) {
	a := completionAPI(t)
	for _, tc := range []struct{ args, want, not string }{
		{"deployments get --project ", "app\tproject", "web"},
		{"deployments get --project x", "", "app\t"},
		{"deployments get --project app w", "web\trunning\nworker\tstopped", "api"},
		{"deployments requests --project app ", "api\trunning", ""},
		{"deployments get --project app web ", "", "web"}, // one argument is enough
		{"deployments get ", "give --project first", "web"},
		{"deployments get --project nope ", "", "web"},
		{"sandbox reset --project app a", "api", "web"},
		{"projects get ", "app\tproject", ""},
		{"projects create ", "", "app\t"},
		{"projects members add ", "app\tproject", ""},
		{"teams grant t ", "app\tproject", ""},
		{"teams grant ", "", "app\t"},
		{"deployments get web", "", "deploy.toml"},
		{"validate --project ", "app\tproject", ""},
		{"members invite a@example.com --project ", "", "app\t"}, // <project-id>:<role>, not a name
	} {
		args := strings.Split(tc.args, " ")
		got := complete(t, a, args...)
		if !strings.Contains(got, tc.want) || (tc.not != "" && strings.Contains(got, tc.not)) || !strings.Contains(got, ":") {
			t.Errorf("%q: got %q, want %q and not %q", tc.args, got, tc.want, tc.not)
		}
	}
	if len(a.changes()) != 0 {
		t.Errorf("completion changed something: %v", a.changes())
	}
}

// TAB must never print an error into the prompt.
func TestCompletionIsSilentWhenTheAPIIsNotThere(t *testing.T) {
	a := completionAPI(t)
	a.routes["GET "+projPath+"/deployments"] = appRoute{status: 500, body: map[string]any{"error": "down"}}
	if got := complete(t, a, "deployments", "get", "--project", "app", ""); strings.Contains(got, "down") {
		t.Errorf("apps: %q", got)
	}
	a.routes["GET /api/v1/projects"] = appRoute{status: 500, body: map[string]any{"error": "down"}}
	if got := complete(t, a, "deployments", "get", "--project", ""); strings.Contains(got, "down") {
		t.Errorf("projects: %q", got)
	}
	cmd := deploymentsCmd(&Deps{})
	if names, d := completeNames(cmd, &Deps{}, completeProjects, ""); names != nil || d != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("without a login: %v %v", names, d)
	}
	if names, _ := completeNames(cmd, &Deps{}, completeNothing, ""); names != nil {
		t.Errorf("an argument that is no name: %v", names)
	}
}

// Every command with --project or <app> completes it, also one that is added later.
func TestEveryAppAndProjectIsCompleted(t *testing.T) {
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if strings.Contains(c.Use, "<app>") && strings.Fields(c.Use)[1] == "<app>" && c.ValidArgsFunction == nil {
			t.Errorf("%s does not complete its app", c.CommandPath())
		}
		if c.Flags().Lookup("project") != nil {
			if _, ok := c.GetFlagCompletionFunc("project"); !ok {
				t.Errorf("%s does not complete --project", c.CommandPath())
			}
		}
		for _, s := range c.Commands() {
			walk(s)
		}
	}
	walk(newRootCmd())
}

// ── validate --project ──────────────────────────────────────────────────────

func TestValidateChecksSecretNamesOffline(t *testing.T) {
	_, err := runTokenCmd(t, validateCmd(&Deps{}), heroFile(t, webToml+"\n[env]\nA = \"secret:bad-name\"\nB = \"secret:\"\nC = \"secret:GOOD\"\nD = \"plain\"\n"))
	if err == nil {
		t.Fatal("bad secret names were accepted")
	}
	mustContain(t, "error", err.Error(), `A refers to the secret "bad-name"`, `B refers to the secret ""`)
	mustNotContain(t, "error", err.Error(), "GOOD", "plain")
}

func TestValidateAgainstTheProject(t *testing.T) {
	file := heroFile(t, bigToml+"\n[env]\nURL = \"secret:API_KEY\"\nKEY = \"secret:API_KEY\"\nOK = \"secret:THERE\"\n")
	a := newAppAPI(t).on("GET "+projPath+"/secrets", []map[string]any{{"id": "s1", "key": "THERE"}}).on("GET "+projPath+"/volumes", []any{})
	_, err := runAPI(t, a, validateCmd, file, "--project", "app")
	if err == nil {
		t.Fatal("missing secrets and volumes were accepted")
	}
	mustContain(t, "error", err.Error(), "[env] KEY, URL", "heroctl secrets set API_KEY --project app", "[[volumes]] data", "heroctl volumes create data")
	mustNotContain(t, "error", err.Error(), "THERE")

	a.on("GET "+projPath+"/secrets", []map[string]any{{"key": "THERE"}, {"key": "API_KEY"}}).on("GET "+projPath+"/volumes", []map[string]any{{"name": "data", "size_gb": 1}})
	if _, err := runAPI(t, a, validateCmd, file, "--project", "app"); err != nil {
		t.Errorf("everything is there: %v", err)
	}
	if len(a.changes()) != 0 {
		t.Errorf("validate changed something: %v", a.changes())
	}
	for _, route := range []string{"/volumes", "/secrets"} {
		a.routes["GET "+projPath+route] = appRoute{status: 500, body: map[string]any{"error": "down"}}
		if _, err := runAPI(t, a, validateCmd, file, "--project", "app"); err == nil || !strings.Contains(err.Error(), "down") {
			t.Errorf("%s cannot be read: %v", route, err)
		}
	}
	if _, err := runAPI(t, a, validateCmd, file, "--project", "nope"); err == nil {
		t.Error("an unknown project was accepted")
	}
	if _, err := runTokenCmd(t, validateCmd(&Deps{}), file, "--project", "app"); err == nil || !strings.Contains(err.Error(), "not logged in") {
		t.Errorf("without a login: %v", err)
	}
}

// The secrets a deploy makes for its own databases need not be there beforehand.
func TestValidateKnowsTheSecretsOfADatabase(t *testing.T) {
	a := newAppAPI(t)
	cfg := parseHero(t, webToml+"\n[[databases]]\nname = \"db\"\nengine = \"mysql\"\n\n[env]\nDATABASE_URL = \"secret:WEB_DB_URL\"\n")
	if err := checkAgainstProject(context.Background(), newTestDeps(a.srv), "hero.toml", "app", cfg); err != nil {
		t.Error(err)
	}
}

// Through the real root: plain validate works without any login and asks nothing.
func TestValidateNeedsALoginOnlyWithProject(t *testing.T) {
	a := completionAPI(t).on("GET "+projPath+"/secrets", []any{}).on("GET "+projPath+"/volumes", []any{})
	t.Setenv("HERO_API_URL", a.srv.URL)
	run := func(args ...string) error {
		root := newRootCmd()
		root.SetOut(&bytes.Buffer{})
		root.SetErr(&bytes.Buffer{})
		root.SetArgs(args)
		return root.Execute()
	}
	file := heroFile(t, webToml)
	t.Setenv("HERO_TOKEN", "")
	if err := run("validate", file); err != nil || len(a.calls) != 0 {
		t.Errorf("offline: %v, %v", err, a.calls)
	}
	t.Setenv("HERO_TOKEN", "tok")
	if err := run("validate", file, "--project", "app"); err != nil || len(a.calls) == 0 {
		t.Errorf("online: %v, %v", err, a.calls)
	}
}
