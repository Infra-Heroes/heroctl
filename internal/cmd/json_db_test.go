package cmd

import (
	"net/http"
	"strings"
	"testing"
)

// --json on db.

var dbDeployments = []map[string]any{
	{"id": "dep-app", "app_name": "shop", "status": "running", "image": "api/x/app:1"},
	{"id": "dep-db-1", "app_name": "shop-db", "status": "running", "image": "docker.io/library/postgres:17-alpine",
		"labels": map[string]string{"hero-managed-db": "postgres", "hero-db-for": "shop"}, "env": map[string]string{"POSTGRES_PASSWORD": "s3cret"}},
	{"id": "dep-db-2", "app_name": "cache", "status": "stopped", "image": "docker.io/library/redis:7",
		"labels": map[string]string{"hero-managed-db": "redis"}},
}

func dbCases() []jsonCase {
	return []jsonCase{
		{
			name: "db list", root: dbCmd, args: []string{"list", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) { a.on("GET "+projPath+"/deployments", dbDeployments) },
			array: true, items: 2, keys: ks("name", "deployment_id", "engine", "for_app", "status", "image"),
			fields: map[string]any{"name": "cache", "deployment_id": "dep-db-2", "engine": "redis", "for_app": nil, "status": "stopped",
				"image": "docker.io/library/redis:7"},
		},
		{
			name: "db destroy", root: dbCmd, args: []string{"destroy", "shop-db", "--project", "app", "--yes"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+projPath+"/deployments", dbDeployments)
				a.on("DELETE "+projPath+"/deployments/shop-db", nil)
				a.on("GET "+projPath+"/volumes", []map[string]any{{"id": "vol-9", "name": "shop-db-data"}})
				a.on("DELETE "+projPath+"/volumes/vol-9", nil)
				a.on("DELETE "+projPath+"/secrets/SHOP_DB_PASSWORD", nil)
				a.on("DELETE "+projPath+"/secrets/SHOP_DB_URL", nil)
			},
			keys: ks("database", "project", "deployment_deleted", "volume", "volume_deleted", "secrets_deleted", "warnings", "trash_until"),
			fields: map[string]any{"database": "shop-db", "project": "app", "deployment_deleted": true, "volume": "shop-db-data",
				"volume_deleted": true, "secrets_deleted": []any{"SHOP_DB_PASSWORD", "SHOP_DB_URL"}, "warnings": []any{}},
			changes: []string{"DELETE " + projPath + "/deployments/shop-db", "DELETE " + projPath + "/volumes/vol-9",
				"DELETE " + projPath + "/secrets/SHOP_DB_PASSWORD", "DELETE " + projPath + "/secrets/SHOP_DB_URL"},
		},
	}
}

func TestDBListJSON_NeverTheEnvironmentAndTheFullImage(t *testing.T) {
	c := caseNamed(t, dbCases(), "db list")
	api := c.prepare(t)
	r := api.run(t, c.root, "", "list", "--project", "app", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	mustNotContain(t, "stdout", r.stdout, "s3cret", "POSTGRES_PASSWORD", `"env"`)
	items := jsonArray(t, r.stdout)
	hasFields(t, items[1].(map[string]any), map[string]any{"name": "shop-db", "deployment_id": "dep-db-1", "engine": "postgres", "for_app": "shop",
		"status": "running", "image": "docker.io/library/postgres:17-alpine"})
}

func TestDBDestroyJSON_ReportsWhatItRemovedAndTheWarningGoesToStderr(t *testing.T) {
	c := caseNamed(t, dbCases(), "db destroy")
	api := c.prepare(t)
	// The volume cannot be deleted, one secret is gone already: both are best effort.
	api.routes["DELETE "+projPath+"/volumes/vol-9"] = appRoute{status: http.StatusForbidden, body: map[string]any{"error": "no scope"}}
	api.routes["DELETE "+projPath+"/secrets/SHOP_DB_URL"] = appRoute{status: http.StatusNotFound, body: map[string]any{"error": "gone"}}
	r := api.run(t, c.root, "", "destroy", "shop-db", "--project", "app", "--yes", "--json")
	if r.err != nil {
		t.Fatalf("the exit status stays 0: %v", r.err)
	}
	m := jsonObject(t, r.stdout)
	hasFields(t, m, map[string]any{"deployment_deleted": true, "volume": "shop-db-data", "volume_deleted": false,
		"secrets_deleted": []any{"SHOP_DB_PASSWORD"}})
	w := m["warnings"].([]any)
	if len(w) != 1 || !strings.HasPrefix(w[0].(string), "Warning: the volume shop-db-data was not deleted:") {
		t.Errorf("warnings = %v", w)
	}
	mustContain(t, "stderr", r.stderr, w[0].(string)+"\n")
	mustNotContain(t, "stdout", r.stdout, "Database shop-db deleted")

	// The same run without --json prints the warning on stdout, as it always did.
	r = api.run(t, c.root, "", "destroy", "shop-db", "--project", "app", "--yes")
	if r.err != nil || r.stderr != "" {
		t.Fatalf("err = %v, stderr = %q", r.err, r.stderr)
	}
	mustContain(t, "stdout", r.stdout, "Warning: the volume shop-db-data was not deleted: ", "Database shop-db deleted.\n")
}

func TestDBDestroyJSON_ADatabaseWithoutAVolumeHasNullVolume(t *testing.T) {
	c := caseNamed(t, dbCases(), "db destroy")
	api := c.prepare(t)
	api.on("GET "+projPath+"/volumes", []map[string]any{})
	r := api.run(t, c.root, "", "destroy", "shop-db", "--project", "app", "--yes", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"volume": nil, "volume_deleted": false, "warnings": []any{}})
}

func TestDBDestroyJSON_ANameThatIsNoDatabaseChangesNothing(t *testing.T) {
	c := caseNamed(t, dbCases(), "db destroy")
	api := c.prepare(t)
	r := api.run(t, c.root, "", "destroy", "shop", "--project", "app", "--yes", "--json")
	if r.err == nil || r.stdout != "" {
		t.Errorf("err = %v, stdout = %q", r.err, r.stdout)
	}
	sameRequests(t, "changes", api.changes(), nil)
}
