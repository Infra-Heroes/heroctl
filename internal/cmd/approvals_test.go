package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// approvalAPI wants approval ap-1 for stops and rollbacks, and answers the
// approval endpoints.
type approvalAPI struct {
	mu      sync.Mutex
	calls   []string
	headers []string
	bodies  []string
}

func (a *approvalAPI) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		a.mu.Lock()
		a.calls = append(a.calls, r.Method+" "+r.URL.RequestURI())
		a.headers = append(a.headers, r.Header.Get(client.ApprovalHeader))
		a.bodies = append(a.bodies, string(b))
		a.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case p == "/api/v1/projects":
			_, _ = w.Write([]byte(`[{"id":"p1","name":"web"}]`))
		case strings.HasSuffix(p, "/image"):
			if r.Header.Get(client.ApprovalHeader) != "ap-1" {
				w.WriteHeader(http.StatusPreconditionRequired)
				_, _ = w.Write([]byte(`{"error":"approve first","approval_id":"ap-1","action":"deployment.deploy","status":"pending"}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"d1","app_name":"api","previous_image":"img:1","image":"img:2"}`))
		case strings.HasSuffix(p, "/stop") || strings.HasSuffix(p, "/rollback"):
			if r.Header.Get(client.ApprovalHeader) != "ap-1" {
				w.WriteHeader(http.StatusPreconditionRequired)
				_, _ = w.Write([]byte(`{"error":"a person has to approve this first","approval_id":"ap-1","action":"deployment.stop","status":"pending","expires_at":"2026-12-05T10:00:00Z"}`))
				return
			}
			_, _ = w.Write([]byte(`{"app_name":"api","rolled_to":"r1"}`))
		case p == "/api/v1/approvals":
			_, _ = w.Write([]byte(`{"approvals":[{"id":"ap-1","agent":"claude","action":"deployment.stop","method":"POST","path":"/api/v1/projects/p1/deployments/api/stop","status":"pending","expires_at":"2026-12-05T10:00:00Z"}]}`))
		case strings.HasPrefix(p, "/api/v1/approvals/"):
			status := "pending"
			if strings.HasSuffix(p, "/approve") {
				status = "approved"
			} else if strings.HasSuffix(p, "/deny") {
				status = "denied"
			}
			_, _ = w.Write([]byte(`{"id":"ap-1","agent":"claude","action":"deployment.stop","method":"POST","path":"/x","status":"` + status + `"}`))
		case strings.HasPrefix(p, "/api/v1/agent-policies/"):
			_, _ = w.Write([]byte(`{"agent":"claude","require_approval":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestClientApprovalRequired(t *testing.T) {
	api := &approvalAPI{}
	deps := newTestDeps(api.server(t))
	err := deps.Client.StopDeployment(t.Context(), "p1", "api")
	var need *client.ApprovalRequiredError
	if !errors.As(err, &need) || need.ID != "ap-1" || need.Action != "deployment.stop" || need.ExpiresAt.IsZero() {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "--approval ap-1") || !strings.Contains(err.Error(), "approval_id") {
		t.Errorf("message = %s", err)
	}
	// From the context, then from the client.
	if err := deps.Client.StopDeployment(client.WithApproval(t.Context(), "ap-1"), "p1", "api"); err != nil {
		t.Errorf("with context: %v", err)
	}
	deps.Client.SetApproval("ap-1")
	if err := deps.Client.StopDeployment(t.Context(), "p1", "api"); err != nil {
		t.Errorf("with client: %v", err)
	}
	if client.WithApproval(t.Context(), "") != t.Context() {
		t.Error("empty approval changed the context")
	}
}

func TestMCPApproval(t *testing.T) {
	api := &approvalAPI{}
	deps := newTestDeps(api.server(t))
	app := map[string]any{"project": "web", "app": "api"}
	text, isErr := mcpCall(t, deps, true, "", "stop_deployment", app)
	if !isErr || !strings.Contains(text, "ap-1") || !strings.Contains(text, "approval_id") {
		t.Fatalf("first stop = %q", text)
	}
	app["approval_id"] = "ap-1"
	if text, isErr := mcpCall(t, deps, true, "", "stop_deployment", app); isErr {
		t.Errorf("approved stop = %q", text)
	}
	if text, isErr := mcpCall(t, deps, true, "", "rollback_deployment", map[string]any{"project": "web", "app": "api", "revision_id": "r1", "approval_id": "ap-1"}); isErr || !strings.Contains(text, "r1") {
		t.Errorf("approved rollback = %q", text)
	}
	if text, isErr := mcpCall(t, deps, false, "", "get_approval", map[string]any{"approval_id": "ap-1"}); isErr || !strings.Contains(text, "pending") {
		t.Errorf("get_approval = %q", text)
	}
	if text, isErr := mcpCall(t, deps, false, "", "get_approval", nil); !isErr || !strings.Contains(text, "approval_id") {
		t.Errorf("get_approval without id = %q", text)
	}
	if api.headers[len(api.headers)-1] != "" {
		t.Errorf("approval leaked to a later call: %v", api.headers)
	}
}

func TestApprovalsCommands(t *testing.T) {
	api := &approvalAPI{}
	deps := newTestDeps(api.server(t))
	run := func(c interface {
		SetArgs([]string)
		SetOut(io.Writer)
		Execute() error
	}, args ...string) (string, error) {
		var out bytes.Buffer
		c.SetOut(&out)
		c.SetArgs(args)
		err := c.Execute()
		return out.String(), err
	}
	out, err := run(approvalsCmd(deps), "list")
	if err != nil || !strings.Contains(out, "ap-1") || !strings.Contains(out, "deployment.stop") {
		t.Errorf("list: %v %q", err, out)
	}
	if out, err := run(approvalsCmd(deps), "approve", "ap-1"); err != nil || !strings.Contains(out, "approved") {
		t.Errorf("approve: %v %q", err, out)
	}
	if out, err := run(approvalsCmd(deps), "deny", "ap-1"); err != nil || !strings.Contains(out, "denied") {
		t.Errorf("deny: %v %q", err, out)
	}
	if out, err := run(approvalsCmd(deps), "get", "ap-1"); err != nil || !strings.Contains(out, "claude wants deployment.stop") {
		t.Errorf("get: %v %q", err, out)
	}
	if out, err := run(agentsCmd(deps), "approval", "claude", "on"); err != nil || !strings.Contains(out, "asks a person") {
		t.Errorf("on: %v %q", err, out)
	}
	if out, err := run(agentsCmd(deps), "approval", "claude", "off"); err != nil || !strings.Contains(out, "no longer") {
		t.Errorf("off: %v %q", err, out)
	}
	if _, err := run(agentsCmd(deps), "approval", "claude", "maybe"); err == nil {
		t.Error("maybe accepted")
	}
	var policy map[string]bool
	for i, c := range api.calls {
		if strings.HasPrefix(c, "PUT /api/v1/agent-policies/claude") {
			_ = json.Unmarshal([]byte(api.bodies[i]), &policy)
		}
	}
	if policy["require_approval"] {
		t.Errorf("last policy body = %v", policy)
	}
	if !contains(api.calls, "GET /api/v1/approvals?limit=100&status=pending") {
		t.Errorf("calls = %v", api.calls)
	}
}

func TestRootApprovalFlag(t *testing.T) {
	api := &approvalAPI{}
	srv := api.server(t)
	t.Setenv("HERO_API_URL", srv.URL)
	t.Setenv("HERO_TOKEN", "tok")
	t.Setenv("HOME", t.TempDir())
	root := newRootCmd()
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"approvals", "list", "--approval", "ap-9"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if api.headers[len(api.headers)-1] != "ap-9" {
		t.Errorf("flag not sent: %v", api.headers)
	}
	t.Setenv("HERO_APPROVAL", "ap-8")
	root = newRootCmd()
	root.SetOut(io.Discard)
	root.SetArgs([]string{"approvals", "list"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if api.headers[len(api.headers)-1] != "ap-8" {
		t.Errorf("env not sent: %v", api.headers)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestMCPDeployImage(t *testing.T) {
	api := &approvalAPI{}
	deps := newTestDeps(api.server(t))
	args := map[string]any{"project": "web", "app": "api", "image": "img:2"}
	if text, isErr := mcpCall(t, deps, true, "", "deploy_image", args); !isErr || !strings.Contains(text, "ap-1") {
		t.Fatalf("first deploy = %q", text)
	}
	args["approval_id"] = "ap-1"
	text, isErr := mcpCall(t, deps, true, "", "deploy_image", args)
	if isErr || !strings.Contains(text, "img:2") || !strings.Contains(text, "img:1") {
		t.Fatalf("approved deploy = %q", text)
	}
	if !strings.Contains(api.bodies[len(api.bodies)-1], `"image":"img:2"`) {
		t.Errorf("body = %s", api.bodies[len(api.bodies)-1])
	}
	if text, isErr := mcpCall(t, deps, true, "", "deploy_image", map[string]any{"project": "web", "app": "api"}); !isErr || !strings.Contains(text, "image") {
		t.Errorf("without image = %q", text)
	}
}

// hero-api has no further pages, so a full list must say that it may be cut off, and
// not on stdout, where --json promises one value.
func TestApprovalsListSaysWhenThereMayBeMore(t *testing.T) {
	for n, noted := range map[int]bool{99: false, 100: true} {
		items := make([]map[string]any, n)
		for i := range items {
			items[i] = map[string]any{"id": fmt.Sprintf("ap-%d", i), "agent": "claude", "status": "pending"}
		}
		api := newAppAPI(t).on("GET /api/v1/approvals", map[string]any{"approvals": items})
		tb, err := tuiTables(newTestDeps(api.srv).Client)["Approvals"](t.Context(), client.Project{}, "")
		if err != nil || strings.Contains(strings.Join(tb.Header, " "), "there may be more") != noted {
			t.Errorf("%d approvals in the TUI: %v %v", n, tb.Header, err)
		}
		for _, extra := range [][]string{nil, {"--json"}} {
			r := api.run(t, approvalsCmd, "", append([]string{"list"}, extra...)...)
			if r.err != nil {
				t.Fatal(r.err)
			}
			if strings.Contains(r.stderr, "there may be more") != noted || strings.Contains(r.stdout, "there may be more") {
				t.Errorf("%d approvals %v: stderr = %q", n, extra, r.stderr)
			}
			if extra != nil {
				var got []map[string]any
				if err := json.Unmarshal([]byte(r.stdout), &got); err != nil || len(got) != n {
					t.Errorf("stdout is not one array of %d: %v", n, err)
				}
			}
		}
	}
}
