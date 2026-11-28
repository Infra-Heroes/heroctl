package cmd

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMCPWriteTools(t *testing.T) {
	f := &fakeAPI{}
	deps := newTestDeps(f.server(t))
	app := map[string]any{"project": "web", "app": "api"}
	for tool, path := range map[string]string{
		"restart_deployment": "/restart",
		"start_deployment":   "/start",
		"stop_deployment":    "/stop",
		"run_job":            "/run",
	} {
		if text, isErr := mcpCall(t, deps, true, "", tool, app); isErr {
			t.Errorf("%s: %s", tool, text)
		}
		if !f.called("POST /api/v1/projects/p1/deployments/api" + path) {
			t.Errorf("%s did not call %s: %v", tool, path, f.calls)
		}
	}
	text, isErr := mcpCall(t, deps, true, "", "rollback_deployment", map[string]any{"project": "web", "app": "api", "revision_id": "r1"})
	if isErr || !strings.Contains(text, "r1") {
		t.Errorf("rollback = %q", text)
	}
	if text, isErr := mcpCall(t, deps, true, "", "rollback_deployment", app); !isErr || !strings.Contains(text, "revision_id") {
		t.Errorf("rollback without a revision = %q", text)
	}
}

func TestMCPOnlyProject(t *testing.T) {
	f := &fakeAPI{}
	deps := newTestDeps(f.server(t))
	text, _ := mcpCall(t, deps, false, "web", "list_projects", nil)
	if strings.Contains(text, "other") || !strings.Contains(text, "web") {
		t.Errorf("projects = %s", text)
	}
	text, isErr := mcpCall(t, deps, true, "web", "stop_deployment", map[string]any{"project": "other", "app": "api"})
	if !isErr || !strings.Contains(text, "limited to project") {
		t.Errorf("stop in another project = %q", text)
	}
	if f.called("/stop") {
		t.Error("nothing may reach the API for a refused project")
	}
}

func TestMCPArgumentAndAPIErrors(t *testing.T) {
	f := &fakeAPI{}
	deps := newTestDeps(f.server(t))
	if text, isErr := mcpCall(t, deps, false, "", "get_deployment", map[string]any{"project": "web"}); !isErr || !strings.Contains(text, `"app"`) {
		t.Errorf("missing app = %q", text)
	}
	if text, isErr := mcpCall(t, deps, false, "", "list_deployments", nil); !isErr || !strings.Contains(text, `"project"`) {
		t.Errorf("missing project = %q", text)
	}
	if text, isErr := mcpCall(t, deps, false, "", "list_deployments", map[string]any{"project": "ghost"}); !isErr || !strings.Contains(text, "not found") {
		t.Errorf("unknown project = %q", text)
	}

	f.fail = true
	for _, tool := range []string{"get_balance", "list_deployments", "get_deployment", "get_logs", "get_events",
		"get_metrics", "list_revisions", "list_secret_names", "restart_deployment", "start_deployment",
		"stop_deployment", "run_job", "rollback_deployment"} {
		args := map[string]any{"project": "web", "app": "api", "revision_id": "r1"}
		if tool == "list_deployments" || tool == "list_secret_names" {
			args = map[string]any{"project": "web"}
		}
		if _, isErr := mcpCall(t, deps, true, "", tool, args); !isErr {
			t.Errorf("%s must report the API error", tool)
		}
	}
}

func TestMCPProjectListFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}))
	defer srv.Close()
	deps := newTestDeps(srv)
	for _, tool := range []string{"list_projects", "get_logs", "stop_deployment", "rollback_deployment", "run_job",
		"restart_deployment", "start_deployment", "get_events", "get_metrics", "list_revisions", "get_deployment"} {
		if _, isErr := mcpCall(t, deps, true, "", tool, map[string]any{"project": "web", "app": "api", "revision_id": "r"}); !isErr {
			t.Errorf("%s must fail when projects cannot be listed", tool)
		}
	}
}

func TestMCPCommand(t *testing.T) {
	deps := newTestDeps((&fakeAPI{}).server(t))
	cmd := mcpCmd(deps)
	cmd.SetIn(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n"))
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--allow-writes", "--only-project", "web"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "rollback_deployment") {
		t.Fatal(out.String())
	}
	if onOff(false) != "off" || onOff(true) != "allowed" {
		t.Error("onOff")
	}
}

// HERO_TOKEN stands in for --token, so an MCP client can pass the token in its
// environment instead of on the command line.
func TestHeroTokenFromTheEnvironment(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HERO_WORKSPACE", "")
	t.Setenv("HERO_API_URL", srv.URL)
	t.Setenv("HERO_TOKEN", "pat-from-env")
	root := newRootCmd()
	root.SetArgs([]string{"projects", "list"})
	root.SetOut(&bytes.Buffer{})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if got != "Bearer pat-from-env" {
		t.Fatalf("Authorization = %q", got)
	}
}

// The second call of a tool can fail after the first succeeded.
func TestMCPSecondCallFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/orgs/me":
			_, _ = w.Write([]byte(`{"ID":"o1","Name":"acme"}`))
		case "/api/v1/projects":
			_, _ = w.Write([]byte(`[{"id":"p1","name":"web"}]`))
		default:
			http.Error(w, "down", http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	deps := newTestDeps(srv)
	for tool, args := range map[string]map[string]any{
		"get_balance":       nil,
		"list_secret_names": {"project": "web"},
	} {
		if _, isErr := mcpCall(t, deps, false, "", tool, args); !isErr {
			t.Errorf("%s must report the failure", tool)
		}
	}
}
