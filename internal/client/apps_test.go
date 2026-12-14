package client

import (
	"encoding/json"
	"testing"
)

func TestServingFieldTellsNullFromAbsent(t *testing.T) {
	for _, tc := range []struct {
		name, body  string
		wantPresent bool
		wantID      string
	}{
		{"an API that does not say", `{"id":"d1"}`, false, ""},
		{"nothing serves", `{"id":"d1","serving":null}`, true, ""},
		{"something serves", `{"id":"d1","serving":{"id":"d0","status":"running","live_revision_id":"r1"}}`, true, "d0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d DeploymentDetail
			if err := json.Unmarshal([]byte(tc.body), &d); err != nil {
				t.Fatal(err)
			}
			if d.Serving.Present != tc.wantPresent {
				t.Errorf("Present = %v, want %v", d.Serving.Present, tc.wantPresent)
			}
			got := ""
			if d.Serving.Deployment != nil {
				got = d.Serving.Deployment.ID
			}
			if got != tc.wantID || d.ID != "d1" {
				t.Errorf("serving id %q (want %q), id %q", got, tc.wantID, d.ID)
			}
		})
	}
}

func TestRevisionsKnowWhetherTheAPIReportsTheLiveRevision(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		known      bool
		live       bool
	}{
		{"an older API", `{"revisions":[{"id":"r1","current":true}],"total":1}`, false, false},
		{"live revision unknown", `{"revisions":[],"total":0,"live_revision_id":null,"live_revision_reason":"nothing serves"}`, true, false},
		{"live revision known", `{"revisions":[],"total":0,"live_revision_id":"r1"}`, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r DeploymentRevisions
			if err := json.Unmarshal([]byte(tc.body), &r); err != nil {
				t.Fatal(err)
			}
			if r.KnowsLiveRevision != tc.known || (r.LiveRevisionID != nil) != tc.live {
				t.Errorf("known = %v live = %v, want %v %v", r.KnowsLiveRevision, r.LiveRevisionID != nil, tc.known, tc.live)
			}
		})
	}
}

func TestGroupAppsKeepsTheServingRowAndFlagsWhatCameAfter(t *testing.T) {
	row := func(id, app, status string) AppSummary {
		return AppSummary{Deployment: Deployment{ID: id, AppName: app, Status: status}}
	}
	apps := groupApps([]AppSummary{
		row("w1", "web", "stopped"), row("w2", "web", "running"), row("w3", "web", "failed"), row("w4", "web", "staged"),
		row("j1", "jobs", "stopped"), row("j2", "jobs", "discarded"),
		row("o1", "only-staged", "staged"),
	})
	if len(apps) != 3 || apps[0].AppName != "jobs" || apps[1].AppName != "only-staged" || apps[2].AppName != "web" {
		t.Fatalf("apps = %+v", apps)
	}
	web := apps[2]
	if web.ID != "w2" || !web.IsServing || web.LatestAttempt == nil || web.LatestAttempt.ID != "w3" || web.Staged == nil || web.Staged.ID != "w4" || web.AttemptCount != 4 {
		t.Errorf("web = %+v", web)
	}
	// A discarded version is not an attempt: the stopped one stands for the app.
	if jobs := apps[0]; jobs.ID != "j1" || jobs.IsServing || jobs.LatestAttempt != nil {
		t.Errorf("jobs = %+v", jobs)
	}
	if apps[1].ID != "o1" {
		t.Errorf("an app with only a staged row shows it: %+v", apps[1])
	}
}
