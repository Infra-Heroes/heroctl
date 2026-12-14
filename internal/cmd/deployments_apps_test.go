package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// drow is a deployment row as the API lists it.
func drow(id, app, status string) map[string]any {
	return map[string]any{
		"id": id, "app_name": app, "status": status, "image": "img/" + app + ":" + id, "hostname": app + ".example",
		"replicas": 1, "min_replicas": 1, "max_replicas": 1, "port": 80, "cpu": 1, "memory_mb": 256,
		"service_scope": "public", "created_at": "2026-12-01T10:00:00Z",
	}
}

// listAPI serves the project list. history is every attempt, oldest first;
// perApp is what an API with the per-app view answers (nil: an older API that
// ignores the parameter and always sends history).
type listAPI struct {
	history []map[string]any
	perApp  []map[string]any
	queries []string
}

func (l *listAPI) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/projects":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "proj-1", "name": "app"}})
		case "/api/v1/projects/proj-1/deployments":
			l.queries = append(l.queries, r.URL.RawQuery)
			if r.URL.Query().Get("per_app") == "true" && l.perApp != nil {
				_ = json.NewEncoder(w).Encode(l.perApp)
				return
			}
			_ = json.NewEncoder(w).Encode(l.history)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (l *listAPI) run(t *testing.T, args ...string) string {
	t.Helper()
	srv := l.server(t)
	out, err := captureStdout(t, func() error {
		return execCmd(t, deploymentsCmd(newTestDeps(srv)), append([]string{"list", "--project", "app"}, args...)...)
	})
	if err != nil {
		t.Fatalf("list: %v\n%s", err, out)
	}
	return out
}

// attempts: web was served by w2, a newer deploy w3 failed and a staged version w4
// waits; jobs has nothing serving.
func attempts() []map[string]any {
	return []map[string]any{
		drow("w1", "web", "stopped"), drow("w2", "web", "running"), drow("w3", "web", "failed"), drow("w4", "web", "staged"),
		drow("j1", "jobs", "stopped"), drow("j2", "jobs", "failed"),
	}
}

func perAppView() []map[string]any {
	jobs := drow("j2", "jobs", "failed")
	jobs["is_serving"], jobs["attempt_count"] = false, 2
	web := drow("w2", "web", "running")
	web["is_serving"], web["attempt_count"] = true, 4
	web["latest_attempt"] = map[string]any{"id": "w3", "status": "failed", "image": "img/web:w3"}
	web["staged"] = map[string]any{"id": "w4", "status": "staged", "image": "img/web:w4"}
	return []map[string]any{jobs, web}
}

func rowsOf(out, app string) []string {
	var rows []string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, app+" ") {
			rows = append(rows, l)
		}
	}
	return rows
}

func TestListShowsOneRowPerAppWithTheServingDeploymentAndWhatCameAfter(t *testing.T) {
	l := &listAPI{history: attempts(), perApp: perAppView()}
	out := l.run(t)

	if len(l.queries) != 1 || l.queries[0] != "per_app=true" {
		t.Errorf("queries = %v, want the per-app view", l.queries)
	}
	web := rowsOf(out, "web")
	if len(web) != 1 || !strings.Contains(web[0], "running") || !strings.Contains(web[0], "img/web:w2") {
		t.Fatalf("web rows = %q, want exactly the serving w2", web)
	}
	// The failed attempt and the staged version are flagged on the row, briefly.
	for _, want := range []string{"yes", "newer attempt w3 failed, this one still serves", "staged w4 waits"} {
		if !strings.Contains(web[0], want) {
			t.Errorf("web row lacks %q: %s", want, web[0])
		}
	}
	jobs := rowsOf(out, "jobs")
	if len(jobs) != 1 || !strings.Contains(jobs[0], "failed") || !strings.Contains(jobs[0], "nothing serves; latest attempt shown") {
		t.Errorf("jobs rows = %q, want the latest attempt with its status and a note that nothing serves", jobs)
	}
	if !strings.Contains(out, "--history") {
		t.Errorf("the hidden attempts are not pointed to:\n%s", out)
	}
}

func TestListHistoryKeepsEveryAttempt(t *testing.T) {
	l := &listAPI{history: attempts(), perApp: perAppView()}
	out := l.run(t, "--history")
	if len(l.queries) != 1 || l.queries[0] != "" {
		t.Errorf("queries = %v, want the plain list", l.queries)
	}
	if n := len(rowsOf(out, "web")); n != 4 {
		t.Errorf("web has %d rows, want all 4 attempts:\n%s", n, out)
	}
	if n := len(rowsOf(out, "jobs")); n != 2 {
		t.Errorf("jobs has %d rows, want 2", n)
	}
	if header := strings.Fields(strings.SplitN(out, "\n", 2)[0]); strings.Join(header, " ") != "APP STATUS REPLICAS SCOPE HOSTNAME IMAGE CPU MEM(MB) PORT CREATED" {
		t.Errorf("the history keeps its original columns:\n%s", out)
	}
}

func TestListAgainstAnAPIWithoutThePerAppViewReducesItItself(t *testing.T) {
	l := &listAPI{history: attempts()} // ignores ?per_app=true
	out := l.run(t)
	web := rowsOf(out, "web")
	if len(web) != 1 || !strings.Contains(web[0], "img/web:w2") || !strings.Contains(web[0], "newer attempt w3 failed") || !strings.Contains(web[0], "staged w4 waits") {
		t.Errorf("web rows = %q, want the serving w2 with the failed and staged notes", web)
	}
	jobs := rowsOf(out, "jobs")
	if len(jobs) != 1 || !strings.Contains(jobs[0], "img/jobs:j2") || !strings.Contains(jobs[0], "nothing serves") {
		t.Errorf("jobs rows = %q, want the latest attempt j2", jobs)
	}
}

func TestListOfAnEmptyProject(t *testing.T) {
	out := (&listAPI{history: []map[string]any{}, perApp: []map[string]any{}}).run(t)
	if !strings.Contains(out, "No deployments for this project.") {
		t.Errorf("out = %q", out)
	}
}

// ── get ──────────────────────────────────────────────────────────────────────

type detailAPI struct {
	detail    map[string]any
	readiness map[string]map[string]any // by deployment id
	asked     []string
}

func (d *detailAPI) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/projects":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "proj-1", "name": "app"}})
		case r.URL.Path == "/api/v1/projects/proj-1/deployments/web":
			_ = json.NewEncoder(w).Encode(d.detail)
		case strings.HasPrefix(r.URL.Path, "/api/v1/projects/proj-1/deployment-status/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/projects/proj-1/deployment-status/")
			d.asked = append(d.asked, id)
			if body, ok := d.readiness[id]; ok {
				_ = json.NewEncoder(w).Encode(body)
				return
			}
			http.Error(w, "404 page not found", http.StatusNotFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (d *detailAPI) run(t *testing.T) string {
	t.Helper()
	srv := d.server(t)
	out, err := captureStdout(t, func() error {
		return execCmd(t, deploymentsCmd(newTestDeps(srv)), "get", "web", "--project", "app")
	})
	if err != nil {
		t.Fatalf("get: %v\n%s", err, out)
	}
	return out
}

func withKeys(m map[string]any, kv ...any) map[string]any {
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

func TestGetSaysWhatServesAndLabelsTheFailedAttemptAndTheStagedVersion(t *testing.T) {
	live := "01a1d9e6-aaaa-7000-8000-00000000a1b2"
	// The newest row is the staged version; production is w2.
	d := &detailAPI{
		detail: withKeys(drow("w4", "web", "staged"),
			"serving", map[string]any{"id": "w2", "status": "running", "image": "img/web:w2", "cpu": 1, "memory_mb": 448,
				"replicas": 1, "port": 8080, "health_path": "/up", "health_check_type": "http", "created_at": "2026-12-01T09:00:00Z",
				"live_revision_id": live},
			"latest_attempt", map[string]any{"id": "w3", "status": "failed", "image": "img/web:w3", "created_at": "2026-12-01T11:00:00Z"},
			"staged", map[string]any{"id": "w4", "status": "staged", "image": "img/web:w4", "next_url": "https://web--next.example"}),
		readiness: map[string]map[string]any{
			"w2": {"readiness": "ready", "vm": "running", "ready": true, "check": "GET /up"},
			"w3": {"readiness": "failed", "vm": "none", "terminal": true, "reason": "Failed due to progress deadline; deployment w2 is running again"},
		},
	}
	out := d.run(t)
	l := lines(out)

	if l["Serving"] != "yes, deployment w2" || l["ID"] != "w2" || l["Status"] != "running" {
		t.Errorf("serving lines = %q %q %q:\n%s", l["Serving"], l["ID"], l["Status"], out)
	}
	if l["Revision"] != live+" (live)" {
		t.Errorf("Revision = %q, want the live revision ID", l["Revision"])
	}
	// The serving deployment's readiness and settings - not the staged row's.
	if l["Readiness"] != "ready" || l["Image"] != "img/web:w2" || l["Port"] != "8080" || l["Memory MB"] != "448" {
		t.Errorf("detail of the serving deployment wrong:\n%s", out)
	}
	for _, want := range []string{
		"Newer attempt (not serving): deployment w3, status failed",
		"Readiness: failed (Failed due to progress deadline; deployment w2 is running again)",
		"The serving deployment above keeps answering requests",
		"Staged version (waiting beside production, not serving): deployment w4",
		"Preview:   https://web--next.example",
		"heroctl deployments promote web --project app",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if len(d.asked) < 1 || d.asked[0] != "w2" {
		t.Errorf("readiness asked for %v, want the serving deployment first", d.asked)
	}
}

func TestGetSaysWhenTheLiveRevisionIsUnknown(t *testing.T) {
	d := &detailAPI{
		detail: withKeys(drow("w2", "web", "running"), "serving", map[string]any{
			"id": "w2", "status": "running", "image": "img/web:w2", "live_revision_id": nil,
			"live_revision_reason": "no revision was recorded for the serving deployment"}),
		readiness: map[string]map[string]any{"w2": {"readiness": "ready", "vm": "running", "ready": true}},
	}
	out := d.run(t)
	if l := lines(out); l["Revision"] != "unknown (no revision was recorded for the serving deployment)" {
		t.Errorf("Revision = %q:\n%s", l["Revision"], out)
	}
	if strings.Contains(out, "Newer attempt") || strings.Contains(out, "Staged version") {
		t.Errorf("nothing came after it, but the output says so:\n%s", out)
	}
}

func TestGetOfAnAppThatServesNothingShowsTheLatestAttemptAsSuch(t *testing.T) {
	d := &detailAPI{
		detail: withKeys(drow("j2", "web", "failed"), "serving", nil,
			"latest_attempt", map[string]any{"id": "j2", "status": "failed", "image": "img/web:j2"}),
		readiness: map[string]map[string]any{"j2": {"readiness": "failed", "vm": "none", "terminal": true, "reason": "the platform refused it"}},
	}
	out := d.run(t)
	if l := lines(out); !strings.HasPrefix(l["Serving"], "no, nothing serves this app. Showing its latest attempt, deployment j2") || l["Status"] != "failed" {
		t.Errorf("output:\n%s", out)
	}
	if strings.Contains(out, "Revision:") || strings.Contains(out, "Newer attempt") {
		t.Errorf("no serving deployment, so no live revision and no newer attempt:\n%s", out)
	}
}

// ── revisions ────────────────────────────────────────────────────────────────

func TestRevisionsMarksTheLiveOneByIdentityAndSaysWhenItIsUnknown(t *testing.T) {
	port, path, kind := int32(8080), "/up", "http"
	rs := revs()
	rs[0].Current = false
	rs[1].Current = true // the same image as others; only this one is live
	rs[1].RuntimeCaptured, rs[1].Port, rs[1].HealthPath, rs[1].HealthCheckType = true, &port, &path, &kind
	s := &revisionServer{revs: rs, extra: liveInfo("01a1d9e6-cccc-7000-8000-00000000e5d4", "")}
	s.extra["live_revision_id"] = "01a1d9e6-bbbb-7000-8000-00000000c3d4"
	srv := newRevisionServer(t, s)
	defer srv.Close()
	out, err := captureStdout(t, func() error { return runRevisions(t, srv, "", "revisions", "web", "--project", "app") })
	if err != nil {
		t.Fatal(err)
	}
	var marked []string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "*") {
			marked = append(marked, l)
		}
	}
	if len(marked) != 1 || !strings.Contains(marked[0], "0000c3d4") || !strings.Contains(marked[0], "8080, http /up") {
		t.Errorf("marked = %q, want only c3d4, with its port and check", marked)
	}
	if !strings.Contains(out, "not captured") {
		t.Errorf("revisions without the port and check must say so:\n%s", out)
	}
	if !strings.Contains(out, "Rollback without a revision goes to: 0000e5d4") {
		t.Errorf("the default target is not named:\n%s", out)
	}

	// Nothing live: nothing marked, and the output says why.
	rs2 := revs()
	for i := range rs2 {
		rs2[i].Current = false
	}
	s2 := &revisionServer{revs: rs2, extra: map[string]any{
		"live_revision_id": nil, "live_revision_reason": "no deployment of this app is serving, so no revision is live",
		"previous_live_revision_id": nil, "previous_live_revision_reason": "the live revision is unknown, so there is no earlier one to go back to",
	}}
	srv2 := newRevisionServer(t, s2)
	defer srv2.Close()
	out, err = captureStdout(t, func() error { return runRevisions(t, srv2, "", "revisions", "web", "--project", "app") })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "\n*") || !strings.Contains(out, "Live revision: unavailable (no deployment of this app is serving, so no revision is live). None is marked.") {
		t.Errorf("unknown live revision not stated:\n%s", out)
	}
	if !strings.Contains(out, "Rollback without a revision: not possible") {
		t.Errorf("no default, but not said:\n%s", out)
	}
}
