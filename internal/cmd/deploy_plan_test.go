package cmd

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const planToml = `[app]
name = "web"
custom_domains = ["www.example.com"]

[deploy]
cpu = 2
memory_mb = 1024
port = 8080
health_path = "/healthz"
scale_to_zero = true
max_replicas = 1

[env]
MODE = "prod"
NEW = "value-nobody-may-see"
API_KEY = "secret:API_KEY"

[labels]
team = "blue"

[[databases]]
name = "db"
engine = "postgres"
size_gb = 2

[[databases]]
name = "cache"
engine = "redis"

[[volumes]]
name = "data"
mount = "/data"

[[jobs]]
name = "nightly"
schedule = "0 3 * * *"
command = "true"

[[jobs]]
name = "hourly"
schedule = "0 * * * *"
command = "true"

[network]
mode = "allow"
rules = ["example.com:443"]
`

// failedAttempt is the answer for the app "web" when the newest deployment, dep-2,
// failed and dep-1 serves with the given settings.
func failedAttempt(serving map[string]any) map[string]any {
	return map[string]any{
		"id": "dep-2", "app_name": "web", "status": "failed", "image": "img:1", "cpu": 4, "memory_mb": 4096, "port": 9999,
		"min_replicas": 5, "max_replicas": 9, "health_path": "/failed", "health_check_type": "http", "scale_to_zero": true,
		"service_scope": "internal", "env": serving["env"], "labels": map[string]any{"failed": "1"}, "serving": serving,
	}
}

// planAPI has the app "web" with a database, two jobs and a volume. Its newest
// deployment failed.
func planAPI(t *testing.T) *appAPI {
	a := newAppAPI(t)
	job := func(name, schedule string) map[string]any {
		return map[string]any{"id": "dep-" + name, "app_name": "web-" + name, "labels": map[string]any{labelJobFor: "web", labelJobName: name, labelJobSchedule: schedule}}
	}
	a.on("GET /api/v1/orgs/me", orgMe)
	a.on("GET "+projPath+"/deployments/web", failedAttempt(map[string]any{
		"id": "dep-1", "status": "running", "image": "img:0", "cpu": 1, "memory_mb": 256, "port": 8080,
		"min_replicas": 1, "max_replicas": 3, "health_path": "/healthz", "health_check_type": "http", "scale_to_zero": false,
		"service_scope": "public", "env": map[string]any{"MODE": "dev", "OLD": "x", "API_KEY": "secret:API_KEY"},
		"labels": map[string]any{"team": "red", "gone": "1"},
	}))
	a.on("GET "+projPath+"/deployments", []map[string]any{
		{"id": "dep-1", "app_name": "web"}, {"id": "dep-2", "app_name": "web", "created_at": t1},
		{"id": "dep-db", "app_name": "web-db", "status": "stopped", "labels": map[string]any{"hero-managed-db": "postgres"}},
		{"id": "dep-x", "app_name": "other"},
		job("nightly", "0 1 * * *"), job("weekly", "0 0 * * 0"),
	})
	a.on("GET "+projPath+"/volumes", []map[string]any{
		{"id": "v1", "name": "data", "size_gb": 5, "status": "available"},
		{"id": "v2", "name": "uploads", "size_gb": 10, "status": "attached", "attached_deployment_id": "dep-1", "mount_path": "/uploads"},
	})
	a.on("GET "+projPath+"/secrets", []map[string]any{{"key": "API_KEY"}})
	a.on("GET "+projPath+"/egress", map[string]any{"mode": "off", "rules": []any{}})
	a.on("GET /api/v1/billing/estimate", map[string]any{"hourly_micro_eur": 1000, "monthly_micro_eur": 730000})
	return a
}

func dryRun(t *testing.T, a *appAPI, body string, args ...string) cmdRun {
	t.Helper()
	writeToml(t, body)
	r := a.run(t, func(d *Deps) *cobra.Command { return deployCmd(d) }, "", append([]string{"--project", "app", "--image", "img:2", "--dry-run"}, args...)...)
	if c := a.changes(); len(c) > 0 {
		t.Errorf("a dry run changed something: %v", c)
	}
	return r
}

func TestDryRunShowsWhatADeployChanges(t *testing.T) {
	r := dryRun(t, planAPI(t), planToml)
	if r.err != nil {
		t.Fatal(r.err)
	}
	got := strings.Join(strings.Fields(r.stdout), " ")
	wantText(t, got, "nothing is built, submitted or changed", "web in project app would be updated",
		"~ image img:0 -> img:2", "~ cpu 1 vCPU -> 2 vCPU", "~ memory 256 MB -> 1024 MB", "~ replicas 1 to 3 -> 1 ",
		"~ scale to zero off -> on", "+ variable NEW", "+ variable DATABASE_URL", "~ variable MODE", "- variable OLD",
		"+ custom domains www.example.com", "~ label team red -> blue", "- label gone 1",
		"+ database web-cache", "web-db is stopped and would be started",
		"+ volume data /data", "- volume uploads /uploads", "short downtime",
		"~ job nightly 0 1 * * * UTC -> 0 3 * * * UTC", "+ job hourly", "- job weekly",
		"~ network of the project off -> allow", "Cost: unchanged, 0.73 EUR per month")
	for _, not := range []string{"value-nobody-may-see", "prod", "variable API_KEY", " port ", "health check", "database web-db docker", "visibility", "newest attempt", "label failed"} {
		if strings.Contains(got, not) {
			t.Errorf("%q must not be shown:\n%s", not, r.stdout)
		}
	}
}

const runningToml = `[app]
name = "web"
[deploy]
cpu = 1
memory_mb = 512
port = 8080
health_path = "/"
max_replicas = 2
[env]
MODE = "prod"
[labels]
team = "red"
`

// The file says what serves, so nothing changes, whatever the failed attempt had.
func TestDryRunComparesWithWhatServesNotWithAFailedAttempt(t *testing.T) {
	serving := func() map[string]any {
		return map[string]any{
			"id": "dep-1", "status": "running", "image": "img:2", "cpu": 1, "memory_mb": 512, "port": 8080, "health_path": "/", "health_check_type": "http",
			"min_replicas": 1, "max_replicas": 2, "scale_to_zero": false, "service_scope": "public",
			"env": map[string]any{"MODE": "prod"}, "labels": map[string]any{"team": "red"},
		}
	}
	run := func(t *testing.T, s map[string]any) string {
		t.Helper()
		a := planAPI(t)
		a.on("GET "+projPath+"/deployments/web", failedAttempt(s))
		a.on("GET "+projPath+"/deployments", []any{}).on("GET "+projPath+"/volumes", []any{})
		a.on("GET /api/v1/billing/estimate", func(r *http.Request) any {
			mb, _ := strconv.Atoi(r.URL.Query().Get("memory_mb"))
			return map[string]any{"hourly_micro_eur": 1, "monthly_micro_eur": mb * 10000}
		})
		r := dryRun(t, a, runningToml)
		if r.err != nil {
			t.Fatal(r.err)
		}
		return strings.Join(strings.Fields(r.stdout), " ")
	}

	got := run(t, serving())
	wantText(t, got, "no setting changes", "Cost: unchanged")
	if strings.Contains(got, "newest attempt") {
		t.Errorf("everything is compared with what serves:\n%s", got)
	}

	// An older API does not say these of the serving version; the plan says so.
	old := serving()
	for _, k := range []string{"min_replicas", "max_replicas", "scale_to_zero", "service_scope", "labels"} {
		delete(old, k)
	}
	wantText(t, run(t, old), "~ replicas 5 to 9 -> 1 to 2", "~ visibility private -> public", "- label failed 1",
		"the newest attempt is not the version that serves; labels, replicas, visibility and scale to zero are compared with that attempt")
}

func TestDryRunOfANewApp(t *testing.T) {
	a := planAPI(t)
	delete(a.routes, "GET "+projPath+"/deployments/web")
	a.on("GET "+projPath+"/deployments", []any{})
	r := dryRun(t, a, planToml)
	if r.err != nil {
		t.Fatal(r.err)
	}
	got := strings.Join(strings.Fields(r.stdout), " ")
	wantText(t, got, "web would be created", "+ image img:2", "+ visibility public", "+ database web-db", "Cost: 0.73 EUR", "+ job nightly")
}

func TestDryRunNamesWhatWouldStopTheDeploy(t *testing.T) {
	a := planAPI(t)
	a.on("GET "+projPath+"/secrets", []any{})
	a.on("GET "+projPath+"/deployments", []map[string]any{{"id": "dep-x", "app_name": "other"}, {"id": "dep-db", "app_name": "web-db"}})
	a.on("GET "+projPath+"/volumes", []map[string]any{
		{"id": "v1", "name": "data", "size_gb": 5, "attached_deployment_id": "dep-x", "mount_path": "/data"},
		{"id": "v3", "name": "web-cache-data", "size_gb": 5},
	})
	r := dryRun(t, a, planToml, "--json")
	if r.err == nil || !strings.Contains(r.err.Error(), "4 problem") {
		t.Fatalf("err = %v\n%s", r.err, r.stdout)
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, "app_name", "project", "action", "changes", "notes", "problems", "cost")
	wantText(t, r.stdout, "no secret API_KEY", "is attached to other", "is not a managed database", "exists without its deployment")
}

func TestDryRunWithoutAnyChange(t *testing.T) {
	a := planAPI(t)
	a.on("GET "+projPath+"/deployments/web", map[string]any{"id": "dep-2", "app_name": "web", "status": "stopped", "image": "img:2", "cpu": 1, "memory_mb": 512, "port": 8080,
		"health_path": "/", "health_check_type": "http", "env": map[string]any{"A": "***"}, "labels": map[string]any{labelCustomDomains: "www.example.com"}})
	a.on("GET "+projPath+"/deployments", []any{}).on("GET "+projPath+"/volumes", []any{})
	delete(a.routes, "GET /api/v1/billing/estimate")
	r := dryRun(t, a, "[app]\nname = \"web\"\n[deploy]\nhealth_path = \"/\"\n[env]\nA = \"1\"\n")
	if r.err != nil {
		t.Fatal(r.err)
	}
	wantText(t, r.stdout, "no setting changes", "the deploy starts it", "keeps its own: www.example.com", "1 variable(s) could not be compared")
	if strings.Contains(r.stdout, "Cost") {
		t.Errorf("no price was read:\n%s", r.stdout)
	}
}

func TestDryRunStopsWhenItCannotRead(t *testing.T) {
	for _, route := range []string{"/api/v1/orgs/me", projPath + "/deployments/web", projPath + "/deployments", projPath + "/volumes", projPath + "/egress"} {
		a := planAPI(t)
		a.routes["GET "+route] = appRoute{status: http.StatusInternalServerError, body: map[string]any{"error": "down"}}
		if r := dryRun(t, a, planToml); r.err == nil {
			t.Errorf("%s failed and the plan was shown:\n%s", route, r.stdout)
		}
	}
}

func TestPlanTexts(t *testing.T) {
	for got, want := range map[string]string{
		replicaText(0, 0): "1", replicaText(2, 1): "2", healthText("none", "/"): "none", healthText("", "/x"): "http /x", scopeText("internal"): "private",
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
