package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// getAPI serves `deployments get`: the deployment record, and either the by-ID
// readiness (status/body), or - for an API without it - only the app-name health flag.
type getAPI struct {
	byID        int // HTTP status of the by-ID route; 0 = 404 without hero-api's JSON
	body        map[string]any
	legacy      map[string]any // nil: the app-name status fails too
	healthPath  string
	healthCheck string
}

func (g getAPI) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/projects":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "proj-1", "name": "app"}})
		case "/api/v1/projects/proj-1/deployments/web":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "dep-1", "app_name": "web", "status": "running", "port": 8080, "service_scope": "public",
				"health_path": g.healthPath, "health_check_type": g.healthCheck, "hostname": "web.example",
			})
		case "/api/v1/projects/proj-1/deployment-status/dep-1":
			if g.byID == 0 {
				http.Error(w, "404 page not found", http.StatusNotFound)
				return
			}
			w.WriteHeader(g.byID)
			_ = json.NewEncoder(w).Encode(g.body)
		case "/api/v1/projects/proj-1/deployments/web/status":
			if g.legacy == nil {
				http.Error(w, "down", http.StatusBadGateway)
				return
			}
			_ = json.NewEncoder(w).Encode(g.legacy)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runGet(t *testing.T, g getAPI) string {
	t.Helper()
	srv := g.server(t)
	out, err := captureStdout(t, func() error {
		return execCmd(t, deploymentsCmd(newTestDeps(srv)), "get", "web", "--project", "app")
	})
	if err != nil {
		t.Fatalf("get: %v\n%s", err, out)
	}
	return out
}

func lines(out string) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok {
			m[k] = strings.TrimSpace(v)
		}
	}
	return m
}

func TestGetShowsAVMThatRunsAndAnAppThatIsUnhealthy(t *testing.T) {
	out := runGet(t, getAPI{byID: 200, body: map[string]any{
		"readiness": "unhealthy", "vm": "running", "check": "GET /healthz", "failure": "GET /healthz returned 404",
		"reason": "the app runs but its health check does not pass",
	}})
	l := lines(out)
	if l["VM"] != "running" || l["Readiness"] != "unhealthy (GET /healthz returned 404)" ||
		l["Check"] != "GET /healthz" || l["ID"] != "dep-1" || l["Status"] != "running" {
		t.Errorf("output:\n%s", out)
	}
	// The failure is known, so it is not reported as unknown.
	if strings.Contains(out, "Failure:") {
		t.Errorf("output:\n%s", out)
	}
	if l["Logs"] != "heroctl logs web --project app" {
		t.Errorf("an app that is not ready names the command for its output:\n%s", out)
	}
}

func TestGetSaysWhenTheFailureOfTheCheckIsNotKnown(t *testing.T) {
	out := runGet(t, getAPI{byID: 200, body: map[string]any{
		"readiness": "starting", "vm": "running", "check": "GET /healthz",
		"reason": "the VM runs; waiting for the health check (GET /healthz) to pass",
	}})
	l := lines(out)
	if l["VM"] != "running" || !strings.HasPrefix(l["Readiness"], "starting (the VM runs; waiting") {
		t.Errorf("output:\n%s", out)
	}
	if !strings.Contains(out, "Failure:   not known") || l["Check"] != "GET /healthz" || l["Logs"] != "heroctl logs web --project app" {
		t.Errorf("unknown detail must be said, with the check and the logs command:\n%s", out)
	}
}

// While the VM is still being placed there is no check that could have failed, so
// nothing is said about an unknown failure; the logs command is still given.
func TestGetDoesNotReportAnUnknownFailureBeforeTheVMRuns(t *testing.T) {
	out := runGet(t, getAPI{byID: 200, body: map[string]any{
		"readiness": "starting", "vm": "starting", "check": "GET /healthz",
		"reason": "waiting for the VM to be placed and started",
	}})
	l := lines(out)
	if l["VM"] != "starting" || strings.Contains(out, "Failure:") {
		t.Errorf("output:\n%s", out)
	}
	if l["Check"] != "GET /healthz" || l["Logs"] != "heroctl logs web --project app" {
		t.Errorf("output:\n%s", out)
	}
}

func TestGetSaysTheFailureIsUnknownForAnUnhealthyAppWithoutAProbeResult(t *testing.T) {
	out := runGet(t, getAPI{byID: 200, body: map[string]any{
		"readiness": "unhealthy", "vm": "running", "check": "GET /healthz",
		"reason": "the scheduler judged the instance unhealthy",
	}})
	if !strings.Contains(out, "Failure:   not known") {
		t.Errorf("output:\n%s", out)
	}
}

func TestGetShowsAReadyApp(t *testing.T) {
	out := runGet(t, getAPI{byID: 200, body: map[string]any{
		"readiness": "ready", "ready": true, "terminal": true, "vm": "running", "check": "GET /healthz",
		"reason": "the health check passes and it receives traffic",
	}})
	l := lines(out)
	if l["VM"] != "running" || !strings.HasPrefix(l["Readiness"], "ready (") {
		t.Errorf("output:\n%s", out)
	}
	if strings.Contains(out, "Logs:") || strings.Contains(out, "Failure:") {
		t.Errorf("nothing to investigate in a ready app:\n%s", out)
	}
}

func TestGetShowsAFailedDeploymentWithoutCallingItUnknown(t *testing.T) {
	out := runGet(t, getAPI{byID: 200, body: map[string]any{
		"readiness": "failed", "terminal": true, "vm": "none", "check": "GET /healthz",
		"reason": "the rollout failed: Failed due to progress deadline",
	}})
	if strings.Contains(out, "Failure:") || !strings.Contains(out, "Readiness: failed (the rollout failed") || !strings.Contains(out, "Logs:") {
		t.Errorf("output:\n%s", out)
	}
}

// An API that predates the by-ID status gives the health flag and nothing else:
// the output says so, names the configured check and how to look at the logs.
func TestGetWithOnlyTheHealthFlag(t *testing.T) {
	out := runGet(t, getAPI{
		legacy: map[string]any{"nomad_status": "running", "healthy": false}, healthPath: "/healthz", healthCheck: "http",
	})
	l := lines(out)
	if l["VM"] != "running" || !strings.HasPrefix(l["Readiness"], "not ready (only the platform's health flag") {
		t.Errorf("output:\n%s", out)
	}
	if l["Check"] != "GET /healthz" || l["Logs"] != "heroctl logs web --project app" || !strings.Contains(out, "Failure:   not known") {
		t.Errorf("output:\n%s", out)
	}

	out = runGet(t, getAPI{legacy: map[string]any{"nomad_status": "running", "healthy": true}, healthPath: "/healthz"})
	if l := lines(out); !strings.HasPrefix(l["Readiness"], "ready (only the platform's health flag") {
		t.Errorf("output:\n%s", out)
	}
}

func TestGetWhenNoHealthInformationIsAvailable(t *testing.T) {
	out := runGet(t, getAPI{healthPath: "/up", healthCheck: "http"})
	l := lines(out)
	if l["VM"] != "unknown" || !strings.HasPrefix(l["Readiness"], "unknown (health information unavailable") {
		t.Errorf("output:\n%s", out)
	}
	if l["Check"] != "GET /up" || l["Logs"] != "heroctl logs web --project app" {
		t.Errorf("output:\n%s", out)
	}
	// What get always showed is still there.
	if l["App"] != "web" || l["Port"] != "8080" {
		t.Errorf("output:\n%s", out)
	}
}

// A newer attempt is not always a failed one: it can still be rolling out.
func TestDeploymentsGetHelpKnowsAnAttemptThatIsStillRollingOut(t *testing.T) {
	help := findCmd(t, newRootCmd(), "deployments", "get").Long
	mustContain(t, "help", help, "still rolling out, or it failed")
}
