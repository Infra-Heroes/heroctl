package cmd

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

// ── deployments list ─────────────────────────────────────────────────────────

func listRun(t *testing.T, l *listAPI, args ...string) cmdRun {
	t.Helper()
	srv := l.server(t)
	return runUnder(t, context.Background(), deploymentsCmd(newTestDeps(srv)), "", append([]string{"deployments", "list", "--project", "app"}, args...)...)
}

var listRowKeys = []string{"app_name", "deployment_id", "status", "url", "hostname", "service_scope", "image", "cpu", "memory_mb", "port",
	"replicas", "min_replicas", "max_replicas", "created_at"}

func TestListJSON_OneObjectPerApp(t *testing.T) {
	web := drow("w2", "web", "running")
	web["is_serving"], web["attempt_count"] = true, 4
	web["latest_attempt"] = map[string]any{"id": "w3", "status": "failed", "image": "img/web:w3", "created_at": "2026-12-02T10:00:00Z", "updated_at": "2026-12-02T10:05:00Z"}
	web["staged"] = map[string]any{"id": "w4", "status": "staged", "image": "img/web:w4", "created_at": "2026-12-03T10:00:00Z", "next_url": "https://web--next.example"}
	web["env"] = map[string]any{"PLAIN": "hunter2"}
	priv := drow("p1", "db", "running")
	priv["hostname"], priv["service_scope"] = "", "internal"
	priv["is_serving"], priv["attempt_count"] = true, 1
	r := listRun(t, &listAPI{perApp: []map[string]any{priv, web}}, "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	mustNotContain(t, "stdout", r.stdout, "hunter2", `"env"`)
	rows := jsonArray(t, r.stdout)
	if len(rows) != 2 {
		t.Fatalf("rows = %d", len(rows))
	}
	db, w := rows[0].(map[string]any), rows[1].(map[string]any)
	hasKeys(t, w, append([]string{"is_serving", "attempt_count", "latest_attempt", "staged"}, listRowKeys...)...)
	hasFields(t, w, map[string]any{
		"app_name": "web", "deployment_id": "w2", "status": "running", "is_serving": true, "url": "https://web.example", "hostname": "web.example",
		"service_scope": "public", "image": "img/web:w2", "cpu": float64(1), "memory_mb": float64(256), "port": float64(80),
		"replicas": float64(1), "min_replicas": float64(1), "max_replicas": float64(1), "created_at": "2026-12-01T10:00:00Z", "attempt_count": float64(4),
		"latest_attempt": map[string]any{"deployment_id": "w3", "status": "failed", "image": "img/web:w3", "created_at": "2026-12-02T10:00:00Z", "updated_at": "2026-12-02T10:05:00Z"},
		"staged":         map[string]any{"deployment_id": "w4", "status": "staged", "image": "img/web:w4", "created_at": "2026-12-03T10:00:00Z", "next_url": "https://web--next.example"},
	})
	// A private app has no hostname: no URL, not an invented one.
	hasFields(t, db, map[string]any{"app_name": "db", "url": nil, "hostname": nil, "service_scope": "internal", "latest_attempt": nil, "staged": nil})
	if r.stderr != "" {
		t.Errorf("stderr = %q", r.stderr)
	}
}

func TestListJSON_AnEmptyProjectIsAnEmptyArray(t *testing.T) {
	for _, args := range [][]string{{"--json"}, {"--json", "--history"}} {
		r := listRun(t, &listAPI{perApp: []map[string]any{}, history: []map[string]any{}}, args...)
		if r.err != nil {
			t.Fatal(r.err)
		}
		if got := jsonArray(t, r.stdout); len(got) != 0 {
			t.Errorf("%v: %v", args, got)
		}
		if strings.TrimSpace(r.stdout) != "[]" {
			t.Errorf("%v: stdout = %q, want []", args, r.stdout)
		}
		mustNotContain(t, "stdout", r.stdout, "No deployments")
	}
}

func TestListJSON_HistoryIsEveryAttempt(t *testing.T) {
	r := listRun(t, &listAPI{history: attempts()}, "--json", "--history")
	if r.err != nil {
		t.Fatal(r.err)
	}
	rows := jsonArray(t, r.stdout)
	if len(rows) != 6 {
		t.Fatalf("rows = %d, want every attempt", len(rows))
	}
	first := rows[0].(map[string]any)
	hasKeys(t, first, listRowKeys...)
	hasFields(t, first, map[string]any{"app_name": "web", "deployment_id": "w1", "status": "stopped", "url": "https://web.example"})
	if _, has := first["is_serving"]; has {
		t.Error("a history row has no is_serving")
	}
}

func TestListTextOutputStaysOnStdout(t *testing.T) {
	l := &listAPI{perApp: perAppView()}
	r := listRun(t, l)
	if r.err != nil {
		t.Fatal(r.err)
	}
	mustContain(t, "stdout", r.stdout, "APP", "NOTES", "web", "jobs", "--history")
	if r.stderr != "" {
		t.Errorf("stderr = %q", r.stderr)
	}
	r = listRun(t, &listAPI{perApp: []map[string]any{}})
	if r.stdout != "No deployments for this project.\n" {
		t.Errorf("stdout = %q", r.stdout)
	}
	r = listRun(t, &listAPI{history: attempts()}, "--history")
	mustContain(t, "stdout", r.stdout, "APP", "STATUS", "REPLICAS", "web")
}

// ── deployments get ──────────────────────────────────────────────────────────

var getKeys = []string{"app_name", "project", "serving", "deployment_id", "live_revision_id", "live_revision_reason", "status",
	"vm", "readiness", "ready", "terminal", "reason", "check", "failure", "readiness_error", "healthy",
	"url", "hostname", "service_scope", "image", "cpu", "memory_mb", "port", "replicas", "min_replicas", "max_replicas",
	"health_path", "health_check_type", "labels", "created_at", "logs_command", "latest_attempt", "staged"}

func getJSON(t *testing.T, d *detailAPI) (cmdRun, map[string]any) {
	t.Helper()
	srv := d.server(t)
	r := runUnder(t, context.Background(), deploymentsCmd(newTestDeps(srv)), "", "deployments", "get", "web", "--project", "app", "--json")
	if r.err != nil {
		t.Fatalf("get: %v\n%s", r.err, r.stderr)
	}
	return r, jsonObject(t, r.stdout)
}

func TestGetJSON_TheServingDeploymentWithANewerAttemptAndAStagedVersion(t *testing.T) {
	live := "01a1d9e6-aaaa-7000-8000-00000000a1b2"
	d := &detailAPI{
		detail: map[string]any{
			"id": "w3", "app_name": "web", "status": "failed", "image": "img/web:w3", "hostname": "web.example", "service_scope": "public",
			"replicas": 1, "min_replicas": 1, "max_replicas": 3, "labels": map[string]any{"team": "shop"},
			"env":            map[string]any{"PLAIN": "hunter2"},
			"serving":        map[string]any{"id": "w2", "status": "running", "image": "img/web:w2", "created_at": "2026-12-01T10:00:00Z", "cpu": 2, "memory_mb": 512, "replicas": 2, "port": 8080, "health_path": "/healthz", "health_check_type": "http", "live_revision_id": live},
			"latest_attempt": map[string]any{"id": "w3", "status": "failed", "image": "img/web:w3", "created_at": "2026-12-02T10:00:00Z"},
			"staged":         map[string]any{"id": "w4", "status": "staged", "image": "img/web:w4", "created_at": "2026-12-03T10:00:00Z", "next_url": "https://web--next.example"},
		},
		readiness: map[string]map[string]any{
			"w2": {"readiness": "ready", "ready": true, "terminal": true, "vm": "running", "check": "GET /healthz"},
			"w3": {"readiness": "failed", "terminal": true},
		},
	}
	r, m := getJSON(t, d)
	hasKeys(t, m, getKeys...)
	hasFields(t, m, map[string]any{
		"app_name": "web", "project": "app", "serving": true, "deployment_id": "w2", "live_revision_id": live, "live_revision_reason": nil,
		"status": "running", "vm": "running", "readiness": "ready", "ready": true, "terminal": true, "reason": nil, "check": "GET /healthz", "failure": nil,
		"readiness_error": nil, "healthy": nil,
		"url": "https://web.example", "hostname": "web.example", "service_scope": "public", "image": "img/web:w2",
		"cpu": float64(2), "memory_mb": float64(512), "port": float64(8080), "replicas": float64(2), "min_replicas": float64(1), "max_replicas": float64(3),
		"health_path": "/healthz", "health_check_type": "http", "labels": map[string]any{"team": "shop"}, "created_at": "2026-12-01T10:00:00Z",
		"logs_command":   "heroctl logs web --project app",
		"latest_attempt": map[string]any{"deployment_id": "w3", "status": "failed", "image": "img/web:w3", "created_at": "2026-12-02T10:00:00Z", "readiness": "failed"},
		"staged":         map[string]any{"deployment_id": "w4", "status": "staged", "image": "img/web:w4", "created_at": "2026-12-03T10:00:00Z", "next_url": "https://web--next.example"},
	})
	mustNotContain(t, "stdout", r.stdout, "hunter2", `"env"`)
}

func TestGetJSON_NothingServesShowsTheLatestAttempt(t *testing.T) {
	d := &detailAPI{
		detail: map[string]any{"id": "w3", "app_name": "web", "status": "failed", "image": "img/web:w3", "serving": nil,
			"latest_attempt": map[string]any{"id": "w3", "status": "failed", "image": "img/web:w3", "created_at": "2026-12-02T10:00:00Z"}},
		readiness: map[string]map[string]any{"w3": {"readiness": "failed", "terminal": true, "vm": "none", "reason": "the rollout failed"}},
	}
	_, m := getJSON(t, d)
	hasFields(t, m, map[string]any{"serving": false, "deployment_id": "w3", "live_revision_id": nil, "readiness": "failed", "reason": "the rollout failed",
		"latest_attempt": nil, "labels": map[string]any{}, "url": nil, "hostname": nil, "service_scope": "public", "health_path": nil})
}

func TestGetJSON_AnAPIThatDoesNotSayWhatServesIsNull(t *testing.T) {
	_, m := getJSON(t, &detailAPI{detail: map[string]any{"id": "w1", "app_name": "web", "status": "running"}})
	hasFields(t, m, map[string]any{"serving": nil, "deployment_id": "w1", "live_revision_id": nil})
}

func TestGetJSON_ReadinessThatCannotBeReadIsNullWithTheReason(t *testing.T) {
	t.Run("the health flag only", func(t *testing.T) {
		srv := getAPI{byID: 0, legacy: map[string]any{"nomad_status": "running", "healthy": true}}.server(t)
		r := runUnder(t, context.Background(), deploymentsCmd(newTestDeps(srv)), "", "deployments", "get", "web", "--project", "app", "--json")
		if r.err != nil {
			t.Fatal(r.err)
		}
		m := jsonObject(t, r.stdout)
		hasKeys(t, m, getKeys...)
		hasFields(t, m, map[string]any{"vm": nil, "readiness": nil, "ready": nil, "terminal": nil, "reason": nil, "check": nil, "failure": nil, "healthy": true})
		if e, _ := m["readiness_error"].(string); e == "" {
			t.Error("readiness_error should say why")
		}
		mustNotContain(t, "stdout", r.stdout, "unknown", "not ready")
	})
	t.Run("nothing at all", func(t *testing.T) {
		srv := getAPI{byID: 0}.server(t)
		r := runUnder(t, context.Background(), deploymentsCmd(newTestDeps(srv)), "", "deployments", "get", "web", "--project", "app", "--json")
		if r.err != nil {
			t.Fatal(r.err)
		}
		m := jsonObject(t, r.stdout)
		hasFields(t, m, map[string]any{"readiness": nil, "healthy": nil})
		if e, _ := m["readiness_error"].(string); e == "" {
			t.Error("readiness_error should say why")
		}
		mustNotContain(t, "stdout", r.stdout, `"unknown"`)
	})
}

func TestGetJSON_ANotFoundAppHasNoResult(t *testing.T) {
	srv := getAPI{byID: 200}.server(t)
	r := runUnder(t, context.Background(), deploymentsCmd(newTestDeps(srv)), "", "deployments", "get", "ghost", "--project", "app", "--json")
	if r.err == nil || r.stdout != "" {
		t.Fatalf("err = %v, stdout = %q", r.err, r.stdout)
	}
}

// ── deployments revisions ────────────────────────────────────────────────────

var revisionsKeys = []string{"app_name", "project", "total", "live_revision_id", "live_revision_reason", "previous_live_revision_id",
	"previous_live_revision_reason", "serving_deployment_id", "revisions"}

func revisionsRun(t *testing.T, srv *httptest.Server, args ...string) cmdRun {
	t.Helper()
	return runUnder(t, context.Background(), deploymentsCmd(newTestDeps(srv)), "", append([]string{"deployments", "revisions", "web", "--project", "app"}, args...)...)
}

func TestRevisionsJSON_AnObjectWithTheListUnderRevisions(t *testing.T) {
	port, path, kind := int32(80), "/index.html", "http"
	rs := revs()
	rs[2].RuntimeCaptured, rs[2].Port, rs[2].HealthPath, rs[2].HealthCheckType = true, &port, &path, &kind
	rs[2].CreatedBy, rs[2].CreatedByEmail, rs[2].CreatedAt = "sascha", "sascha@example.com", "2026-12-01T10:00:00Z"
	dep := "dep-1"
	rs[0].DeploymentID = &dep
	s := &revisionServer{revs: rs, extra: liveInfo(rbTarget, "")}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	r := revisionsRun(t, srv, "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, revisionsKeys...)
	hasFields(t, m, map[string]any{"app_name": "web", "project": "app", "total": float64(3), "live_revision_id": rbLive, "live_revision_reason": nil,
		"previous_live_revision_id": rbTarget, "previous_live_revision_reason": nil, "serving_deployment_id": "dep-1"})
	list := m["revisions"].([]any)
	if len(list) != 3 {
		t.Fatalf("revisions = %d", len(list))
	}
	first, last := list[0].(map[string]any), list[2].(map[string]any)
	revKeys := []string{"revision_id", "deployment_id", "image", "cpu", "memory_mb", "replicas", "live", "created_by", "created_by_email", "created_at",
		"runtime_captured", "port", "health_path", "health_check_type", "health_check_port"}
	hasKeys(t, first, revKeys...)
	hasKeys(t, last, revKeys...)
	hasFields(t, first, map[string]any{"revision_id": rbLive, "deployment_id": "dep-1", "image": "api.example/org/proj:3", "cpu": float64(1), "memory_mb": float64(256),
		"replicas": float64(1), "live": true, "created_by": nil, "created_by_email": nil, "created_at": nil, "runtime_captured": false, "port": nil, "health_path": nil,
		"health_check_type": nil, "health_check_port": nil})
	hasFields(t, last, map[string]any{"revision_id": rbTarget, "deployment_id": nil, "live": false, "created_by": "sascha", "created_by_email": "sascha@example.com", "created_at": "2026-12-01T10:00:00Z",
		"runtime_captured": true, "port": float64(80), "health_path": "/index.html", "health_check_type": "http", "health_check_port": nil})
	if r.stderr != "" {
		t.Errorf("stderr = %q", r.stderr)
	}
}

func TestRevisionsJSONEdgeCases(t *testing.T) {
	t.Run("none yet", func(t *testing.T) {
		s := &revisionServer{revs: nil}
		s.revs = revs()[:0]
		srv := newRevisionServer(t, s)
		defer srv.Close()
		r := revisionsRun(t, srv, "--json")
		if r.err != nil {
			t.Fatal(r.err)
		}
		m := jsonObject(t, r.stdout)
		hasKeys(t, m, revisionsKeys...)
		hasFields(t, m, map[string]any{"total": float64(0), "revisions": []any{}})
		mustNotContain(t, "output", r.stdout+r.stderr, "no revisions yet")
	})
	t.Run("an older API does not say what is live", func(t *testing.T) {
		srv := newRevisionServer(t, &revisionServer{})
		defer srv.Close()
		r := revisionsRun(t, srv, "--json")
		if r.err != nil {
			t.Fatal(r.err)
		}
		hasFields(t, jsonObject(t, r.stdout), map[string]any{"live_revision_id": nil, "live_revision_reason": nil, "previous_live_revision_id": nil,
			"previous_live_revision_reason": nil, "serving_deployment_id": nil})
	})
	t.Run("the reasons are passed on", func(t *testing.T) {
		s := &revisionServer{extra: map[string]any{"live_revision_id": nil, "live_revision_reason": "no revision was recorded", "previous_live_revision_id": nil,
			"previous_live_revision_reason": "none served before"}}
		srv := newRevisionServer(t, s)
		defer srv.Close()
		r := revisionsRun(t, srv, "--json")
		if r.err != nil {
			t.Fatal(r.err)
		}
		hasFields(t, jsonObject(t, r.stdout), map[string]any{"live_revision_id": nil, "live_revision_reason": "no revision was recorded",
			"previous_live_revision_id": nil, "previous_live_revision_reason": "none served before"})
	})
	t.Run("an unknown app has no result", func(t *testing.T) {
		srv := newRevisionServer(t, &revisionServer{})
		defer srv.Close()
		r := runUnder(t, context.Background(), deploymentsCmd(newTestDeps(srv)), "", "deployments", "revisions", "ghost", "--project", "app", "--json")
		if r.err == nil || r.stdout != "" {
			t.Fatalf("err = %v, stdout = %q", r.err, r.stdout)
		}
	})
}

func TestRevisionsTextOutputStaysOnStdout(t *testing.T) {
	s := &revisionServer{extra: liveInfo(rbTarget, "")}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	r := revisionsRun(t, srv)
	if r.err != nil {
		t.Fatal(r.err)
	}
	mustContain(t, "stdout", r.stdout, "REVISION", "a1b2", "Live revision: "+rbLive, "Rollback without a revision goes to: 0000e5d4")
	if r.stderr != "" {
		t.Errorf("stderr = %q", r.stderr)
	}
	empty := &revisionServer{}
	empty.revs = revs()[:0]
	srv2 := newRevisionServer(t, empty)
	defer srv2.Close()
	if r := revisionsRun(t, srv2); r.stdout != "web has no revisions yet.\n" {
		t.Errorf("stdout = %q", r.stdout)
	}
}

func TestGetTextOutputStaysOnStdout(t *testing.T) {
	srv := getAPI{byID: 200, body: map[string]any{"readiness": "ready", "ready": true, "terminal": true, "vm": "running", "check": "GET /healthz"}}.server(t)
	r := runUnder(t, context.Background(), deploymentsCmd(newTestDeps(srv)), "", "deployments", "get", "web", "--project", "app")
	if r.err != nil {
		t.Fatal(r.err)
	}
	mustContain(t, "stdout", r.stdout, "App:       web", "ID:        dep-1", "Readiness: ready", "Hostname:  web.example")
	if r.stderr != "" || strings.HasPrefix(strings.TrimSpace(r.stdout), "{") {
		t.Errorf("stdout:\n%s\nstderr: %q", r.stdout, r.stderr)
	}
}
