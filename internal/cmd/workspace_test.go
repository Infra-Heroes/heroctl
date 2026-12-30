package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/workspace"
)

func runWS(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func TestWorkspaceLifecycle(t *testing.T) {
	d := t.TempDir()
	old := workspace.Dir
	workspace.Dir = func() (string, error) { return d, nil }
	t.Cleanup(func() { workspace.Dir = old })
	t.Setenv("HERO_WORKSPACE", "")

	if _, err := runWS(t, "workspace", "create", "Bad Name"); err == nil {
		t.Fatal("an invalid name must be refused")
	}
	if out, err := runWS(t, "workspace", "create", "acme", "--project", "shop", "--use"); err != nil || !strings.Contains(out, "heroctl login") {
		t.Fatalf("create: %v %s", err, out)
	}
	if _, err := runWS(t, "workspace", "create", "acme"); err == nil {
		t.Fatal("a duplicate must be refused")
	}
	if out, _ := runWS(t, "workspace", "current"); !strings.Contains(out, "acme (project shop") {
		t.Fatalf("current: %s", out)
	}
	if err := os.MkdirAll(filepath.Join(d, "tokens"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "tokens", "acme.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runWS(t, "workspace", "list")
	if err != nil || !strings.Contains(out, "*  acme") || !strings.Contains(out, "default") {
		t.Fatalf("list: %v\n%s", err, out)
	}
	if _, err := runWS(t, "workspace", "set", "acme", "--project", "blog"); err != nil {
		t.Fatal(err)
	}
	if out, _ := runWS(t, "workspace", "current"); !strings.Contains(out, "project blog") {
		t.Fatalf("after set: %s", out)
	}
	if _, err := runWS(t, "workspace", "use", "nope"); err == nil {
		t.Fatal("using an unknown workspace must fail")
	}
	if _, err := runWS(t, "workspace", "delete", "default"); err == nil {
		t.Fatal("default cannot be deleted")
	}
	if _, err := runWS(t, "workspace", "delete", "acme"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(d, "tokens", "acme.json")); !os.IsNotExist(err) {
		t.Error("the login of a deleted workspace must go with it")
	}
	if out, _ := runWS(t, "workspace", "current"); !strings.HasPrefix(out, "default") {
		t.Fatalf("after delete: %s", out)
	}
	if _, err := runWS(t, "workspace", "set", "nope"); err == nil {
		t.Fatal("set on unknown must fail")
	}
	if _, err := runWS(t, "workspace", "delete", "nope"); err == nil {
		t.Fatal("delete unknown must fail")
	}
}

func TestWorkspaceFillsProjectAndPicksTheLogin(t *testing.T) {
	d := t.TempDir()
	old := workspace.Dir
	workspace.Dir = func() (string, error) { return d, nil }
	t.Cleanup(func() { workspace.Dir = old })
	f, _ := workspace.Load()
	f.Workspaces["acme"] = workspace.Workspace{Project: "shop"}
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERO_WORKSPACE", "acme")

	root := newRootCmd()
	cmd := findCmd(t, root, "secrets", "list")
	if _, err := activateWorkspace(cmd, ""); err != nil {
		t.Fatal(err)
	}
	if got := cmd.Flags().Lookup("project").Value.String(); got != "shop" {
		t.Errorf("project = %q", got)
	}
	// An explicit --project wins.
	cmd2 := findCmd(t, newRootCmd(), "secrets", "list")
	_ = cmd2.Flags().Set("project", "other")
	if _, err := activateWorkspace(cmd2, ""); err != nil {
		t.Fatal(err)
	}
	if got := cmd2.Flags().Lookup("project").Value.String(); got != "other" {
		t.Errorf("explicit project lost: %q", got)
	}
	if _, err := activateWorkspace(cmd2, "missing"); err == nil {
		t.Error("an unknown workspace must be an error")
	}
}

// The --project of "members invite" is <project-id>:<role>: the default project of a
// workspace is no value for it, and one given by hand goes out as it is.
func TestMembersInviteIgnoresTheWorkspaceProject(t *testing.T) {
	seedWorkspaces(t)
	t.Setenv("HERO_TOKEN", "tok")
	t.Setenv("HERO_NO_MAINTENANCE_WARNING", "1")
	const route = "POST /api/v1/invitations"
	for _, tc := range []struct {
		args []string
		want []any
	}{
		{nil, nil},
		{[]string{"--project", "proj-1:viewer"}, []any{map[string]any{"project_id": "proj-1", "role": "viewer"}}},
	} {
		api := newAppAPI(t).on(route, map[string]any{"id": "inv-1", "token": "t", "email": "a@example.com", "org_role": "member"})
		t.Setenv("HERO_API_URL", api.srv.URL)
		if out, err := runWS(t, append([]string{"members", "invite", "a@example.com"}, tc.args...)...); err != nil {
			t.Fatalf("%v: %v %s", tc.args, err, out)
		}
		var body map[string]any
		if err := json.Unmarshal([]byte(api.body(route)), &body); err != nil {
			t.Fatalf("%v: %v in %v", tc.args, err, api.all())
		}
		got, _ := body["project_roles"].([]any)
		if body["email"] != "a@example.com" || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%v sent %v", tc.args, body)
		}
	}
}

// Through the root, as the program runs: cobra must not miss a required --project that the
// workspace filled in, and one given by hand still wins.
func TestTheWorkspaceProjectCountsWhereProjectIsRequired(t *testing.T) {
	seedWorkspaces(t)
	t.Setenv("HERO_TOKEN", "tok")
	t.Setenv("HERO_NO_MAINTENANCE_WARNING", "1")
	api := newAppAPI(t).
		on("GET /api/v1/projects", []map[string]any{{"id": "proj-1", "name": "app"}, {"id": "proj-2", "name": "shop"}}).
		on("GET "+projPath+"/secrets", []map[string]any{{"id": "s1", "key": "OF_APP"}}).
		on("GET /api/v1/projects/proj-2/secrets", []map[string]any{{"id": "s2", "key": "OF_SHOP"}})
	t.Setenv("HERO_API_URL", api.srv.URL)
	for want, args := range map[string][]string{
		"OF_SHOP": {"secrets", "list"},
		"OF_APP":  {"secrets", "list", "--project", "app"},
	} {
		if out, err := runWS(t, args...); err != nil || !strings.Contains(out, want) {
			t.Errorf("%v: %v %q, want %s", args, err, out, want)
		}
	}
}

// Without --project the trash is that of all projects, whatever project the workspace names.
func TestTrashIgnoresTheWorkspaceProject(t *testing.T) {
	seedWorkspaces(t)
	t.Setenv("HERO_TOKEN", "tok")
	t.Setenv("HERO_NO_MAINTENANCE_WARNING", "1")
	for _, args := range [][]string{{"list"}, {"restore", "data"}, {"delete", "data", "--yes"}} {
		api := newAppAPI(t).on("GET /api/v1/trash", []map[string]any{{"id": "tr-1", "kind": "volume", "name": "data", "project_name": "other", "deleted_at": t0, "purge_after": t1}})
		t.Setenv("HERO_API_URL", api.srv.URL)
		out, err := runWS(t, append([]string{"trash"}, args...)...)
		if args[0] == "list" {
			if err != nil || !strings.Contains(out, "data") {
				t.Errorf("list: %v %q", err, out)
			}
			continue
		}
		// It found the entry if it went on to change it.
		if len(api.changes()) != 1 {
			t.Errorf("%v: %v, sent %v", args, err, api.all())
		}
	}
}
