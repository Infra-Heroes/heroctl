package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A plain member cannot create a project, so heroctl must not tell them to.
func TestOnlyThoseWhoMayCreateAProjectAreToldTo(t *testing.T) {
	const create = "heroctl projects create"
	org := func(role string) any {
		return map[string]any{"orgs": []any{
			map[string]any{"name": "other", "role": "owner", "current": role == ""},
			map[string]any{"name": "shop", "role": role, "current": role != ""},
		}}
	}
	for name, tc := range map[string]struct {
		orgs     any // nil: the role cannot be read
		projects []any
		create   bool
		missing  string
	}{
		"member without a project": {org("member"), []any{}, false, "no access to any project yet"},
		"member with a project":    {org("member"), []any{map[string]any{"id": "p", "name": "blog"}}, false, "Your projects: blog."},
		"admin":                    {org("admin"), []any{}, true, "you have no projects yet"},
		"owner":                    {org("owner"), []any{}, true, "you have no projects yet"},
		"role of another org":      {org(""), []any{}, true, "you have no projects yet"},
		"no current org":           {map[string]any{"orgs": []any{}}, []any{}, true, "you have no projects yet"},
		"role unknown":             {nil, []any{}, true, "you have no projects yet"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api/v1/projects":
					_ = json.NewEncoder(w).Encode(tc.projects)
				case r.URL.Path == "/api/v1/orgs/mine" && tc.orgs != nil:
					_ = json.NewEncoder(w).Encode(tc.orgs)
				default:
					http.Error(w, `{"error":"no"}`, http.StatusForbidden)
				}
			}))
			defer srv.Close()

			_, err := resolveProject(context.Background(), newTestDeps(srv), "xyzzy")
			if err == nil || !strings.Contains(err.Error(), tc.missing) ||
				strings.Contains(err.Error(), create) != tc.create || strings.Contains(err.Error(), askForProject) == tc.create {
				t.Errorf("unknown project: %v", err)
			}
			if len(tc.projects) > 0 {
				return
			}
			out := runCmd(t, srv, projectsCmd, "list")
			if strings.Contains(out, create) != tc.create || strings.Contains(out, askForProject) == tc.create {
				t.Errorf("projects list: %q", out)
			}
		})
	}
}
