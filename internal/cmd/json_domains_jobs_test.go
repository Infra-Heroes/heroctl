package cmd

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// --json on domains and jobs.

var challengeBody = map[string]any{"domain": "www.example.org", "record_type": "TXT", "record_name": "_hero-challenge.www.example.org",
	"record_value": "hero-verification=abc123", "verified": false}

// resolvesTo replaces the DNS lookup for the length of the test.
func resolvesTo(t *testing.T, target string, err error) {
	t.Helper()
	old := lookupCNAME
	lookupCNAME = func(context.Context, string) (string, error) { return target, err }
	t.Cleanup(func() { lookupCNAME = old })
}

var challengeKeys = ks("domain", "project", "record_type", "record_name", "record_value", "verified", "cname_target")

func domainCases() []jsonCase {
	return []jsonCase{
		{
			name: "domains list", root: domainsCmd, args: []string{"list", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+projPath+"/deployments", []map[string]any{{"id": "dep-1", "app_name": "web", "hostname": "web.heroapp.run",
					"created_at": "2026-12-01T10:00:00Z", "labels": map[string]string{"hero-custom-domains": "www.example.org"}}})
			},
			array: true, items: 2, keys: ks("domain", "app_name", "kind", "url"),
			fields: map[string]any{"domain": "web.heroapp.run", "app_name": "web", "kind": "platform", "url": "https://web.heroapp.run"},
		},
		{
			name: "domains challenge", root: domainsCmd, args: []string{"challenge", "www.example.org", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) { a.on("GET "+projPath+"/domains/challenge", challengeBody) },
			keys:  challengeKeys,
			fields: map[string]any{"domain": "www.example.org", "project": "app", "record_type": "TXT", "record_name": "_hero-challenge.www.example.org",
				"record_value": "hero-verification=abc123", "verified": false, "cname_target": "ingress.infra-heroes.de."},
		},
		{
			name: "domains verify", root: domainsCmd, args: []string{"verify", "www.example.org", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("POST "+projPath+"/domains/verify", challengeBody)
				resolvesTo(t, IngressHost, nil)
			},
			keys: append(append([]string{}, challengeKeys...), "cname"),
			fields: map[string]any{"domain": "www.example.org", "project": "app", "verified": false, "cname_target": "ingress.infra-heroes.de.",
				"cname": map[string]any{"state": "ok", "target": "ingress.infra-heroes.de.", "error": nil}},
			changes: []string{"POST " + projPath + "/domains/verify"},
		},
	}
}

func TestDomainsVerifyJSON_TheFiveStatesOfTheCNAMECheck(t *testing.T) {
	for _, tc := range []struct {
		name, domain, target string
		err                  error
		want                 map[string]any
	}{
		{"ok", "www.example.org", IngressHost, nil, map[string]any{"state": "ok", "target": IngressHost, "error": nil}},
		{"ok in capitals", "www.example.org", "INGRESS.Infra-Heroes.de.", nil, map[string]any{"state": "ok", "target": "INGRESS.Infra-Heroes.de.", "error": nil}},
		{"missing dot", "www.example.org", "ingress.infra-heroes.de.example.org.", nil,
			map[string]any{"state": "missing_dot", "target": "ingress.infra-heroes.de.example.org.", "error": nil}},
		{"wrong target", "www.example.org", "lb.other.example.", nil, map[string]any{"state": "wrong_target", "target": "lb.other.example.", "error": nil}},
		{"unresolved", "www.example.org", "", errors.New("no such host"), map[string]any{"state": "unresolved", "target": nil, "error": "no such host"}},
		{"apex", "example.org", "", nil, map[string]any{"state": "apex", "target": nil, "error": nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newAppAPI(t).on("POST "+projPath+"/domains/verify", map[string]any{"domain": tc.domain, "verified": true})
			resolvesTo(t, tc.target, tc.err)
			r := api.run(t, domainsCmd, "", "verify", tc.domain, "--project", "app", "--json")
			if r.err != nil {
				t.Fatal(r.err)
			}
			m := jsonObject(t, r.stdout)
			hasKeys(t, m, append(append([]string{}, challengeKeys...), "cname")...)
			// A verified domain has no record to add.
			hasFields(t, m, map[string]any{"verified": true, "record_type": nil, "record_name": nil, "record_value": nil, "cname_target": IngressHost})
			cname := m["cname"].(map[string]any)
			hasKeys(t, cname, "state", "target", "error")
			hasFields(t, cname, tc.want)
		})
	}
}

func TestDomainsChallengeJSON_DoesNotLookAtDNS(t *testing.T) {
	api := newAppAPI(t).on("GET "+projPath+"/domains/challenge", challengeBody)
	old := lookupCNAME
	lookupCNAME = func(context.Context, string) (string, error) {
		t.Error("domains challenge looked up DNS")
		return "", nil
	}
	t.Cleanup(func() { lookupCNAME = old })
	if r := api.run(t, domainsCmd, "", "challenge", "www.example.org", "--project", "app", "--json"); r.err != nil {
		t.Fatal(r.err)
	}
}

// ── jobs ─────────────────────────────────────────────────────────────────────

var jobDeployments = []map[string]any{
	{"id": "dep-web", "app_name": "web", "status": "running", "created_at": "2026-12-01T10:00:00Z"},
	{"id": "dep-job-old", "app_name": "web-cleanup", "status": "stopped", "created_at": "2026-12-01T10:00:00Z",
		"labels": map[string]string{"hero-job-for": "web", "hero-job-name": "cleanup", "hero-job-schedule": "0 3 * * *"}},
	{"id": "dep-job", "app_name": "web-cleanup", "status": "running", "created_at": "2026-12-02T10:00:00Z",
		"labels": map[string]string{"hero-job-for": "web", "hero-job-name": "cleanup", "hero-job-schedule": "0 3 * * *",
			"hero-job-timezone": "Europe/Berlin", "hero-job-timeout": "10m"}},
	{"id": "dep-job2", "app_name": "report", "status": "running", "created_at": "2026-12-02T10:00:00Z",
		"labels": map[string]string{"hero-job-schedule": "*/5 * * * *"}},
}

var runsBody = map[string]any{"runs": []map[string]any{
	{"run": "run-2", "started": "2026-12-14T10:00:00Z", "ended": "2026-12-14T10:00:05Z", "seconds": 5, "exit_code": 0},
	{"run": "run-1", "started": "2026-12-14T09:00:00Z"},
}}

func jobCases() []jsonCase {
	const job = projPath + "/deployments/web-cleanup"
	return []jsonCase{
		{
			name: "jobs list", root: jobsCmd, args: []string{"list", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) { a.on("GET "+projPath+"/deployments", jobDeployments) },
			array: true, items: 2, keys: ks("app_name", "job_name", "for_app", "schedule", "timezone", "timeout", "status"),
			fields: map[string]any{"app_name": "report", "job_name": nil, "for_app": nil, "schedule": "*/5 * * * *", "timezone": "UTC",
				"timeout": nil, "status": "running"},
		},
		{
			name: "jobs run", root: jobsCmd, args: []string{"run", "web-cleanup", "--project", "app"},
			setup:   func(t *testing.T, a *appAPI) { a.on("POST "+job+"/run", nil) },
			keys:    ks("app_name", "project", "started", "logs_command"),
			fields:  map[string]any{"app_name": "web-cleanup", "project": "app", "started": true, "logs_command": "heroctl logs web-cleanup --project app --since 5m"},
			changes: []string{"POST " + job + "/run"},
		},
		{
			name: "jobs runs", root: jobsCmd, args: []string{"runs", "web-cleanup", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) { a.on("GET "+job+"/runs", runsBody) },
			array: true, items: 2, keys: ks("run_id", "started_at", "ended_at", "seconds", "exit_code"),
			fields: map[string]any{"run_id": "run-2", "started_at": "2026-12-14T10:00:00Z", "ended_at": "2026-12-14T10:00:05Z", "seconds": 5.0, "exit_code": 0.0},
		},
	}
}

func TestJobsListJSON_ConfiguredJobsAndNewestDeploymentPerJob(t *testing.T) {
	c := caseNamed(t, jobCases(), "jobs list")
	api := c.prepare(t)
	r := api.run(t, c.root, "", "list", "--project", "app", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	items := jsonArray(t, r.stdout)
	hasFields(t, items[1].(map[string]any), map[string]any{"app_name": "web-cleanup", "job_name": "cleanup", "for_app": "web",
		"schedule": "0 3 * * *", "timezone": "Europe/Berlin", "timeout": "10m", "status": "running"})
}

func TestJobsRunsJSON_RunningRunHasNulls(t *testing.T) {
	c := caseNamed(t, jobCases(), "jobs runs")
	api := c.prepare(t)
	r := api.run(t, c.root, "", "runs", "web-cleanup", "--project", "app", "--json")
	items := jsonArray(t, r.stdout)
	hasKeys(t, items[1].(map[string]any), "run_id", "started_at", "ended_at", "seconds", "exit_code")
	hasFields(t, items[1].(map[string]any), map[string]any{"run_id": "run-1", "started_at": "2026-12-14T09:00:00Z", "ended_at": nil, "seconds": nil, "exit_code": nil})
}

func TestJobsRunJSON_HasNoRunID(t *testing.T) {
	c := caseNamed(t, jobCases(), "jobs run")
	api := c.prepare(t)
	r := api.run(t, c.root, "", "run", "web-cleanup", "--project", "app", "--json")
	mustNotContain(t, "stdout", r.stdout, "run_id")
	mustNotContain(t, "stdout", r.stdout, strings.ToLower("Run of"))
}
