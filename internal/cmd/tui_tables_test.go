package cmd

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// tablesAPI answers the requests the TUI tables make, with fixed data.
func tablesAPI(t *testing.T) *httptest.Server {
	t.Helper()
	body := map[string]string{
		"/api/v1/projects": `[{"id":"p1","name":"shop"}]`,
		"/api/v1/projects/p1/deployments": `[
			{"app_name":"web","status":"running","hostname":"web.heroapp.run","created_at":"2026-01-01T00:00:00Z","labels":{"hero-custom-domains":"www.example.org, shop.example.org"}},
			{"app_name":"web","status":"stopped","hostname":"old.heroapp.run","created_at":"2025-01-01T00:00:00Z"},
			{"app_name":"box","kind":"sandbox","status":"running","cpu":1,"memory_mb":512,"created_at":"2026-01-02T00:00:00Z","labels":{"hero.custom_domains":"box.example.org"}}]`,
		"/api/v1/projects/p1/deployments/web":           `{"app_name":"web","env":{"B":"2","A":"1"}}`,
		"/api/v1/projects/p1/deployments/web/revisions": `{"revisions":[{"id":"aaaaaaaa-1111","image":"reg/web:2","current":true,"created_at":"2026-01-01T00:00:00Z"}]}`,
		"/api/v1/projects/p1/deployments/web/runs":      `{"runs":[{"run":"r1","started":"2026-01-01T00:00:00Z","seconds":3,"exit_code":0},{"run":"r2","started":"2026-01-01T00:00:00Z"}]}`,
		"/api/v1/projects/p1/deployments/web/alerts":    `{"alerts":[]}`,
		"/api/v1/projects/p1/secrets":                   `[{"key":"DB_URL"}]`,
		"/api/v1/projects/p1/volumes":                   `[{"id":"v1","name":"data","size_gb":1,"status":"ready"}]`,
		"/api/v1/projects/p1/volumes/v1/snapshots":      `{"snapshots":[{"name":"auto-1","size_bytes":2048}]}`,
		"/api/v1/teams":          `{"teams":[{"name":"ops"}]}`,
		"/api/v1/tokens":         `[{"id":"t1","name":"ci","scope":"deploy"}]`,
		"/api/v1/balance/ledger": `{"entries":[{"delta_eur":1.5,"reason":"topup"}]}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := body[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"down"}`))
			return
		}
		_, _ = w.Write([]byte(b))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestTUITables(t *testing.T) {
	c := newTestDeps(tablesAPI(t)).Client
	ts := tuiTables(c)
	p := client.Project{ID: "p1", Name: "shop"}
	rows := func(name string) [][]string {
		t.Helper()
		tb, err := ts[name](context.Background(), p, "web")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return tb.Rows
	}
	if r := rows("Sandboxes"); len(r) != 1 || r[0][0] != "box" || r[0][3] != "512" {
		t.Fatalf("sandboxes %v", r)
	}
	if r := rows("Domains"); len(r) != 4 || r[0][0] != "box.example.org" || r[1][2] != "custom" || r[3][0] != "www.example.org" {
		t.Fatalf("domains %v", r)
	}
	if r := rows("Env"); len(r) != 2 || r[0][0] != "A" {
		t.Fatalf("env %v", r)
	}
	if r := rows("Revisions"); len(r) != 1 || r[0][6] != "current" {
		t.Fatalf("revisions %v", r)
	}
	if r := rows("Runs"); len(r) != 2 || r[0][2] != "3" || r[1][3] != "running" {
		t.Fatalf("runs %v", r)
	}
	if r := rows("Snapshots"); len(r) != 1 || r[0][1] != "auto-1" {
		t.Fatalf("snapshots %v", r)
	}
	for _, n := range []string{"Alerts", "Secrets", "Volumes", "Teams", "Tokens", "Ledger"} {
		rows(n)
	}

	// Every table reports the API's error.
	down := newTestDeps(httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))).Client
	for name, f := range tuiTables(down) {
		if _, err := f(context.Background(), p, "web"); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestDomainsList(t *testing.T) {
	out := runCmd(t, tablesAPI(t), domainsCmd, "list", "--project", "shop")
	for _, want := range []string{"DOMAIN", "www.example.org   web  custom", "web.heroapp.run   web  platform"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "old.heroapp.run") {
		t.Fatal("an old revision's address")
	}
	if got := projectDomains(nil); got != nil {
		t.Fatalf("empty: %v", got)
	}
}

func TestChooseReplica(t *testing.T) {
	var out bytes.Buffer
	r, err := chooseReplica(strings.NewReader("2\n"), &out, []string{"a", "b"})
	if err != nil || r != "b" || !strings.Contains(out.String(), "Which one? [1-2]") {
		t.Fatalf("%q %v %q", r, err, out.String())
	}
	for _, in := range []string{"", "3\n", "x\n"} {
		if _, err := chooseReplica(strings.NewReader(in), &out, []string{"a"}); err == nil {
			t.Errorf("%q: no error", in)
		}
	}
	if _, err := chooseReplica(strings.NewReader("1\n"), &out, nil); err == nil {
		t.Error("no replicas")
	}
}

func TestTUIHistory(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HERO_WORKSPACE", "")
	if h := loadHistory(); h != nil {
		t.Fatalf("fresh %v", h)
	}
	saveHistory([]string{"balance", "projects list"})
	if h := loadHistory(); !slices.Equal(h, []string{"balance", "projects list"}) {
		t.Fatalf("loaded %v", h)
	}
}
