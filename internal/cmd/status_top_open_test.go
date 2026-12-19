package cmd

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func summary(name, status string, more map[string]any) map[string]any {
	m := map[string]any{"id": "dep-" + name, "app_name": name, "status": status, "is_serving": status == "running", "cpu": 1, "memory_mb": 512, "replicas": 1, "hostname": name + ".heroapp.run"}
	for k, v := range more {
		m[k] = v
	}
	return m
}

func statusAPI(t *testing.T) *appAPI {
	a := newAppAPI(t)
	a.on("GET /api/v1/orgs/me", orgMe).on("GET /api/v1/orgs/org-1/balance", orgBalance)
	a.on("GET "+projPath+"/deployments", []map[string]any{
		summary("web", "running", map[string]any{"replicas": 2, "labels": map[string]any{"hero-custom-domains": "www.example.com"}}),
		summary("api", "running", map[string]any{"latest_attempt": map[string]any{"id": "att-1", "status": "failed"}}),
		summary("old", "stopped", nil),
		summary("internal", "running", map[string]any{"service_scope": "internal"}),
	})
	return a
}

func wantText(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
}

func TestStatusShowsAppsBalanceAndWhatNeedsALook(t *testing.T) {
	a := statusAPI(t)
	out, err := runAPI(t, a, statusCmd)
	if err != nil {
		t.Fatal(err)
	}
	wantText(t, out, "Acme", "12.85 EUR", "lasts about", "0.250000 EUR per hour", "3 running of 4, 1 need a look (!)",
		"https://www.example.com", "2 x 1 vCPU, 512 MB", "newer attempt")
	if strings.Contains(out, "internal.heroapp.run") {
		t.Errorf("a private app has no address:\n%s", out)
	}
	for line := range strings.SplitSeq(out, "\n") {
		if strings.Contains(line, " old ") && strings.Contains(line, "nothing serves") {
			t.Errorf("a stopped app is no problem: %s", line)
		}
	}
	if c := a.changes(); len(c) > 0 {
		t.Errorf("status changed something: %v", c)
	}
}

func TestStatusWithoutTheRightToSeeTheBalance(t *testing.T) {
	a := statusAPI(t)
	a.routes["GET /api/v1/orgs/org-1/balance"] = appRoute{status: http.StatusForbidden, body: map[string]any{"error": "no"}}
	a.on("GET "+projPath+"/deployments", []any{})
	out, err := runAPI(t, a, statusCmd)
	if err != nil {
		t.Fatal(err)
	}
	wantText(t, out, "Nothing is deployed yet")
	if strings.Contains(out, "Balance") {
		t.Errorf("no balance was read:\n%s", out)
	}
}

func TestStatusNamesTheProjectThatCannotBeReadAndShowsTheRest(t *testing.T) {
	a := statusAPI(t)
	a.on("GET /api/v1/projects", []map[string]any{{"id": "proj-1", "name": "app"}, {"id": "proj-2", "name": "broken"}})
	out, err := runAPI(t, a, statusCmd)
	if err == nil || !strings.Contains(err.Error(), "project broken") {
		t.Fatalf("err = %v", err)
	}
	wantText(t, out, "web", "api")
}

func TestStatusBalanceWarnings(t *testing.T) {
	zero := int64(0)
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		b    client.Balance
		want string
	}{
		"internal": {client.Balance{BillingMode: "internal"}, "only metered"},
		"old api":  {client.Balance{MicroEUR: 5000000}, "5.00 EUR"},
		"grace":    {client.Balance{SpendableMicroEUR: &zero, GraceUntil: "2026-12-20T12:00:00Z"}, "deployments stop after"},
		"over":     {client.Balance{SpendableMicroEUR: &zero, GraceUntil: "2026-12-18T12:00:00Z"}, "deployments are stopped"},
	} {
		var b bytes.Buffer
		printStatusBalance(&b, &c.b, now)
		if !strings.Contains(b.String(), c.want) {
			t.Errorf("%s: %q", name, b.String())
		}
	}
}

func topAPI(t *testing.T) *appAPI {
	a := newAppAPI(t)
	a.on("GET "+projPath+"/deployments/metrics/current", map[string]any{"deployments": []map[string]any{
		{"app_name": "web", "cpu_percent": 80, "memory_bytes": 536870912, "vcpu": 1, "memory_mb": 512, "allocations": 2},
		{"app_name": "web", "vcpu": 4, "memory_mb": 4096, "allocations": 0},
		{"app_name": "api", "cpu_percent": 90, "memory_bytes": 104857600, "vcpu": 1, "memory_mb": 1024, "allocations": 1},
		{"app_name": "fresh", "vcpu": 1, "memory_mb": 256, "allocations": 1},
		{"app_name": "stopped", "vcpu": 1, "memory_mb": 256, "allocations": 0},
	}})
	return a
}

func TestTopShowsEachRunningAppOnceTheBusiestFirst(t *testing.T) {
	for sort, order := range map[string][]string{"cpu": {"api", "web", "fresh"}, "memory": {"web", "api", "fresh"}, "name": {"api", "fresh", "web"}} {
		out, err := runAPI(t, topAPI(t), topCmd, "--sort", sort)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(out), "\n")
		if len(lines) != 4 {
			t.Fatalf("%s: want a header and 3 apps:\n%s", sort, out)
		}
		for i, app := range order {
			if f := strings.Fields(lines[i+1]); f[1] != app {
				t.Errorf("--sort %s, row %d = %s, want %s", sort, i, f[1], app)
			}
		}
		// 80 % over two instances is 40 % each; 512 MiB of 2 x 512 MB is half.
		wantText(t, out, "40.0 %", "512.0 MiB", "1.0 GiB", "M-bM-^VM-^HM-bM-^VM-^HM-bM-^VM-^HM-bM-^VM-^HM-bM-^VM-^HM-bM-^VM-^QM-bM-^VM-^QM-bM-^VM-^QM-bM-^VM-^QM-bM-^VM-^Q")
	}
}

func TestTopRefusesBadFlagsAndNamesWhatFailed(t *testing.T) {
	for _, args := range [][]string{{"--sort", "size"}, {"--interval", "1s"}} {
		a := topAPI(t)
		if _, err := runAPI(t, a, topCmd, args...); err == nil || len(a.all()) > 0 {
			t.Errorf("%v: err %v, requests %v", args, err, a.all())
		}
	}
	a := newAppAPI(t)
	out, err := runAPI(t, a, topCmd, "--project", "app")
	if err == nil || !strings.Contains(err.Error(), "project app") {
		t.Errorf("err = %v", err)
	}
	wantText(t, out, "No app is running.")
	if _, err := runAPI(t, a, topCmd, "--project", "nope"); err == nil {
		t.Error("an unknown project is an error")
	}
	a.failAfterProject = true
	a.routes["GET /api/v1/projects"] = appRoute{status: 500}
	if _, err := runAPI(t, a, topCmd); err == nil {
		t.Error("no projects, no table")
	}
}

func TestWatchTopKeepsGoingAfterAFailureAndEndsWithTheContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var b bytes.Buffer
	n := 0
	err := watchTop(ctx, &b, time.Millisecond, func() ([]topRow, error) {
		n++
		switch n {
		case 1:
			return nil, errors.New("the network is away")
		case 2:
			return []topRow{{Project: "app", AppName: "web", Instances: 1}}, nil
		}
		cancel()
		return nil, ctx.Err()
	})
	if err != nil || n != 3 {
		t.Fatalf("err %v after %d readings", err, n)
	}
	wantText(t, b.String(), "the network is away", "web", "Ctrl-C ends")

	denied := &client.StatusError{Code: http.StatusUnauthorized, Message: "token expired"}
	if err := watchTop(context.Background(), &b, time.Hour, func() ([]topRow, error) { return nil, denied }); !errors.Is(err, denied) {
		t.Errorf("a login that ended must end top, got %v", err)
	}
}

func openAPI(t *testing.T, app map[string]any) *appAPI {
	a := newAppAPI(t)
	return a.on("GET "+projPath+"/deployments/web", app)
}

func TestOpenPrintsTheAddress(t *testing.T) {
	own := map[string]any{"labels": map[string]any{"hero-custom-domains": "www.example.com,example.com"}}
	for name, c := range map[string]struct {
		app  map[string]any
		args []string
		want string
	}{
		"platform address": {summary("web", "running", nil), nil, "https://web.heroapp.run\n"},
		"own domain":       {summary("web", "running", own), nil, "https://www.example.com\n"},
		"console":          {summary("web", "running", nil), []string{"--console"}, consolePage("proj-1", "web") + "\n"},
	} {
		out, err := runAPI(t, openAPI(t, c.app), openCmd, append([]string{"web", "--project", "app"}, c.args...)...)
		if err != nil || out != c.want {
			t.Errorf("%s: %q, %v", name, out, err)
		}
	}
	_, err := runAPI(t, openAPI(t, summary("web", "running", map[string]any{"service_scope": "internal"})), openCmd, "web", "--project", "app")
	if err == nil || !strings.Contains(err.Error(), "--console") {
		t.Errorf("a private app: %v", err)
	}
}

// The number is hero-platform's (instance_key); a page it does not know is a 404.
func TestConsolePageIsTheOneThePlatformUses(t *testing.T) {
	if got := consolePage("871e80ce-ac08-42a0-84e8-93b61962df3a", "platform"); got != consoleURL+"/deployments/311921631" {
		t.Error(got)
	}
}

func TestOpenOpensTheBrowserOnATerminal(t *testing.T) {
	oldBrowse, oldInteractive := browse, interactive
	t.Cleanup(func() { browse, interactive = oldBrowse, oldInteractive })
	interactive = func() bool { return true }
	var opened string
	browse = func(u string) error { opened = u; return nil }
	out, err := runAPI(t, openAPI(t, summary("web", "running", nil)), openCmd, "web", "--project", "app")
	if err != nil || opened != "https://web.heroapp.run" {
		t.Fatalf("opened %q, %v", opened, err)
	}
	wantText(t, out, "Opening https://web.heroapp.run")

	browse = func(string) error { return errors.New("no browser here") }
	out, err = runAPI(t, openAPI(t, summary("web", "running", nil)), openCmd, "web", "--project", "app")
	if err != nil {
		t.Fatal(err)
	}
	wantText(t, out, "https://web.heroapp.run")

	opened = ""
	browse = func(u string) error { opened = u; return nil }
	if _, err := runAPI(t, openAPI(t, summary("web", "running", nil)), openCmd, "web", "--project", "app", "--print"); err != nil || opened != "" {
		t.Errorf("--print opened %q, %v", opened, err)
	}
}

func TestOverviewJSON(t *testing.T) {
	for _, c := range []jsonCase{
		{name: "status", root: statusCmd, setup: func(_ *testing.T, a *appAPI) {
			src := statusAPI(t)
			for k, r := range src.routes {
				a.routes[k] = r
			}
		}, keys: ks("org_id", "org", "balance", "running", "attention", "apps"), fields: map[string]any{"org": "Acme", "running": 3.0, "attention": 1.0}},
		{name: "top", root: topCmd, setup: func(_ *testing.T, a *appAPI) {
			for k, r := range topAPI(t).routes {
				a.routes[k] = r
			}
		}, keys: ks("apps")},
		{name: "open", root: openCmd, args: []string{"web", "--project", "app"}, setup: func(_ *testing.T, a *appAPI) {
			a.on("GET "+projPath+"/deployments/web", summary("web", "running", nil))
		}, keys: ks("app_name", "project", "url", "console"), fields: map[string]any{"url": "https://web.heroapp.run", "console": false}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := c.prepare(t)
			r := a.run(t, c.root, "", append(c.args, "--json")...)
			if r.err != nil {
				t.Fatal(r.err)
			}
			c.checkResult(t, a, r.stdout)
		})
	}
}
