package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

const trashDay = "2026-12-31T17:00:00Z"

// trashAPI is a hero-api with a trash. It records the changes with query and body.
type trashAPI struct {
	entries []map[string]any
	answer  map[string]any
	status  int
	calls   []string
}

func (a *trashAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if r.Method != http.MethodGet {
		a.calls = append(a.calls, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(body)))
	}
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case a.status != 0 && r.Method != http.MethodGet:
		w.WriteHeader(a.status)
		reply(map[string]string{"error": "the name is in use"})
	case r.URL.Path == "/api/v1/trash":
		reply(a.entries)
	case strings.HasSuffix(r.URL.Path, "/restore"):
		reply(a.answer)
	case r.URL.Path == "/api/v1/projects" && r.Method == http.MethodGet:
		reply([]map[string]any{{"id": "p1", "name": "shop"}})
	case r.URL.Path == "/api/v1/projects/p1/volumes":
		reply([]map[string]any{{"id": "v1", "name": "app-db-data", "size_gb": 2, "status": "available"}})
	case r.URL.Path == "/api/v1/projects/p1/deployments":
		reply([]map[string]any{{"id": "d1", "app_name": "app-db", "status": "running",
			"labels": map[string]string{"hero-managed-db": "postgres", "hero-db-for": "app"}}})
	default:
		if r.URL.Query().Get("permanent") == "" {
			w.Header().Set(client.TrashUntilHeader, trashDay)
		}
		reply(map[string]string{"status": "deleted"})
	}
}

func (a *trashAPI) run(t *testing.T, root func(*Deps) *cobra.Command, args ...string) cmdRun {
	t.Helper()
	a.calls = nil
	srv := httptest.NewServer(a)
	defer srv.Close()
	return runUnder(t, context.Background(), root(newTestDeps(srv)), "", args...)
}

func trashEntries() []map[string]any {
	e := func(id, kind, name, project string) map[string]any {
		return map[string]any{"id": id, "kind": kind, "name": name, "project_id": "p-" + project, "project_name": project,
			"size_gb": 0, "contains": []any{}, "deleted_by": "u1", "deleted_at": "2026-12-24T17:00:00Z", "purge_after": trashDay}
	}
	data := e("t1", "volume", "data", "shop")
	data["size_gb"], data["deleted_by_email"] = 5, "a@example.com"
	disk := e("t3", "sandbox_disk", "box", "shop")
	old := e("t4", "project", "old", "old")
	old["contains"] = []map[string]any{{"kind": "app", "name": "web"}, {"kind": "volume", "name": "x"}}
	return []map[string]any{data, e("t2", "secret", "data", "shop"), disk, old}
}

func TestTrashList(t *testing.T) {
	a := &trashAPI{entries: trashEntries()}
	r := a.run(t, trashCmd, "trash", "list")
	if r.err != nil {
		t.Fatal(r.err)
	}
	mustContain(t, "list", r.stdout, "volume (5 GB)", "sandbox disk before reset", "project (+2)", "t4", "KEPT UNTIL")
	r = a.run(t, trashCmd, "trash", "list", "--project", "shop", "--json")
	rows := jsonArray(t, r.stdout)
	if len(rows) != 3 {
		t.Fatalf("%d rows", len(rows))
	}
	want := map[string]any{"trash_id": "t1", "kind": "volume", "name": "data", "project": "shop", "size_gb": 5.0, "contains": []any{},
		"deleted_by": "a@example.com", "deleted_at": "2026-12-24T17:00:00Z", "purge_after": trashDay}
	if !reflect.DeepEqual(rows[0], want) {
		t.Errorf("row = %v\nwant  %v", rows[0], want)
	}
	if rows[1].(map[string]any)["size_gb"] != nil {
		t.Error("a secret has a size")
	}
	a.entries = nil
	if r = a.run(t, trashCmd, "trash", "list"); r.stdout != "The trash is empty.\n" {
		t.Errorf("empty: %q", r.stdout)
	}
	if r = a.run(t, trashCmd, "trash", "list", "--json"); strings.TrimSpace(r.stdout) != "[]" {
		t.Errorf("empty json: %q", r.stdout)
	}
}

func TestTrashRestore(t *testing.T) {
	a := &trashAPI{entries: trashEntries(), answer: map[string]any{"status": "restored", "kind": "project", "name": "old",
		"project_id": "p-old", "started": true, "warnings": []string{`volume "x" no longer exists`}}}
	r := a.run(t, trashCmd, "trash", "restore", "old")
	if r.err != nil || !reflect.DeepEqual(a.calls, []string{"POST /api/v1/trash/t4/restore"}) {
		t.Fatalf("%v, sent %q", r.err, a.calls)
	}
	if r.stdout != "Restored: project old. It is starting.\n" || r.stderr != "Warning: volume \"x\" no longer exists\n" {
		t.Errorf("stdout %q, stderr %q", r.stdout, r.stderr)
	}
	r = a.run(t, trashCmd, "trash", "restore", "t4", "--json")
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"trash_id": "t4", "project": "old", "restored": true, "started": true})

	// Two things of that name: it does not guess.
	r = a.run(t, trashCmd, "trash", "restore", "data", "--project", "shop")
	if r.err == nil || len(a.calls) != 0 {
		t.Fatalf("%v, sent %q", r.err, a.calls)
	}
	mustContain(t, "error", r.err.Error(), "2 times", "t1  volume", "t2  secret")
	r = a.run(t, trashCmd, "trash", "restore", "data", "--kind", "volume", "--name", "data-old")
	if r.err != nil || !reflect.DeepEqual(a.calls, []string{`POST /api/v1/trash/t1/restore {"name":"data-old"}`}) {
		t.Errorf("%v, sent %q", r.err, a.calls)
	}
	if r = a.run(t, trashCmd, "trash", "restore", "nope"); r.err == nil || !strings.Contains(r.err.Error(), "not in the trash") {
		t.Errorf("unknown: %v", r.err)
	}
	a.status = http.StatusConflict
	if r = a.run(t, trashCmd, "trash", "restore", "old"); r.err == nil || r.err.Error() != "restore old: the name is in use" || r.stdout != "" {
		t.Errorf("refused: %v %q", r.err, r.stdout)
	}
}

func TestTrashDelete(t *testing.T) {
	a := &trashAPI{entries: trashEntries()}
	setTTY(t, false)
	r := a.run(t, trashCmd, "trash", "delete", "data", "--project", "shop", "--kind", "volume")
	if r.err == nil || !strings.Contains(r.err.Error(), "heroctl trash delete data --project shop --kind volume --yes") || len(a.calls) != 0 {
		t.Errorf("unasked: %v, sent %q", r.err, a.calls)
	}
	r = a.run(t, trashCmd, "trash", "delete", "old", "--yes")
	if r.err != nil || r.stdout != "old removed for good.\n" || !reflect.DeepEqual(a.calls, []string{"DELETE /api/v1/trash/t4"}) {
		t.Errorf("%v %q, sent %q", r.err, r.stdout, a.calls)
	}
	r = a.run(t, trashCmd, "trash", "delete", "t1", "--yes", "--json")
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"trash_id": "t1", "kind": "volume", "deleted": true})
	setTTY(t, true)
	if r = a.run(t, trashCmd, "trash", "delete", "old"); r.err != nil || len(a.calls) != 0 {
		t.Errorf("not confirmed: %v, sent %q", r.err, a.calls)
	}
	mustContain(t, "question", r.stderr, `project (+2) "old"`, "for good", "cannot be undone")
	a.status = http.StatusForbidden
	if r = a.run(t, trashCmd, "trash", "delete", "old", "--yes"); r.err == nil || r.stdout != "" {
		t.Errorf("refused: %v %q", r.err, r.stdout)
	}
}

// Every delete says until when it can be undone and how, and --permanent reaches
// the server on every request it makes.
func TestDeletes_TrashAndPermanent(t *testing.T) {
	for _, c := range []struct {
		root    func(*Deps) *cobra.Command
		args    []string
		restore string
		calls   []string
	}{
		{volumesCmd, []string{"volumes", "destroy", "app-db-data", "--project", "shop"}, "app-db-data --project shop", []string{"DELETE /api/v1/projects/p1/volumes/v1"}},
		{secretsCmd, []string{"secrets", "delete", "KEY", "--project", "shop"}, "KEY --project shop", []string{"DELETE /api/v1/projects/p1/secrets/KEY"}},
		{deploymentsCmd, []string{"deployments", "delete", "web", "--project", "shop"}, "web --project shop", []string{"DELETE /api/v1/projects/p1/deployments/web"}},
		{sandboxCmd, []string{"sandbox", "delete", "box", "--project", "shop"}, "box --project shop", []string{"DELETE /api/v1/projects/p1/deployments/box"}},
		{sandboxCmd, []string{"sandbox", "reset", "box", "--project", "shop"}, "box --project shop", []string{"POST /api/v1/projects/p1/deployments/box/reset"}},
		{projectsCmd, []string{"projects", "delete", "shop"}, "shop", []string{"DELETE /api/v1/projects/p1"}},
		{dbCmd, []string{"db", "destroy", "app-db", "--project", "shop"}, "app-db --project shop", []string{
			"DELETE /api/v1/projects/p1/deployments/app-db", "DELETE /api/v1/projects/p1/volumes/v1",
			"DELETE /api/v1/projects/p1/secrets/APP_DB_PASSWORD", "DELETE /api/v1/projects/p1/secrets/APP_DB_URL"}},
	} {
		t.Run(strings.Join(c.args[:2], " "), func(t *testing.T) {
			a := &trashAPI{}
			setTTY(t, false)
			r := a.run(t, c.root, append(append([]string{}, c.args...), "--yes")...)
			if r.err != nil || !reflect.DeepEqual(a.calls, c.calls) {
				t.Fatalf("%v, sent %q", r.err, a.calls)
			}
			mustContain(t, "stdout", r.stdout, "n the trash until ", "heroctl trash restore "+c.restore+"\n")
			r = a.run(t, c.root, append(append([]string{}, c.args...), "--yes", "--json")...)
			hasFields(t, jsonObject(t, r.stdout), map[string]any{"trash_until": trashDay})

			r = a.run(t, c.root, append(append([]string{}, c.args...), "--permanent")...)
			if r.err == nil || len(a.calls) != 0 {
				t.Fatalf("unasked: %v, sent %q", r.err, a.calls)
			}
			r = a.run(t, c.root, append(append([]string{}, c.args...), "--permanent", "--yes", "--json")...)
			var want []string
			for _, call := range c.calls {
				want = append(want, call+"?permanent=true")
			}
			if r.err != nil || !reflect.DeepEqual(a.calls, want) {
				t.Errorf("permanent: %v, sent %q", r.err, a.calls)
			}
			hasFields(t, jsonObject(t, r.stdout), map[string]any{"trash_until": nil})
			setTTY(t, true)
			r = a.run(t, c.root, append(append([]string{}, c.args...), "--permanent")...)
			mustContain(t, "question", r.stderr, "cannot be undone")
			mustNotContain(t, "question", r.stderr, "trash restore")
		})
	}
}
