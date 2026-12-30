package cmd

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// mcpWeb is what a tool says about "web" in the project "app".
func mcpWeb(t *testing.T, api *appAPI, tool string) map[string]any {
	t.Helper()
	text, isErr := mcpCall(t, newTestDeps(api.srv), false, "", tool, map[string]any{"project": "app", "app": "web"})
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); isErr || err != nil {
		t.Fatalf("%s: %q (error %v)", tool, text, isErr)
	}
	if tool == "list_deployments" {
		ds, _ := out["deployments"].([]any)
		if len(ds) != 1 {
			t.Fatalf("%s: %v", tool, out)
		}
		out, _ = ds[0].(map[string]any)
	}
	return out
}

// servingAPI has "web": caddy serves (d1), and a newer nginx (d2) in the given status.
// GET .../deployments/web describes the newest row, as hero-api does.
func servingAPI(t *testing.T, attemptStatus string) *appAPI {
	t.Helper()
	attempt := map[string]any{"id": "d2", "image": "nginx:1", "status": attemptStatus, "created_at": t1}
	row := map[string]any{"id": "d1", "app_name": "web", "kind": "app", "image": "caddy:1", "status": "running", "cpu": 1, "memory_mb": 256,
		"hostname": "web.heroapp.run", "service_scope": "public", "replicas": 1, "is_serving": true, "attempt_count": 2, "latest_attempt": attempt}
	return newAppAPI(t).
		on("GET "+projPath+"/deployments", []any{row}).
		on("GET "+projPath+"/deployments/web", map[string]any{"id": "d2", "app_name": "web", "image": "nginx:1", "status": attemptStatus}).
		on("GET "+projPath+"/deployments/web/status", map[string]any{"nomad_status": "running", "healthy": false}).
		on("GET "+projPath+"/deployment-status/d1", map[string]any{"readiness": "ready", "ready": true, "healthy": true, "reason": "it serves"}).
		on("GET "+projPath+"/deployment-status/d2", map[string]any{"readiness": "unhealthy", "reason": "the health check fails", "failure": "GET /nope returned 404"})
}

func TestMCPToolsNameTheServingVersion(t *testing.T) {
	for stored, shown := range map[string]string{"running": "rolling out", "pending": "rolling out", "failed": "failed"} {
		t.Run(stored, func(t *testing.T) {
			api := servingAPI(t, stored)
			want := map[string]any{"app": "web", "kind": "app", "deployment_id": "d1", "image": "caddy:1", "status": "running", "cpu": 1.0, "memory_mb": 256.0,
				"hostname": "web.heroapp.run", "url": "https://web.heroapp.run", "replicas": 1.0, "serving": true,
				"latest_attempt": map[string]any{"deployment_id": "d2", "image": "nginx:1", "status": shown, "created_at": t1}}
			if got := mcpWeb(t, api, "list_deployments"); !reflect.DeepEqual(got, want) {
				t.Errorf("list_deployments = %v\nwant %v", got, want)
			}
			// The one that serves is healthy, whatever the job says about the one beside it,
			// and needs no reason; the attempt has its own.
			want["healthy"], want["scheduler_status"] = true, "running"
			want["latest_attempt"] = map[string]any{"deployment_id": "d2", "image": "nginx:1", "status": shown, "created_at": t1,
				"readiness": "unhealthy", "reason": "the health check fails", "failure": "GET /nope returned 404"}
			if got := mcpWeb(t, api, "get_deployment"); !reflect.DeepEqual(got, want) {
				t.Errorf("get_deployment = %v\nwant %v", got, want)
			}
		})
	}
}

func TestMCPNothingServesAndAStagedVersionWaits(t *testing.T) {
	api := newAppAPI(t).on("GET "+projPath+"/deployments", []any{map[string]any{
		"id": "d1", "app_name": "web", "image": "caddy:1", "status": "stopped", "hostname": "web.heroapp.run", "service_scope": "internal", "is_serving": false,
		"staged": map[string]any{"id": "d3", "image": "nginx:2", "status": "staged", "created_at": t1, "next_url": "https://web--next.heroapp.run"}}})
	for _, tool := range []string{"list_deployments", "get_deployment"} {
		got := mcpWeb(t, api, tool)
		staged, _ := got["staged"].(map[string]any)
		if got["serving"] != false || got["status"] != "stopped" || got["kind"] != "app" || got["url"] != nil || got["latest_attempt"] != nil ||
			staged["deployment_id"] != "d3" || staged["status"] != "staged" || staged["next_url"] != "https://web--next.heroapp.run" {
			t.Errorf("%s = %v", tool, got)
		}
	}
}

func TestMCPGetDeploymentOfAnAppNotInTheList(t *testing.T) {
	api := newAppAPI(t).on("GET "+projPath+"/deployments", []any{})
	args := map[string]any{"project": "app", "app": "web"}
	if text, isErr := mcpCall(t, newTestDeps(api.srv), false, "", "get_deployment", args); !isErr || !strings.Contains(text, "no such route") {
		t.Errorf("a missing app: %q (error %v)", text, isErr)
	}
	// Created between the two requests: the detail names what serves too.
	api.on("GET "+projPath+"/deployments/web", map[string]any{"id": "d2", "app_name": "web", "image": "nginx:1", "status": "running",
		"serving": map[string]any{"id": "d1", "image": "caddy:1", "status": "running"}, "latest_attempt": map[string]any{"id": "d2", "image": "nginx:1", "status": "running"}})
	got := mcpWeb(t, api, "get_deployment")
	if a, _ := got["latest_attempt"].(map[string]any); got["deployment_id"] != "d1" || got["image"] != "caddy:1" || a["deployment_id"] != "d2" {
		t.Errorf("get_deployment = %v", got)
	}
	api.routes["GET "+projPath+"/deployments"] = appRoute{status: http.StatusInternalServerError, body: map[string]any{"error": "the API is down"}}
	for _, tool := range []string{"list_deployments", "get_deployment"} {
		if text, isErr := mcpCall(t, newTestDeps(api.srv), false, "", tool, args); !isErr || !strings.Contains(text, "the API is down") {
			t.Errorf("%s: %q (error %v)", tool, text, isErr)
		}
	}
}

// The API requires the health path the tool documents a default for, and its answer
// leaves out the scope: a private app has no public address.
func TestMCPDeployAppSendsTheDefaultHealthPathAndNamesNoURLForAPrivateApp(t *testing.T) {
	const route = "POST " + projPath + "/deployments"
	for _, public := range []bool{true, false} {
		api := newAppAPI(t).on(route, map[string]any{"id": "d1", "app_name": "web", "image": "caddy:1", "status": "running", "hostname": "web.heroapp.run"})
		text, isErr := mcpCall(t, newTestDeps(api.srv), true, "", "deploy_app", map[string]any{"project": "app", "app": "web", "image": "caddy:1", "public": public})
		if isErr || strings.Contains(text, `"url"`) != public || !strings.Contains(text, `"deployment_id": "d1"`) {
			t.Errorf("public %v: %s", public, text)
		}
		if b := api.body(route); !strings.Contains(b, `"health_path":"/"`) {
			t.Errorf("body = %s", b)
		}
	}
}
