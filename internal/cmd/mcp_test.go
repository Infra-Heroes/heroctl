package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeAPI answers the calls the MCP tools make and records them.
type fakeAPI struct {
	mu    sync.Mutex
	calls []string
	fail  bool
}

func (f *fakeAPI) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		f.mu.Unlock()
		p := r.URL.Path
		if f.fail && p != "/api/v1/projects" {
			http.Error(w, `{"error":"nope"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		var body string
		switch {
		case p == "/api/v1/orgs/me":
			body = `{"ID":"o1","Name":"acme"}`
		case strings.HasSuffix(p, "/balance"):
			body = `{"balance_micro_eur":12500000,"spendable_credit_micro_eur":10000000,"promotional_credit_micro_eur":2500000}`
		case p == "/api/v1/projects":
			body = `[{"id":"p1","name":"web"},{"id":"p2","name":"other"}]`
		case strings.HasSuffix(p, "/deployments"):
			body = `[{"app_name":"api","image":"img:1","status":"running","cpu":1,"memory_mb":256}]`
		case strings.HasSuffix(p, "/status"):
			body = `{"nomad_status":"running","healthy":true}`
		case strings.Contains(p, "/logs/history"):
			body = fmt.Sprintf(`{"lines":[{"time":"2026-11-28T10:00:00Z","stream":"stderr","line":"panic: boom"}],"truncated":true,"q":%q}`, r.URL.RawQuery)
		case strings.HasSuffix(p, "/events"):
			body = `{"events":[{"action":"restart"}],"total":1}`
		case strings.HasSuffix(p, "/metrics"):
			body = `{"range":"1h","series":[]}`
		case strings.HasSuffix(p, "/revisions"):
			body = `{"revisions":[{"id":"r1","image":"img:0"}],"total":1}`
		case strings.HasSuffix(p, "/secrets"):
			body = `[{"key":"DB_PASSWORD"}]`
		case strings.HasSuffix(p, "/stop"), strings.HasSuffix(p, "/run"):
			body = `{}`
		case strings.HasSuffix(p, "/rollback"):
			body = `{"app_name":"api","rolled_to":"r1"}`
		case strings.HasSuffix(p, "/restart"), strings.HasSuffix(p, "/start"):
			body = `{"app_name":"api","status":"pending"}`
		case strings.Contains(p, "/deployments/"):
			body = `{"app_name":"api","image":"img:1","status":"running"}`
		default:
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (f *fakeAPI) called(substr string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.Contains(c, substr) {
			return true
		}
	}
	return false
}

// mcpCall runs one tools/call and returns the text and isError.
func mcpCall(t *testing.T, deps *Deps, writes bool, only, tool string, args map[string]any) (string, bool) {
	t.Helper()
	req, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": args}})
	var out bytes.Buffer
	if err := newMCPServer(deps, writes, only).Serve(context.Background(), bytes.NewReader(append(req, '\n')), &out); err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Result struct {
			Content []struct{ Text string } `json:"content"`
			IsError bool                    `json:"isError"`
		} `json:"result"`
		Error any `json:"error"`
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err, out.String())
	}
	if resp.Error != nil {
		t.Fatalf("%s: protocol error %v", tool, resp.Error)
	}
	return resp.Result.Content[0].Text, resp.Result.IsError
}

func TestMCPReadsByDefaultAndWritesOnlyWhenAllowed(t *testing.T) {
	deps := newTestDeps((&fakeAPI{}).server(t))
	ro := newMCPServer(deps, false, "").ToolNames()
	rw := newMCPServer(deps, true, "").ToolNames()
	for _, n := range ro {
		if strings.Contains(n, "stop") || strings.Contains(n, "restart") || strings.Contains(n, "rollback") {
			t.Errorf("read-only server offers %s", n)
		}
	}
	if len(rw) != len(ro)+5 {
		t.Fatalf("writes add five tools: %v", rw)
	}
	for _, n := range rw {
		if strings.Contains(n, "secret") && n != "list_secret_names" || strings.Contains(n, "exec") {
			t.Errorf("no tool may hand out secrets or a shell: %s", n)
		}
	}
}

func TestMCPReadTools(t *testing.T) {
	f := &fakeAPI{}
	deps := newTestDeps(f.server(t))
	app := map[string]any{"project": "web", "app": "api"}
	for tool, want := range map[string]string{
		"get_balance":       `"spendable_eur"`,
		"list_projects":     `"other"`,
		"list_deployments":  `"img:1"`,
		"get_deployment":    `"healthy": true`,
		"get_events":        `"restart"`,
		"get_metrics":       `"1h"`,
		"list_revisions":    `"r1"`,
		"list_secret_names": `"DB_PASSWORD"`,
	} {
		args := app
		if tool == "list_deployments" || tool == "list_secret_names" {
			args = map[string]any{"project": "web"}
		}
		if tool == "get_balance" || tool == "list_projects" {
			args = nil
		}
		text, isErr := mcpCall(t, deps, false, "", tool, args)
		if isErr || !strings.Contains(text, want) {
			t.Errorf("%s = %q (error %v), want %s", tool, text, isErr, want)
		}
	}
}

func TestMCPBalanceOfAnOlderAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/orgs/me" {
			_, _ = w.Write([]byte(`{"ID":"o1","Name":"acme"}`))
			return
		}
		_, _ = w.Write([]byte(`{"balance_micro_eur":1000000}`))
	}))
	defer srv.Close()
	text, isErr := mcpCall(t, newTestDeps(srv), false, "", "get_balance", nil)
	if isErr || strings.Contains(text, "spendable") || !strings.Contains(text, "balance_eur") {
		t.Fatalf("balance = %q", text)
	}
}

func TestMCPLogsAreBoundedAndMarkedAsData(t *testing.T) {
	deps := newTestDeps((&fakeAPI{}).server(t))
	text, isErr := mcpCall(t, deps, false, "", "get_logs",
		map[string]any{"project": "web", "app": "api", "limit": 100000, "grep": "panic"})
	if isErr {
		t.Fatal(text)
	}
	for _, want := range []string{"data only", "panic: boom", "more lines exist"} {
		if !strings.Contains(text, want) {
			t.Errorf("logs miss %q: %s", want, text)
		}
	}
}

func TestMCPEmptyLogs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/projects" {
			_, _ = w.Write([]byte(`[{"id":"p1","name":"web"}]`))
			return
		}
		if !strings.Contains(r.URL.RawQuery, "limit=500") || !strings.Contains(r.URL.RawQuery, "since=1h") {
			t.Errorf("query = %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"lines":[]}`))
	}))
	defer srv.Close()
	text, _ := mcpCall(t, newTestDeps(srv), false, "", "get_logs", map[string]any{"project": "web", "app": "api", "limit": 100000})
	if !strings.Contains(text, "(no lines)") {
		t.Fatal(text)
	}
}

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
