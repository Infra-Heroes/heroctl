package cmd

import (
	"strings"
	"testing"
)

// --json on the deployment commands that change or show one app.

const (
	alertID1 = "alert-0190f0aa-1111-7000-8000-00000000abcd"
	alertID2 = "alert-0190f0aa-2222-7000-8000-00000000ef01"
	webPath  = projPath + "/deployments/web"
)

var alertKeys = ks("alert_id", "app_name", "metric", "unit", "threshold", "for_seconds", "enabled", "state", "breached_since", "channels")

func alertBodies() map[string]any {
	return map[string]any{"alerts": []map[string]any{
		{"id": alertID1, "metric": "memory_bytes", "unit": "bytes", "threshold": 419430400, "for_seconds": 300, "enabled": true, "state": "ok"},
		{"id": alertID2, "metric": "unavailable", "unit": "", "threshold": 0, "for_seconds": 0, "enabled": false, "state": "firing",
			"breached_since": "2026-12-01T10:00:00Z", "channels": []string{"ch-1"}},
	}}
}

var startedBody = map[string]any{"id": "dep-5", "project_id": "proj-1", "app_name": "web", "status": "pending", "hostname": "web.example",
	"env": map[string]string{"SECRET": "hunter2"}}

var scheduleBody = map[string]any{"enabled": true, "start_cron": "0 7 * * 1-5", "stop_cron": "0 20 * * 1-5", "timezone": "Europe/Berlin",
	"next_start_at": "2026-12-16T06:00:00Z", "next_stop_at": "2026-12-15T19:00:00Z"}

func deploymentCases() []jsonCase {
	return []jsonCase{
		{
			name: "deployments alerts list", root: deploymentsCmd, args: []string{"alerts", "list", "web", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) { a.on("GET "+webPath+"/alerts", alertBodies()) },
			array: true, items: 2, keys: alertKeys,
			fields: map[string]any{"alert_id": alertID1, "app_name": "web", "metric": "memory_bytes", "unit": "bytes", "threshold": 419430400.0,
				"for_seconds": 300.0, "enabled": true, "state": "ok", "breached_since": nil, "channels": nil},
		},
		{
			name: "deployments alerts set", root: deploymentsCmd,
			args: []string{"alerts", "set", "web", "--project", "app", "--metric", "memory_bytes", "--threshold", "400", "--for", "300"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("PUT "+webPath+"/alerts", alertBodies()["alerts"].([]map[string]any)[0])
			},
			keys: append(append([]string{}, alertKeys...), "project"),
			fields: map[string]any{"alert_id": alertID1, "app_name": "web", "project": "app", "metric": "memory_bytes", "threshold": 419430400.0,
				"channels": nil},
			changes: []string{"PUT " + webPath + "/alerts"},
		},
		{
			name: "deployments alerts delete", root: deploymentsCmd, args: []string{"alerts", "delete", "web", "0000abcd", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+webPath+"/alerts", alertBodies())
				a.on("DELETE "+webPath+"/alerts/"+alertID1, nil)
			},
			keys:    ks("alert_id", "app_name", "project", "deleted"),
			fields:  map[string]any{"alert_id": alertID1, "app_name": "web", "project": "app", "deleted": true},
			changes: []string{"DELETE " + webPath + "/alerts/" + alertID1},
		},
		{
			name: "deployments console-access on", root: deploymentsCmd, args: []string{"console-access", "web", "on", "--project", "app"},
			setup:   func(t *testing.T, a *appAPI) { a.on("PATCH "+webPath+"/exec", map[string]any{}) },
			keys:    ks("app_name", "project", "exec_enabled"),
			fields:  map[string]any{"app_name": "web", "project": "app", "exec_enabled": true},
			changes: []string{"PATCH " + webPath + "/exec"},
		},
		{
			name: "deployments console-access off", root: deploymentsCmd, args: []string{"console-access", "web", "off", "--project", "app"},
			setup:   func(t *testing.T, a *appAPI) { a.on("PATCH "+webPath+"/exec", map[string]any{}) },
			keys:    ks("app_name", "project", "exec_enabled"),
			fields:  map[string]any{"app_name": "web", "project": "app", "exec_enabled": false},
			changes: []string{"PATCH " + webPath + "/exec"},
		},
		{
			name: "deployments delete", root: deploymentsCmd, args: []string{"delete", "web", "--project", "app", "--yes"},
			setup:   func(t *testing.T, a *appAPI) { a.on("DELETE "+webPath, nil) },
			keys:    ks("app_name", "project", "deleted", "trash_until"),
			fields:  map[string]any{"app_name": "web", "project": "app", "deleted": true},
			changes: []string{"DELETE " + webPath},
		},
		{
			name: "deployments promote", root: deploymentsCmd, args: []string{"promote", "web", "--project", "app"},
			setup:   func(t *testing.T, a *appAPI) { a.on("POST "+webPath+"/promote", nil) },
			keys:    ks("app_name", "project", "action"),
			fields:  map[string]any{"app_name": "web", "project": "app", "action": "promote"},
			changes: []string{"POST " + webPath + "/promote"},
		},
		{
			name: "deployments discard", root: deploymentsCmd, args: []string{"discard", "web", "--project", "app"},
			setup:   func(t *testing.T, a *appAPI) { a.on("POST "+webPath+"/discard", nil) },
			keys:    ks("app_name", "project", "action"),
			fields:  map[string]any{"app_name": "web", "project": "app", "action": "discard"},
			changes: []string{"POST " + webPath + "/discard"},
		},
		{
			name: "deployments env list", root: deploymentsCmd, args: []string{"env", "list", "web", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+webPath, map[string]any{"id": "dep-1", "app_name": "web", "env": map[string]string{"B": "2", "A": "secret:A_KEY", "C": "***"}})
			},
			array: true, items: 3, keys: ks("key", "value"), fields: map[string]any{"key": "A", "value": "secret:A_KEY"},
		},
		{
			name: "deployments env set", root: deploymentsCmd, args: []string{"env", "set", "web", "B=hunter2", "A=x", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+webPath, map[string]any{"id": "dep-1", "app_name": "web", "env": map[string]string{"A": "1", "OLD": "keep-me-private"}})
				a.on("POST "+webPath+"/env", nil)
			},
			keys: ks("app_name", "project", "changed_keys", "variable_count", "redeploying"),
			fields: map[string]any{"app_name": "web", "project": "app", "changed_keys": []any{"A", "B"}, "variable_count": 3.0,
				"redeploying": true},
			changes: []string{"POST " + webPath + "/env"},
		},
		{
			name: "deployments env unset", root: deploymentsCmd, args: []string{"env", "unset", "web", "OLD", "A", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+webPath, map[string]any{"id": "dep-1", "app_name": "web", "env": map[string]string{"A": "1", "OLD": "keep-me-private", "B": "2"}})
				a.on("POST "+webPath+"/env", nil)
			},
			keys: ks("app_name", "project", "changed_keys", "variable_count", "redeploying"),
			fields: map[string]any{"app_name": "web", "project": "app", "changed_keys": []any{"A", "OLD"}, "variable_count": 1.0,
				"redeploying": true},
			changes: []string{"POST " + webPath + "/env"},
		},
		{
			name: "deployments events", root: deploymentsCmd, args: []string{"events", "web", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+webPath+"/events", map[string]any{"total": 3, "events": []map[string]any{
					{"id": "ev-2", "action": "resize", "outcome": "ok", "detail": "1 to 2 vCPU", "vcpu": 2, "memory_mb": 512,
						"actor": "user-1", "actor_email": "anna@example.com", "created_at": "2026-12-14T10:00:00Z"},
					{"id": "ev-1", "action": "restart", "outcome": "ok", "created_at": "2026-12-14T09:00:00Z"},
				}})
			},
			keys:   ks("total", "events"),
			fields: map[string]any{"total": 3.0},
		},
		{
			name: "deployments metrics", root: deploymentsCmd, args: []string{"metrics", "web", "--project", "app", "--range", "1h"},
			setup:  func(t *testing.T, a *appAPI) { a.on("GET "+webPath+"/metrics", metricsBody()) },
			keys:   ks("app_name", "project", "range", "step_seconds", "allocations", "series"),
			fields: map[string]any{"app_name": "web", "project": "app", "range": "1h", "step_seconds": 60.0, "allocations": 2.0},
		},
		{
			name: "deployments restart", root: deploymentsCmd, args: []string{"restart", "web", "--project", "app"},
			setup:   func(t *testing.T, a *appAPI) { a.on("POST "+webPath+"/restart", startedBody) },
			keys:    ks("deployment_id", "app_name", "project", "status", "url"),
			fields:  map[string]any{"deployment_id": "dep-5", "app_name": "web", "project": "app", "status": "pending", "url": "https://web.example"},
			changes: []string{"POST " + webPath + "/restart"},
		},
		{
			name: "deployments schedule", root: deploymentsCmd, args: []string{"schedule", "web", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) { a.on("GET "+webPath+"/schedule", scheduleBody) },
			keys:  scheduleKeys,
			fields: map[string]any{"app_name": "web", "project": "app", "enabled": true, "start_cron": "0 7 * * 1-5", "stop_cron": "0 20 * * 1-5",
				"timezone": "Europe/Berlin", "next_start_at": "2026-12-16T06:00:00Z", "next_stop_at": "2026-12-15T19:00:00Z", "removed": false},
		},
		{
			name: "deployments schedule set", root: deploymentsCmd, args: []string{"schedule", "web", "--project", "app", "--stop", "0 22 * * *"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+webPath+"/schedule", scheduleBody)
				a.on("PUT "+webPath+"/schedule", scheduleBody)
			},
			keys:    scheduleKeys,
			fields:  map[string]any{"app_name": "web", "project": "app", "enabled": true, "removed": false},
			changes: []string{"PUT " + webPath + "/schedule"},
		},
		{
			name: "deployments schedule remove", root: deploymentsCmd, args: []string{"schedule", "web", "--project", "app", "--remove"},
			setup: func(t *testing.T, a *appAPI) { a.on("DELETE "+webPath+"/schedule", nil) },
			keys:  scheduleKeys,
			fields: map[string]any{"app_name": "web", "project": "app", "enabled": false, "start_cron": nil, "stop_cron": nil, "timezone": nil,
				"next_start_at": nil, "next_stop_at": nil, "removed": true},
			changes: []string{"DELETE " + webPath + "/schedule"},
		},
		{
			name: "deployments staged", root: deploymentsCmd, args: []string{"staged", "web", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+webPath+"/staged", map[string]any{"id": "dep-staged-1", "image": "web:2", "live_image": "web:1",
					"next_url": "https://web--next.heroapp.run", "since": "2026-11-18T10:00:00Z"})
			},
			keys: ks("deployment_id", "app_name", "project", "image", "live_image", "next_url", "since"),
			fields: map[string]any{"deployment_id": "dep-staged-1", "app_name": "web", "project": "app", "image": "web:2", "live_image": "web:1",
				"next_url": "https://web--next.heroapp.run", "since": "2026-11-18T10:00:00Z"},
		},
		{
			name: "deployments start", root: deploymentsCmd, args: []string{"start", "web", "--project", "app"},
			setup:   func(t *testing.T, a *appAPI) { a.on("POST "+webPath+"/start", startedBody) },
			keys:    ks("deployment_id", "app_name", "project", "status", "url"),
			fields:  map[string]any{"deployment_id": "dep-5", "app_name": "web", "project": "app", "status": "pending", "url": "https://web.example"},
			changes: []string{"POST " + webPath + "/start"},
		},
		{
			name: "deployments stop", root: deploymentsCmd, args: []string{"stop", "web", "--project", "app"},
			setup:   func(t *testing.T, a *appAPI) { a.on("POST "+webPath+"/stop", nil) },
			keys:    ks("app_name", "project", "action"),
			fields:  map[string]any{"app_name": "web", "project": "app", "action": "stop"},
			changes: []string{"POST " + webPath + "/stop"},
		},
		{
			name: "deployments update", root: deploymentsCmd, args: []string{"update", "web", "--project", "app", "--cpu", "2", "--memory", "512"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("POST "+webPath+"/resources", map[string]any{"id": "dep-5", "app_name": "web", "status": "running", "cpu": 2, "memory_mb": 512,
					"hostname": "web.example", "env": map[string]string{"SECRET": "hunter2"}})
			},
			keys: ks("deployment_id", "app_name", "project", "status", "cpu", "memory_mb", "url"),
			fields: map[string]any{"deployment_id": "dep-5", "app_name": "web", "project": "app", "status": "running", "cpu": 2.0, "memory_mb": 512.0,
				"url": "https://web.example"},
			changes: []string{"POST " + webPath + "/resources"},
		},
	}
}

var scheduleKeys = ks("app_name", "project", "enabled", "start_cron", "stop_cron", "timezone", "next_start_at", "next_stop_at", "removed")

func metricsBody() map[string]any {
	return map[string]any{"allocations": 2, "range": "1h", "step_seconds": 60, "series": []map[string]any{
		{"name": "cpu", "unit": "percent", "points": []map[string]any{{"T": 1700000000, "V": 10}, {"T": 1700000060, "V": 30}}},
		{"name": "memory", "unit": "bytes", "points": []map[string]any{}},
	}}
}

func TestDeploymentsJSON_EverySecretStaysOutOfTheResults(t *testing.T) {
	for _, c := range deploymentCases() {
		if c.name == "deployments env list" {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			api := c.prepare(t)
			r := api.run(t, c.root, c.stdin, append(append([]string{}, c.args...), "--json")...)
			if r.err != nil {
				t.Fatal(r.err, r.stderr)
			}
			mustNotContain(t, "stdout", r.stdout, "hunter2", "keep-me-private", `"env"`)
		})
	}
}

func TestAlertsListJSON_ChannelsAndBreach(t *testing.T) {
	api := newAppAPI(t).on("GET "+webPath+"/alerts", alertBodies())
	r := api.run(t, deploymentsCmd, "", "alerts", "list", "web", "--project", "app", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	items := jsonArray(t, r.stdout)
	hasFields(t, items[1].(map[string]any), map[string]any{"alert_id": alertID2, "unit": nil, "enabled": false, "state": "firing",
		"breached_since": "2026-12-01T10:00:00Z", "channels": []any{"ch-1"}, "threshold": 0.0})

	// An alert that goes by email only has an empty list: not the same as all channels.
	api.on("GET "+webPath+"/alerts", map[string]any{"alerts": []map[string]any{{"id": alertID1, "metric": "cpu_percent", "channels": []string{}}}})
	r = api.run(t, deploymentsCmd, "", "alerts", "list", "web", "--project", "app", "--json")
	hasFields(t, jsonArray(t, r.stdout)[0].(map[string]any), map[string]any{"channels": []any{}})
}

func TestEnvListJSON_ValuesAsTheAPIReturnsThemSortedByKey(t *testing.T) {
	api := newAppAPI(t).on("GET "+webPath, map[string]any{"id": "dep-1", "app_name": "web",
		"env": map[string]string{"B": "2", "A": "secret:A_KEY", "C": "***"}})
	r := api.run(t, deploymentsCmd, "", "env", "list", "web", "--project", "app", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	items := jsonArray(t, r.stdout)
	var got []string
	for _, it := range items {
		m := it.(map[string]any)
		hasKeys(t, m, "key", "value")
		got = append(got, m["key"].(string)+"="+m["value"].(string))
	}
	if strings.Join(got, ",") != "A=secret:A_KEY,B=2,C=***" {
		t.Errorf("items = %v", got)
	}
}

func TestEnvSetJSON_NoValueAnywhereAndTheWholeEnvironmentIsSent(t *testing.T) {
	c := caseNamed(t, deploymentCases(), "deployments env set")
	api := c.prepare(t)
	r := api.run(t, c.root, "", append(append([]string{}, c.args...), "--json")...)
	if r.err != nil {
		t.Fatal(r.err)
	}
	mustNotContain(t, "stdout", r.stdout, "hunter2", "keep-me-private", `"x"`)
	mustNotContain(t, "stderr", r.stderr, "hunter2", "keep-me-private")
	// The API got what the text mode sends: the old variables with the new ones.
	mustContain(t, "request", api.body("POST "+webPath+"/env"), "hunter2", "keep-me-private")
}

func TestEventsJSON_NullsWhereTheAPIOmitsAndNewestFirst(t *testing.T) {
	c := caseNamed(t, deploymentCases(), "deployments events")
	api := c.prepare(t)
	r := api.run(t, c.root, "", append(append([]string{}, c.args...), "--json")...)
	m := jsonObject(t, r.stdout)
	evs := m["events"].([]any)
	if len(evs) != 2 {
		t.Fatalf("events = %v", evs)
	}
	eventKeys := ks("event_id", "action", "outcome", "detail", "vcpu", "memory_mb", "actor", "actor_email", "created_at")
	hasKeys(t, evs[0].(map[string]any), eventKeys...)
	hasKeys(t, evs[1].(map[string]any), eventKeys...)
	hasFields(t, evs[0].(map[string]any), map[string]any{"event_id": "ev-2", "action": "resize", "outcome": "ok", "detail": "1 to 2 vCPU",
		"vcpu": 2.0, "memory_mb": 512.0, "actor": "user-1", "actor_email": "anna@example.com", "created_at": "2026-12-14T10:00:00Z"})
	hasFields(t, evs[1].(map[string]any), map[string]any{"event_id": "ev-1", "detail": nil, "vcpu": nil, "memory_mb": nil,
		"actor": nil, "actor_email": nil})

	// No events: total and an empty array.
	api.on("GET "+webPath+"/events", map[string]any{"total": 0, "events": []any{}})
	r = api.run(t, c.root, "", "events", "web", "--project", "app", "--json")
	m = jsonObject(t, r.stdout)
	hasFields(t, m, map[string]any{"total": 0.0, "events": []any{}})
	// Also when the API sends none at all.
	api.on("GET "+webPath+"/events", map[string]any{"total": 0})
	r = api.run(t, c.root, "", "events", "web", "--project", "app", "--json")
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"events": []any{}})
}

func TestMetricsJSON_StatsAsTheTextComputesThemAndNullWithoutPoints(t *testing.T) {
	c := caseNamed(t, deploymentCases(), "deployments metrics")
	api := c.prepare(t)
	r := api.run(t, c.root, "", append(append([]string{}, c.args...), "--json")...)
	if r.err != nil {
		t.Fatal(r.err)
	}
	series := jsonObject(t, r.stdout)["series"].([]any)
	if len(series) != 2 {
		t.Fatalf("series = %v", series)
	}
	seriesKeys := ks("name", "unit", "now", "average", "max", "points")
	cpu, mem := series[0].(map[string]any), series[1].(map[string]any)
	hasKeys(t, cpu, seriesKeys...)
	hasKeys(t, mem, seriesKeys...)
	hasFields(t, cpu, map[string]any{"name": "cpu", "unit": "percent", "now": 30.0, "average": 20.0, "max": 30.0})
	pts := cpu["points"].([]any)
	if len(pts) != 2 {
		t.Fatalf("points = %v", pts)
	}
	hasKeys(t, pts[0].(map[string]any), "time", "value")
	hasFields(t, pts[0].(map[string]any), map[string]any{"time": "2023-11-14T22:13:20Z", "value": 10.0})
	hasFields(t, pts[1].(map[string]any), map[string]any{"time": "2023-11-14T22:14:20Z", "value": 30.0})
	hasFields(t, mem, map[string]any{"name": "memory", "now": nil, "average": nil, "max": nil, "points": []any{}})

	// No series at all: an empty array.
	api.on("GET "+webPath+"/metrics", map[string]any{"allocations": 0, "range": "1h", "step_seconds": 60})
	r = api.run(t, c.root, "", "metrics", "web", "--project", "app", "--json")
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"series": []any{}, "allocations": 0.0})
}

func TestScheduleJSON_NoScheduleIsNullCrons(t *testing.T) {
	api := newAppAPI(t).on("GET "+webPath+"/schedule", map[string]any{"enabled": false})
	r := api.run(t, deploymentsCmd, "", "schedule", "web", "--project", "app", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, scheduleKeys...)
	hasFields(t, m, map[string]any{"enabled": false, "start_cron": nil, "stop_cron": nil, "timezone": nil, "next_start_at": nil,
		"next_stop_at": nil, "removed": false})
	sameRequests(t, "changes", api.changes(), nil)
}

func TestStagedJSON_NothingStagedKeepsTodaysErrorAndPrintsNothing(t *testing.T) {
	api := newAppAPI(t)
	api.routes["GET "+webPath+"/staged"] = appRoute{status: 404, body: map[string]any{"error": "no staged version is waiting"}}
	r := api.run(t, deploymentsCmd, "", "staged", "web", "--project", "app", "--json")
	if r.err == nil || !strings.Contains(r.err.Error(), "staged version of web") {
		t.Fatalf("err = %v", r.err)
	}
	if r.stdout != "" {
		t.Errorf("stdout = %q", r.stdout)
	}
}

func TestDeploymentsJSON_UpdateWithoutAnythingToChangeSendsNothing(t *testing.T) {
	api := newAppAPI(t)
	r := api.run(t, deploymentsCmd, "", "update", "web", "--project", "app", "--json")
	if r.err == nil || r.stdout != "" {
		t.Errorf("err = %v, stdout = %q", r.err, r.stdout)
	}
	if len(api.all()) != 0 {
		t.Errorf("requests = %v", api.all())
	}
}
