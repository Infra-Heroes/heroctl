package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	// unhealthy: the app does not come up.
	unhealthy bool
}

func (f *fakeAPI) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		b, _ := io.ReadAll(r.Body)
		f.calls = append(f.calls, r.Method+" "+r.URL.Path+" "+r.Header.Get("X-Hero-Approval")+" "+string(b))
		f.mu.Unlock()
		p := r.URL.Path
		if f.fail && (p != "/api/v1/projects" || r.Method == http.MethodPost) {
			http.Error(w, `{"error":"nope"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		var body string
		switch {
		case r.Method == http.MethodPost && p == "/api/v1/projects":
			body = `{"id":"p3","name":"new"}`
		case r.Method == http.MethodPost && strings.HasSuffix(p, "/deployments"):
			body = `{"app_name":"box","kind":"sandbox","status":"pending","hostname":"box.heroapp.run"}`
		case r.Method != http.MethodGet && (strings.HasSuffix(p, "/reset") || strings.HasSuffix(p, "/resources") ||
			strings.HasSuffix(p, "/domains") || strings.HasSuffix(p, "/env") || strings.HasSuffix(p, "/secrets")):
			body = `{}`
		case p == "/api/v1/orgs/me":
			body = `{"ID":"o1","Name":"acme"}`
		case strings.HasSuffix(p, "/balance"):
			body = `{"balance_micro_eur":12500000,"spendable_credit_micro_eur":10000000,"promotional_credit_micro_eur":2500000,"burn_micro_eur_hour":7500,"hours_left":1333.3}`
		case p == "/api/v1/projects":
			body = `[{"id":"p1","name":"web"},{"id":"p2","name":"other"}]`
		case strings.HasSuffix(p, "/deployments"):
			body = `[{"app_name":"api","image":"img:0","status":"stopped"},{"id":"d1","app_name":"api","image":"img:1","status":"running","cpu":1,"memory_mb":256}]`
		case strings.HasSuffix(p, "/status"):
			body = `{"nomad_status":"running","healthy":true}`
			if f.unhealthy {
				body = `{"nomad_status":"pending","healthy":false}`
			}
		case strings.HasSuffix(p, "/deployment-status/d1"):
			body = `{"deployment_id":"d1","readiness":"ready","ready":true,"terminal":true,"healthy":true,"reason":"it serves"}`
			if f.unhealthy {
				body = `{"deployment_id":"d1","readiness":"failed","terminal":true,"reason":"the app exits right after it starts","failure":"exit code 3"}`
			}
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
			body = `{"id":"d1","app_name":"api","image":"img:1","status":"running","env":{"A":"1","B":"secret:B"}}`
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
	if len(rw) != len(ro)+15 {
		t.Fatalf("writes add 15 tools: %v", rw)
	}
	for _, n := range rw {
		if strings.Contains(n, "secret") && n != "list_secret_names" && n != "set_secret" || strings.Contains(n, "exec") {
			t.Errorf("no tool may hand out secrets or a shell: %s", n)
		}
	}
}

func TestMCPReadTools(t *testing.T) {
	f := &fakeAPI{}
	deps := newTestDeps(f.server(t))
	app := map[string]any{"project": "web", "app": "api"}
	for tool, want := range map[string]string{
		"get_balance":       `"cost_per_hour_eur": "0.01"`,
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

// An agent that only sees "not healthy" polls until it gives up.
func TestMCPDeploymentSaysWhyItIsNotHealthy(t *testing.T) {
	app := map[string]any{"project": "web", "app": "api"}
	text, isErr := mcpCall(t, newTestDeps((&fakeAPI{unhealthy: true}).server(t)), false, "", "get_deployment", app)
	for _, want := range []string{`"healthy": false`, `"readiness": "failed"`, `"reason": "the app exits right after it starts"`, `"failure": "exit code 3"`} {
		if isErr || !strings.Contains(text, want) {
			t.Errorf("%s missing in %s", want, text)
		}
	}
	if text, _ = mcpCall(t, newTestDeps((&fakeAPI{}).server(t)), false, "", "get_deployment", app); strings.Contains(text, "readiness") {
		t.Errorf("a healthy app needs no reason: %s", text)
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

// "required" is an array or absent, never null: strict clients reject null.
func TestMCPSchemasHaveNoNullRequired(t *testing.T) {
	s := newMCPServer(&Deps{}, true, "")
	out := new(bytes.Buffer)
	if err := s.Serve(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n"), out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), `"required":null`) {
		t.Fatalf("null required in %s", out.String())
	}
}

func TestMCPListDeploymentsShowsOnlyTheCurrentRowPerApp(t *testing.T) {
	deps := newTestDeps((&fakeAPI{}).server(t))
	text, isErr := mcpCall(t, deps, false, "", "list_deployments", map[string]any{"project": "web"})
	if isErr || strings.Contains(text, "img:0") || strings.Count(text, `"app": "api"`) != 1 {
		t.Fatalf("%v %s", isErr, text)
	}
}
