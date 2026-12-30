package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Infra-Heroes/heroctl/internal/auth"
)

func TestAgentAndTrashEndpoints(t *testing.T) {
	ctx := context.Background()
	limit, vms := 2.5, 3
	for _, tc := range []struct {
		name         string
		call         func(c *Client) error
		method, path string
		body, reply  string
	}{
		{"approvals", func(c *Client) error { _, err := c.ListApprovals(ctx, ""); return err }, "GET", "/api/v1/approvals?limit=100", "", `{"approvals":[]}`},
		{"approvals by status", func(c *Client) error { _, err := c.ListApprovals(ctx, "pending"); return err }, "GET", "/api/v1/approvals?limit=100&status=pending", "", `{}`},
		{"approval", func(c *Client) error { _, err := c.GetApproval(ctx, "a/1"); return err }, "GET", "/api/v1/approvals/a%2F1", "", `{}`},
		{"approve", func(c *Client) error { _, err := c.DecideApproval(ctx, "a1", "approve"); return err }, "POST", "/api/v1/approvals/a1/approve", "", `{}`},
		{"agent policy", func(c *Client) error { return c.SetAgentApproval(ctx, "bot", true) }, "PUT", "/api/v1/agent-policies/bot", `{"require_approval":true}`, ``},
		{"agent budgets", func(c *Client) error { _, err := c.ListAgentBudgets(ctx); return err }, "GET", "/api/v1/agent-budgets", "", `{"budgets":[]}`},
		{"agent budget", func(c *Client) error { _, err := c.SetAgentBudget(ctx, "bot", &limit, &vms); return err }, "PUT", "/api/v1/agent-budgets/bot", `{"daily_limit_eur":2.5,"max_vms":3}`, `{}`},
		{"agent budget off", func(c *Client) error { return c.DeleteAgentBudget(ctx, "bot") }, "DELETE", "/api/v1/agent-budgets/bot", "", ``},
		{"agent stop", func(c *Client) error { _, err := c.KillAgent(ctx, "bot"); return err }, "POST", "/api/v1/agents/bot/kill", "", `{}`},
		{"agent unblock", func(c *Client) error { _, err := c.UnblockAgent(ctx, "bot"); return err }, "POST", "/api/v1/agents/bot/unblock", "", `{}`},
		{"egress", func(c *Client) error { _, err := c.GetProjectEgress(ctx, "p1"); return err }, "GET", "/api/v1/projects/p1/egress", "", `{}`},
		{"egress set", func(c *Client) error {
			_, err := c.SetProjectEgress(ctx, "p1", "allow", []EgressRule{{Target: "a.example", Proto: "tcp", Port: 443}, {Target: "10.0.0.0/8"}})
			return err
		}, "PUT", "/api/v1/projects/p1/egress", `{"mode":"allow","rules":[{"port":443,"proto":"tcp","target":"a.example"},{"target":"10.0.0.0/8"}]}`, `{}`},
		{"my orgs", func(c *Client) error { _, err := c.ListMyOrgs(ctx); return err }, "GET", "/api/v1/orgs/mine", "", `{"orgs":[]}`},
		{"exec switch", func(c *Client) error { return c.SetExecEnabled(ctx, "p1", "web", false) }, "PATCH", "/api/v1/projects/p1/deployments/web/exec", `{"enabled":false}`, ``},
		{"trash", func(c *Client) error { _, err := c.ListTrash(ctx, "p1"); return err }, "GET", "/api/v1/trash?project_id=p1", "", `[]`},
		{"trash restore", func(c *Client) error { _, err := c.RestoreTrash(ctx, "t1", "web2"); return err }, "POST", "/api/v1/trash/t1/restore", `{"name":"web2"}`, `{}`},
		{"trash purge", func(c *Client) error { return c.PurgeTrash(ctx, "t1") }, "DELETE", "/api/v1/trash/t1", "", ``},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, got := serve(t, 200, tc.reply)
			if err := tc.call(c); err != nil {
				t.Fatal(err)
			}
			if len(*got) != 1 {
				t.Fatalf("%d requests", len(*got))
			}
			r := (*got)[0]
			if r.method != tc.method || r.path != tc.path || strings.TrimSpace(r.body) != tc.body {
				t.Errorf("%s %s %q, want %s %s %q", r.method, r.path, r.body, tc.method, tc.path, tc.body)
			}
			// What the platform refuses has to arrive as an error.
			c, _ = serve(t, 403, `{"error":"not allowed"}`)
			if err := tc.call(c); err == nil || !strings.Contains(err.Error(), "not allowed") {
				t.Errorf("a refusal came back as %v", err)
			}
		})
	}
}

// Two rows of one app are its old and its new version; the one that runs counts.
func TestCurrentUsageShowsAnAppOnce(t *testing.T) {
	c, _ := serve(t, 200, `{"deployments":[{"app_name":"web","allocations":2},{"app_name":"web","allocations":0},{"app_name":"api","allocations":1}]}`)
	got, err := c.ListCurrentUsage(context.Background(), "p1")
	if err != nil || len(got) != 2 || got[0].AppName != "api" || got[1].Allocations != 2 {
		t.Errorf("usage = %+v, %v", got, err)
	}
}

func TestRemovingSaysHowLongItStaysInTheTrash(t *testing.T) {
	until := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if query = r.URL.RawQuery; query == "" {
			w.Header().Set(TrashUntilHeader, until.Format(time.RFC3339))
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "auth.invalid", "cid", &auth.Token{AccessToken: "tok", Expiry: time.Now().Add(time.Hour)})
	ctx := context.Background()
	for name, remove := range map[string]func(permanent bool) (time.Time, error){
		"project":    func(p bool) (time.Time, error) { return c.RemoveProject(ctx, "p1", p) },
		"deployment": func(p bool) (time.Time, error) { return c.RemoveDeployment(ctx, "p1", "web", p) },
		"volume":     func(p bool) (time.Time, error) { return c.RemoveVolume(ctx, "p1", "v1", p) },
		"secret":     func(p bool) (time.Time, error) { return c.RemoveSecret(ctx, "p1", "KEY", p) },
		"sandbox":    func(p bool) (time.Time, error) { return c.ResetSandbox(ctx, "p1", "box", p) },
	} {
		if got, err := remove(false); err != nil || !got.Equal(until) {
			t.Errorf("%s: until %v, %v", name, got, err)
		}
		if got, err := remove(true); err != nil || !got.IsZero() || query != "permanent=true" {
			t.Errorf("%s for good: until %v, %v, query %q", name, got, err, query)
		}
	}
}

func TestMaintenanceIsReadWithoutALogin(t *testing.T) {
	answer, code := `{"windows":[{"id":"m1","message":"update","active":true}]}`, http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/maintenance" || r.Header.Get("Authorization") != "" {
			t.Errorf("%s with %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(answer))
	}))
	ctx := context.Background()
	got, err := FetchMaintenance(ctx, srv.URL+"/", time.Second)
	if err != nil || len(got) != 1 || !got[0].Active {
		t.Errorf("windows = %+v, %v", got, err)
	}
	for _, bad := range []struct {
		answer string
		code   int
	}{{answer, 503}, {"no json", 200}} {
		answer, code = bad.answer, bad.code
		if _, err := FetchMaintenance(ctx, srv.URL, time.Second); err == nil {
			t.Errorf("%d %q is no error", bad.code, bad.answer)
		}
	}
	srv.Close()
	if _, err := FetchMaintenance(ctx, srv.URL, time.Second); err == nil {
		t.Error("nobody there is no error")
	}
	if _, err := FetchMaintenance(ctx, "://", time.Second); err == nil {
		t.Error("no address is no error")
	}
}

func TestApprovalTravelsWithTheRequest(t *testing.T) {
	c, _ := serve(t, 200, "")
	c.SetApproval("from-flag")
	ctx := context.Background()
	if got := c.approvalFor(WithApproval(ctx, "from-call")); got != "from-call" {
		t.Errorf("the call's own approval lost to %q", got)
	}
	if got := c.approvalFor(WithApproval(ctx, "")); got != "from-flag" {
		t.Errorf("approval = %q", got)
	}
	var err error = &ApprovalRequiredError{ID: "a1", Action: "delete"}
	var want *ApprovalRequiredError
	if !errors.As(err, &want) || !strings.Contains(err.Error(), "heroctl approvals approve a1") {
		t.Errorf("%v", err)
	}
}
