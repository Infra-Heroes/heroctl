package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/workspace"
)

// orgAPI answers the org list and records the X-Hero-Org of every request.
type orgAPI struct {
	mu      sync.Mutex
	headers []string
	execs   []string
}

func (a *orgAPI) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.headers = append(a.headers, r.Header.Get(client.OrgHeader))
		a.mu.Unlock()
		switch {
		case r.URL.Path == "/api/v1/orgs/mine":
			_ = json.NewEncoder(w).Encode(map[string]any{"orgs": []map[string]any{
				{"id": "u1", "zitadel_id": "111", "name": "acme", "role": "owner", "current": true},
				{"id": "u2", "zitadel_id": "222", "name": "Other", "role": "member"},
			}})
		case r.URL.Path == "/api/v1/projects":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "p1", "name": "shop"}})
		case strings.HasSuffix(r.URL.Path, "/exec") && r.Method == http.MethodPatch:
			b, _ := io.ReadAll(r.Body)
			a.mu.Lock()
			a.execs = append(a.execs, r.URL.Path+" "+strings.TrimSpace(string(b)))
			a.mu.Unlock()
			if strings.Contains(r.URL.Path, "/nope/") {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"forbidden"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestOrgsListMarksTheCurrent(t *testing.T) {
	api := &orgAPI{}
	out := runCmd(t, api.server(t), orgsCmd, "list")
	if !strings.Contains(out, "*  acme") || !strings.Contains(out, "Other") || !strings.Contains(out, "222") {
		t.Fatalf("out:\n%s", out)
	}
}

func TestOrgsSwitchSavesTheWorkspace(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HERO_WORKSPACE", "")
	api := &orgAPI{}
	srv := api.server(t)
	if out := runCmd(t, srv, orgsCmd, "switch", "other"); !strings.Contains(out, "Now using org Other.") {
		t.Fatalf("out: %s", out)
	}
	f, err := workspace.Load()
	if err != nil {
		t.Fatal(err)
	}
	if ws := f.Workspaces[workspace.Default]; ws.Org != "222" || ws.OrgName != "Other" {
		t.Fatalf("saved %+v", ws)
	}
	if out := runCmd(t, srv, orgsCmd, "switch", "-"); !strings.Contains(out, "own org") {
		t.Fatalf("out: %s", out)
	}
	f, _ = workspace.Load()
	if ws := f.Workspaces[workspace.Default]; ws.Org != "" {
		t.Fatalf("not reset: %+v", ws)
	}

	deps := newTestDeps(srv)
	cmd := orgsCmd(deps)
	cmd.SetArgs([]string{"switch", "nobody"})
	cmd.SetOut(io.Discard)
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), `not a member of an org "nobody"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestSelectOrgOrder(t *testing.T) {
	api := &orgAPI{}
	srv := api.server(t)
	c := newTestDeps(srv).Client
	ctx := context.Background()

	t.Setenv("HERO_ORG", "")
	if err := selectOrg(ctx, c, "", "999"); err != nil || c.Org() != "999" {
		t.Fatalf("saved: %q %v", c.Org(), err)
	}
	t.Setenv("HERO_ORG", "acme")
	if err := selectOrg(ctx, c, "", "999"); err != nil || c.Org() != "111" {
		t.Fatalf("env: %q %v", c.Org(), err)
	}
	if err := selectOrg(ctx, c, "u2", "999"); err != nil || c.Org() != "222" {
		t.Fatalf("flag: %q %v", c.Org(), err)
	}
	if err := selectOrg(ctx, c, "ghost", ""); err == nil {
		t.Fatal("unknown org accepted")
	}
	if _, err := c.ListProjects(ctx); err != nil {
		t.Fatal(err)
	}
	if last := api.headers[len(api.headers)-1]; last != "222" {
		t.Fatalf("X-Hero-Org = %q", last)
	}

	broken := newTestDeps(httptest.NewServer(http.NotFoundHandler())).Client
	if err := selectOrg(ctx, broken, "acme", ""); err == nil || !strings.Contains(err.Error(), "list orgs") {
		t.Fatalf("err = %v", err)
	}
	cmd := orgsListCmd(&Deps{Client: broken})
	cmd.SetOut(io.Discard)
	if err := cmd.Execute(); err == nil {
		t.Fatal("list without server")
	}
}

func TestConsoleAccess(t *testing.T) {
	api := &orgAPI{}
	srv := api.server(t)
	out := runCmd(t, srv, deploymentsCmd, "console-access", "web", "on", "--project", "shop")
	if !strings.Contains(out, "Console access for web is on.") {
		t.Fatalf("out: %s", out)
	}
	runCmd(t, srv, deploymentsCmd, "console-access", "web", "off", "--project", "shop")
	if got := strings.Join(api.execs, "\n"); got != "/api/v1/projects/p1/deployments/web/exec {\"enabled\":true}\n/api/v1/projects/p1/deployments/web/exec {\"enabled\":false}" {
		t.Fatalf("calls:\n%s", got)
	}
	for _, args := range [][]string{
		{"console-access", "web", "maybe", "--project", "shop"},
		{"console-access", "nope", "on", "--project", "shop"},
		{"console-access", "web", "on", "--project", "ghost"},
	} {
		cmd := deploymentsCmd(newTestDeps(srv))
		cmd.SetArgs(args)
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		if err := cmd.Execute(); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
}

func TestChildEnvCarriesTheOrg(t *testing.T) {
	deps := newTestDeps(httptest.NewServer(http.NotFoundHandler()))
	deps.Client.SetOrg("222")
	if env := strings.Join(childEnv(newRootCmd(), deps), "\n"); !strings.Contains(env, "HERO_ORG=222") {
		t.Fatal("org not passed on")
	}
	opt := tuiOptions(newRootCmd(), deps)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HERO_WORKSPACE", "")
	if err := opt.SwitchOrg(client.MyOrg{ZitadelID: "333", Name: "third"}); err != nil || deps.Client.Org() != "333" {
		t.Fatalf("switch: %q %v", deps.Client.Org(), err)
	}
	t.Setenv("HERO_WORKSPACE", "ghost")
	if err := opt.SwitchOrg(client.MyOrg{ZitadelID: "444"}); err == nil {
		t.Fatal("saved into a missing workspace")
	}
}
