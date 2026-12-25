package cmd

import (
	"strings"
	"testing"
)

func TestMCPCreateTools(t *testing.T) {
	for _, c := range []struct {
		tool       string
		args       map[string]any
		want, call string
	}{
		{"create_project", map[string]any{"name": "new"}, `"p3"`, `POST /api/v1/projects  {"name":"new"}`},
		{"deploy_app", map[string]any{"project": "web", "app": "api", "image": "img:2", "port": 3000, "public": false},
			`"status": "pending"`, `"service_scope":"internal"`},
		{"create_sandbox", map[string]any{"project": "web", "name": "box", "disk_gb": 20}, `"kind": "sandbox"`, `"disk_gb":20`},
		{"reset_sandbox", map[string]any{"project": "web", "app": "box"}, `"ok": true`, "POST /api/v1/projects/p1/deployments/box/reset"},
		{"delete_deployment", map[string]any{"project": "web", "app": "api", "approval_id": "a9"}, `"ok": true`, "DELETE /api/v1/projects/p1/deployments/api a9"},
		{"scale_deployment", map[string]any{"project": "web", "app": "api", "cpu": 2}, `"ok": true`, `/api/resources  {"cpu":2}`},
		{"set_domains", map[string]any{"project": "web", "app": "api", "domains": []any{"a.de"}}, `"ok": true`, `PUT /api/v1/projects/p1/deployments/api/domains  {"domains":["a.de"]}`},
		{"set_secret", map[string]any{"project": "web", "name": "K", "value": "v"}, `"use_as": "secret:K"`, `POST /api/v1/projects/p1/secrets`},
		{"set_env", map[string]any{"project": "web", "app": "api", "env": map[string]any{"C": "3"}, "unset": []any{"A"}}, `"C"`, `{"env":{"B":"secret:B","C":"3"}}`},
		{"create_sandbox", map[string]any{"project": "web", "name": "b2", "approval_id": "a9"}, `"kind": "sandbox"`, "/p1/deployments a9"},
		{"reset_sandbox", map[string]any{"project": "web", "app": "box", "approval_id": "a9"}, `"ok": true`, "/box/reset a9"},
		{"scale_deployment", map[string]any{"project": "web", "app": "api", "cpu": 2, "approval_id": "a9"}, `"ok": true`, "/api/resources a9"},
		{"set_domains", map[string]any{"project": "web", "app": "api", "domains": []any{}, "approval_id": "a9"}, `"ok": true`, "/api/domains a9"},
		{"set_env", map[string]any{"project": "web", "app": "api", "replace": true, "approval_id": "a9"}, `"ok": true`, "/api/env a9"},
		{"set_env", map[string]any{"project": "web", "app": "api", "replace": true}, `"ok": true`, `{"env":{}}`},
	} {
		f := &fakeAPI{}
		deps := newTestDeps(f.server(t))
		text, isErr := mcpCall(t, deps, true, "", c.tool, c.args)
		if isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s = %q (error %v), want %q", c.tool, text, isErr, c.want)
		}
		if !f.called(c.call) {
			t.Errorf("%s sent %v, want %q", c.tool, f.calls, c.call)
		}
	}
}

func TestMCPCreateToolErrors(t *testing.T) {
	for _, c := range []struct {
		only, tool string
		args       map[string]any
		fail       bool
		want       string
	}{
		{"web", "create_project", map[string]any{"name": "x"}, false, "limited to project"},
		{"", "create_project", map[string]any{}, false, "required"},
		{"", "create_project", map[string]any{"name": "x"}, true, "nope"},
		{"", "deploy_app", map[string]any{"project": "web"}, false, `"app" is required`},
		{"", "deploy_app", map[string]any{"project": "web", "app": "x"}, false, `"image" is required`},
		{"", "deploy_app", map[string]any{"project": "nope", "app": "x", "image": "i"}, false, "nope"},
		{"", "create_sandbox", map[string]any{"project": "web"}, false, `"name" is required`},
		{"", "create_sandbox", map[string]any{"project": "web", "name": "b"}, true, "nope"},
		{"", "reset_sandbox", map[string]any{"project": "web"}, false, `"app" is required`},
		{"", "reset_sandbox", map[string]any{"project": "web", "app": "b"}, true, "nope"},
		{"", "scale_deployment", map[string]any{"project": "web", "app": "api"}, false, "at least one"},
		{"", "set_domains", map[string]any{"project": "web", "app": "api"}, false, `"domains" is required`},
		{"", "set_secret", map[string]any{"project": "nope", "name": "K", "value": "v"}, false, "nope"},
		{"", "set_secret", map[string]any{"project": "web", "value": "v"}, false, `"name" is required`},
		{"", "set_secret", map[string]any{"project": "web", "name": "K"}, false, `"value" is required`},
		{"", "set_secret", map[string]any{"project": "web", "name": "K", "value": "v"}, true, "nope"},
		{"", "set_env", map[string]any{"project": "web"}, false, `"app" is required`},
		{"", "set_env", map[string]any{"project": "web", "app": "api"}, false, "give env"},
		{"", "set_env", map[string]any{"project": "web", "app": "api", "env": map[string]any{"X": "1"}}, true, "nope"},
		{"", "set_env", map[string]any{"project": "web", "app": "api", "replace": true, "env": map[string]any{"X": 1}}, false, "must be a string"},
		{"", "set_env", map[string]any{"project": "web", "app": "api", "replace": true}, true, "nope"},
	} {
		f := &fakeAPI{fail: c.fail}
		deps := newTestDeps(f.server(t))
		text, isErr := mcpCall(t, deps, true, c.only, c.tool, c.args)
		if !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s %v = %q (error %v), want an error with %q", c.tool, c.args, text, isErr, c.want)
		}
	}
}

// A tool whose call can wait for a person has to take the answer, or the agent
// asks for ever.
func TestMCPToolsThatNeedApprovalTakeIt(t *testing.T) {
	for _, tool := range (&mcpTools{}).createTools() {
		props, _ := tool.InputSchema["properties"].(map[string]any)
		if _, takes := props["approval_id"]; !takes && strings.Contains(tool.Description, "person's approval") {
			t.Errorf("%s may need an approval and does not take approval_id", tool.Name)
		}
	}
}
