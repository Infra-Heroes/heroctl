package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func TestEnvSet_MergesIntoTheWholeEnvironment(t *testing.T) {
	s := &opsServer{env: map[string]string{"KEEP": "1", "DB": "secret:DB_PASSWORD", "LOG": "info"}}
	srv := newOpsServer(t, s)
	if err := execCmd(t, deploymentsEnvCmd(newTestDeps(srv)), "set", "web", "LOG=debug", "NEW=x", "--project", "app"); err != nil {
		t.Fatal(err)
	}
	env, _ := s.bodies["POST /api/v1/projects/proj-1/deployments/web/env"]["env"].(map[string]any)
	want := map[string]string{"KEEP": "1", "DB": "secret:DB_PASSWORD", "LOG": "debug", "NEW": "x"}
	if len(env) != len(want) {
		t.Fatalf("sent %v, want all of %v: the API replaces the environment", env, want)
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("%s = %v, want %s (secret references must survive untouched)", k, env[k], v)
		}
	}
}

func TestEnvUnset(t *testing.T) {
	s := &opsServer{env: map[string]string{"A": "1", "B": "2"}}
	srv := newOpsServer(t, s)
	if err := execCmd(t, deploymentsEnvCmd(newTestDeps(srv)), "unset", "web", "A", "--project", "app"); err != nil {
		t.Fatal(err)
	}
	env, _ := s.bodies["POST /api/v1/projects/proj-1/deployments/web/env"]["env"].(map[string]any)
	if len(env) != 1 || env["B"] != "2" {
		t.Fatalf("sent %v, want only B", env)
	}
}

func TestEnvUnset_UnknownKeySendsNothing(t *testing.T) {
	s := &opsServer{env: map[string]string{"A": "1"}}
	srv := newOpsServer(t, s)
	if err := execCmd(t, deploymentsEnvCmd(newTestDeps(srv)), "unset", "web", "NOPE", "--project", "app"); err == nil {
		t.Fatal("expected an error for a variable that is not set")
	}
	if called(s.calls, "POST /api/v1/projects/proj-1/deployments/web/env") {
		t.Error("nothing may be sent when the change fails")
	}
}

func TestEnvSet_RefusesToWriteBackMaskedValues(t *testing.T) {
	s := &opsServer{env: map[string]string{"OLD": "***"}}
	srv := newOpsServer(t, s)
	err := execCmd(t, deploymentsEnvCmd(newTestDeps(srv)), "set", "web", "NEW=1", "--project", "app")
	if err == nil || !strings.Contains(err.Error(), "cannot be read back") {
		t.Fatalf("err = %v, want the masked-values refusal", err)
	}
	if called(s.calls, "POST /api/v1/projects/proj-1/deployments/web/env") {
		t.Error("writing back *** would turn every value into the literal text")
	}
}

func TestEnvSet_RefusesInvalidKeys(t *testing.T) {
	s := &opsServer{env: map[string]string{}}
	srv := newOpsServer(t, s)
	if err := execCmd(t, deploymentsEnvCmd(newTestDeps(srv)), "set", "web", "1BAD=x", "--project", "app"); err == nil {
		t.Fatal("an invalid key must be refused")
	}
	if called(s.calls, "POST /api/v1/projects/proj-1/deployments/web/env") {
		t.Error("nothing may be sent for an invalid key")
	}
}

func TestAlertsSet_SendsMemoryInBytes(t *testing.T) {
	s := &opsServer{}
	srv := newOpsServer(t, s)
	if err := execCmd(t, deploymentsAlertsCmd(newTestDeps(srv)), "set", "web", "--project", "app", "--metric", "memory_bytes", "--threshold", "400", "--for", "120"); err != nil {
		t.Fatal(err)
	}
	b := s.bodies["PUT /api/v1/projects/proj-1/deployments/web/alerts"]
	if b["metric"] != "memory_bytes" || b["threshold"] != float64(400*1024*1024) || b["for_seconds"] != float64(120) {
		t.Errorf("body = %v", b)
	}
}

func TestAlertsDelete_ByEndOfID(t *testing.T) {
	s := &opsServer{alerts: []client.DeploymentAlert{
		{ID: "01a1d9e6-aaaa-7000-8000-00000000a1b2", Metric: "cpu_percent"},
		{ID: "01a1d9e6-bbbb-7000-8000-00000000c3d4", Metric: "memory_bytes"},
	}}
	srv := newOpsServer(t, s)
	if err := execCmd(t, deploymentsAlertsCmd(newTestDeps(srv)), "delete", "web", "c3d4", "--project", "app"); err != nil {
		t.Fatal(err)
	}
	if !called(s.calls, "DELETE /api/v1/projects/proj-1/deployments/web/alerts/01a1d9e6-bbbb-7000-8000-00000000c3d4") {
		t.Errorf("calls = %v", s.calls)
	}
}

func TestVolumesResize(t *testing.T) {
	t.Run("grows", func(t *testing.T) {
		s := &opsServer{volSize: 10}
		srv := newOpsServer(t, s)
		if err := execCmd(t, volumesResizeCmd(newTestDeps(srv)), "data", "--project", "app", "--size", "20"); err != nil {
			t.Fatal(err)
		}
		if got := s.bodies["POST /api/v1/projects/proj-1/volumes/vol-1/resize"]["size_gb"]; got != float64(20) {
			t.Errorf("size_gb = %v", got)
		}
	})
	t.Run("never shrinks", func(t *testing.T) {
		s := &opsServer{volSize: 10}
		srv := newOpsServer(t, s)
		err := execCmd(t, volumesResizeCmd(newTestDeps(srv)), "data", "--project", "app", "--size", "5")
		if err == nil || !strings.Contains(err.Error(), "cannot be made smaller") {
			t.Fatalf("err = %v", err)
		}
		if called(s.calls, "POST /api/v1/projects/proj-1/volumes/vol-1/resize") {
			t.Error("a shrink must not be sent")
		}
	})
	t.Run("same size is a no-op", func(t *testing.T) {
		s := &opsServer{volSize: 10}
		srv := newOpsServer(t, s)
		if err := execCmd(t, volumesResizeCmd(newTestDeps(srv)), "data", "--project", "app", "--size", "10"); err != nil {
			t.Fatal(err)
		}
		if called(s.calls, "POST /api/v1/projects/proj-1/volumes/vol-1/resize") {
			t.Error("nothing to send for the same size")
		}
	})
}

func TestMetricsEventsAuditRead(t *testing.T) {
	s := &opsServer{}
	srv := newOpsServer(t, s)
	deps := newTestDeps(srv)
	if err := execCmd(t, deploymentsMetricsCmd(deps), "web", "--project", "app", "--range", "24h"); err != nil {
		t.Fatalf("metrics: %v", err)
	}
	if err := execCmd(t, deploymentsEventsCmd(deps), "web", "--project", "app"); err != nil {
		t.Fatalf("events: %v", err)
	}
	if err := execCmd(t, auditCmd(deps)); err != nil {
		t.Fatalf("audit: %v", err)
	}
	if !called(s.calls, "GET /api/v1/projects/proj-1/deployments/web/metrics") || !called(s.calls, "GET /api/v1/audit") {
		t.Errorf("calls = %v", s.calls)
	}
}

// ── deploy --image ───────────────────────────────────────────────────────────

func TestDeployWithImageBuildsNothing(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hero.toml"), []byte("[app]\nname = \"web\"\n\n[deploy]\ncpu = 1\nmemory_mb = 256\nport = 80\nhealth_path = \"/\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	// With no container engine on the PATH a build would fail; --image must not need one.
	t.Setenv("PATH", t.TempDir())

	var gotImage string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		switch key {
		case "GET /api/v1/orgs/me":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "org"})
		case "GET /api/v1/projects":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "proj-1", "name": "app"}})
		case "POST /api/v1/projects/proj-1/deployments":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			gotImage, _ = b["image"].(string)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "dep-1", "app_name": "web", "image": gotImage, "hostname": "web.example"})
		case "GET /api/v1/projects/proj-1/deployment-status/dep-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"deployment_id": "dep-1", "app_name": "web", "readiness": "ready", "ready": true, "terminal": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	err := execCmd(t, deployCmd(newTestDeps(srv)), "--project", "app", "--image", "docker.io/library/nginx:1.31", "--yes")
	if err != nil {
		t.Fatalf("deploy --image: %v", err)
	}
	if gotImage != "docker.io/library/nginx:1.31" {
		t.Errorf("deployed image = %q, want the one given", gotImage)
	}
}

func TestDeployImageWithWhitespaceIsRefused(t *testing.T) {
	err := execCmd(t, deployCmd(&Deps{}), "--project", "app", "--image", "nginx 1.31")
	if err == nil || !strings.Contains(err.Error(), "whitespace") {
		t.Fatalf("err = %v", err)
	}
}

func TestAudit_LeavesOutPerRequestNoiseUnlessAsked(t *testing.T) {
	s := &opsServer{}
	srv := newOpsServer(t, s)
	deps := newTestDeps(srv)

	got, err := collectAudit(context.Background(), deps, 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Action != "deployment.created" || got[1].Action != "api.denied" {
		t.Errorf("entries = %+v, want the deploy and the denial, without api.request", got)
	}

	all, err := collectAudit(context.Background(), deps, 10, true)
	if err != nil || len(all) != 4 {
		t.Errorf("--all must keep every entry, got %d (%v)", len(all), err)
	}

	one, err := collectAudit(context.Background(), deps, 1, false)
	if err != nil || len(one) != 1 || one[0].Action != "deployment.created" {
		t.Errorf("limit 1 = %+v (%v)", one, err)
	}
}
