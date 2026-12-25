package cmd

import (
	"strings"
	"testing"
)

// --json on network, secrets and sandbox.

var egressBody = map[string]any{"project": "app", "mode": "allow", "blocked_by_operator": false, "rules": []map[string]any{
	{"target": "api.openai.com", "port": 443, "addresses": []string{"104.18.1.1", "104.18.1.2"}},
	{"target": "pypi.org", "proto": "tcp", "port": 443, "addresses": []string{"151.101.0.223"}, "stale": true},
	{"target": "10.0.0.0/8"},
}}

var egressKeys = ks("project", "mode", "blocked_by_operator", "rules")

func networkCases() []jsonCase {
	const egress = projPath + "/egress"
	const rule = "api.openai.com:443"
	both := func(t *testing.T, a *appAPI) { a.on("GET "+egress, egressBody).on("PUT "+egress, egressBody) }
	f := map[string]any{"project": "app", "mode": "allow", "blocked_by_operator": false}
	return []jsonCase{
		{name: "network show", root: networkCmd, args: []string{"show", "--project", "app"}, setup: both, keys: egressKeys, fields: f},
		{name: "network set", root: networkCmd, args: []string{"set", "--project", "app", "--mode", "allow", "--rule", rule}, setup: both,
			keys: egressKeys, fields: f, changes: []string{"PUT " + egress}},
		{name: "network add", root: networkCmd, args: []string{"add", "--project", "app", "pypi.org:443"}, setup: both,
			keys: egressKeys, fields: f, changes: []string{"PUT " + egress}},
		{name: "network remove", root: networkCmd, args: []string{"remove", "--project", "app", rule}, setup: both,
			keys: egressKeys, fields: f, changes: []string{"PUT " + egress}},
	}
}

func TestNetworkJSON_RulesAreObjectsWithNullsAndEmptyArrays(t *testing.T) {
	api := newAppAPI(t).on("GET "+projPath+"/egress", egressBody)
	r := api.run(t, networkCmd, "", "show", "--project", "app", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	rules := jsonObject(t, r.stdout)["rules"].([]any)
	if len(rules) != 3 {
		t.Fatalf("rules = %v", rules)
	}
	for _, rl := range rules {
		hasKeys(t, rl.(map[string]any), "target", "proto", "port", "addresses", "stale")
	}
	hasFields(t, rules[0].(map[string]any), map[string]any{"target": "api.openai.com", "proto": nil, "port": 443.0,
		"addresses": []any{"104.18.1.1", "104.18.1.2"}, "stale": false})
	hasFields(t, rules[1].(map[string]any), map[string]any{"target": "pypi.org", "proto": "tcp", "port": 443.0, "stale": true})
	hasFields(t, rules[2].(map[string]any), map[string]any{"target": "10.0.0.0/8", "proto": nil, "port": nil, "addresses": []any{}, "stale": false})
}

func TestNetworkJSON_BlockedByTheOperatorAndNoRules(t *testing.T) {
	api := newAppAPI(t).on("GET "+projPath+"/egress", map[string]any{"project": "app", "mode": "off", "blocked_by_operator": true})
	r := api.run(t, networkCmd, "", "show", "--project", "app", "--json")
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, egressKeys...)
	hasFields(t, m, map[string]any{"blocked_by_operator": true, "mode": "off", "rules": []any{}})
}

func TestNetworkJSON_SaveReturnsWhatTheServerSaved(t *testing.T) {
	api := newAppAPI(t).on("GET "+projPath+"/egress", egressBody)
	api.on("PUT "+projPath+"/egress", map[string]any{"project": "app", "mode": "deny", "blocked_by_operator": false,
		"rules": []map[string]any{{"target": "pypi.org", "port": 443, "addresses": []string{"1.2.3.4"}}}})
	r := api.run(t, networkCmd, "", "set", "--project", "app", "--mode", "deny", "--rule", "pypi.org:443", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"mode": "deny"})
	mustContain(t, "request", api.body("PUT "+projPath+"/egress"), `"mode":"deny"`, "pypi.org")
}

// ── secrets ──────────────────────────────────────────────────────────────────

func secretCases() []jsonCase {
	return []jsonCase{
		{
			name: "secrets list", root: secretsCmd, args: []string{"list", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+projPath+"/secrets", []map[string]any{{"id": "sec-0190f0aa-1", "key": "DB_URL", "created_at": "2026-12-01T10:00:00Z"},
					{"id": "sec-0190f0aa-2", "key": "API_KEY"}})
			},
			array: true, items: 2, keys: ks("secret_id", "key", "created_at"),
			fields: map[string]any{"secret_id": "sec-0190f0aa-1", "key": "DB_URL", "created_at": "2026-12-01T10:00:00Z"},
		},
		{
			name: "secrets set", root: secretsCmd, args: []string{"set", "DB_URL", "--project", "app"}, stdin: "postgres://user:hunter2@db/app\n",
			setup:   func(t *testing.T, a *appAPI) { a.on("POST "+projPath+"/secrets", nil) },
			keys:    ks("key", "project", "set"),
			fields:  map[string]any{"key": "DB_URL", "project": "app", "set": true},
			changes: []string{"POST " + projPath + "/secrets"},
		},
		{
			name: "secrets delete", root: secretsCmd, args: []string{"delete", "DB_URL", "--project", "app", "--yes"},
			setup:   func(t *testing.T, a *appAPI) { a.on("DELETE "+projPath+"/secrets/DB_URL", nil) },
			keys:    ks("key", "project", "deleted", "trash_until"),
			fields:  map[string]any{"key": "DB_URL", "project": "app", "deleted": true},
			changes: []string{"DELETE " + projPath + "/secrets/DB_URL"},
		},
	}
}

func TestSecretsSetJSON_NoValueInStdoutOrStderr(t *testing.T) {
	c := caseNamed(t, secretCases(), "secrets set")
	api := c.prepare(t)
	r := api.run(t, c.root, c.stdin, append(append([]string{}, c.args...), "--json")...)
	if r.err != nil {
		t.Fatal(r.err)
	}
	mustNotContain(t, "stdout", r.stdout, "hunter2", "postgres://")
	mustNotContain(t, "stderr", r.stderr, "hunter2", "postgres://")
	// The API did get it.
	mustContain(t, "request", api.body("POST "+projPath+"/secrets"), "hunter2")
}

func TestSecretsSetJSON_AnEmptyValueSendsNothing(t *testing.T) {
	api := newAppAPI(t)
	r := api.run(t, secretsCmd, "", "set", "DB_URL", "--project", "app", "--json")
	if r.err == nil || r.stdout != "" {
		t.Errorf("err = %v, stdout = %q", r.err, r.stdout)
	}
	sameRequests(t, "changes", api.changes(), nil)
}

// ── sandbox ──────────────────────────────────────────────────────────────────

func sandboxCases() []jsonCase {
	const dev = projPath + "/deployments/dev"
	return []jsonCase{
		{
			name: "sandbox create", root: sandboxCmd, args: []string{"create", "dev", "--project", "app", "--secret", "API_KEY"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("POST "+projPath+"/deployments", map[string]any{"id": "dep-sb-1", "app_name": "dev", "status": "pending",
					"env": map[string]string{"API_KEY": "secret:API_KEY"}})
			},
			keys:    ks("name", "deployment_id", "project", "status"),
			fields:  map[string]any{"name": "dev", "deployment_id": "dep-sb-1", "project": "app", "status": "pending"},
			changes: []string{"POST " + projPath + "/deployments"},
		},
		{
			name: "sandbox list", root: sandboxCmd, args: []string{"list", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+projPath+"/deployments", []map[string]any{
					{"id": "dep-sb-1", "app_name": "dev", "kind": "sandbox", "status": "running", "cpu": 1, "memory_mb": 2048, "created_at": "2026-12-01T10:00:00Z"},
					{"id": "dep-web", "app_name": "web", "status": "running", "cpu": 1, "memory_mb": 256}})
			},
			array: true, items: 1, keys: ks("name", "deployment_id", "status", "cpu", "memory_mb", "created_at"),
			fields: map[string]any{"name": "dev", "deployment_id": "dep-sb-1", "status": "running", "cpu": 1.0, "memory_mb": 2048.0, "created_at": "2026-12-01T10:00:00Z"},
		},
		{
			name: "sandbox start", root: sandboxCmd, args: []string{"start", "dev", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("POST "+dev+"/start", map[string]any{"id": "dep-sb-2", "app_name": "dev", "status": "pending"})
			},
			keys:    ks("name", "project", "deployment_id", "status", "action"),
			fields:  map[string]any{"name": "dev", "project": "app", "deployment_id": "dep-sb-2", "status": "pending", "action": "start"},
			changes: []string{"POST " + dev + "/start"},
		},
		{
			name: "sandbox stop", root: sandboxCmd, args: []string{"stop", "dev", "--project", "app"},
			setup:   func(t *testing.T, a *appAPI) { a.on("POST "+dev+"/stop", nil) },
			keys:    ks("name", "project", "deployment_id", "status", "action"),
			fields:  map[string]any{"name": "dev", "project": "app", "deployment_id": nil, "status": nil, "action": "stop"},
			changes: []string{"POST " + dev + "/stop"},
		},
		{
			name: "sandbox delete", root: sandboxCmd, args: []string{"delete", "dev", "--project", "app", "--yes"},
			setup:   func(t *testing.T, a *appAPI) { a.on("DELETE "+dev, nil) },
			keys:    ks("name", "project", "deleted", "trash_until"),
			fields:  map[string]any{"name": "dev", "project": "app", "deleted": true},
			changes: []string{"DELETE " + dev},
		},
		{
			name: "sandbox reset", root: sandboxCmd, args: []string{"reset", "dev", "--project", "app", "--yes"},
			setup:   func(t *testing.T, a *appAPI) { a.on("POST "+dev+"/reset", nil) },
			keys:    ks("name", "project", "reset", "trash_until"),
			fields:  map[string]any{"name": "dev", "project": "app", "reset": true},
			changes: []string{"POST " + dev + "/reset"},
		},
	}
}

func TestSandboxCreateJSON_NoEnvironmentInTheResult(t *testing.T) {
	c := caseNamed(t, sandboxCases(), "sandbox create")
	api := c.prepare(t)
	r := api.run(t, c.root, "", append(append([]string{}, c.args...), "--json")...)
	if r.err != nil {
		t.Fatal(r.err)
	}
	mustNotContain(t, "stdout", r.stdout, "secret:API_KEY", `"env"`)
}

func TestSandboxStartJSON_AnAnswerWithoutIDAndStatusIsNull(t *testing.T) {
	api := newAppAPI(t).on("POST "+projPath+"/deployments/dev/start", map[string]any{})
	r := api.run(t, sandboxCmd, "", "start", "dev", "--project", "app", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"deployment_id": nil, "status": nil, "action": "start"})
	if strings.Contains(r.stdout, "requested") {
		t.Errorf("text in stdout: %q", r.stdout)
	}
}
