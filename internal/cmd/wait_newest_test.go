package cmd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The platform lists every version of an app, the oldest first. A name has to
// stand for the newest: waiting for an older one ends in "superseded" at once.
// Old staged and discarded versions never served, so they do not count.
func TestDeploymentIDOfTakesTheNewestVersion(t *testing.T) {
	const older, newer = "0196c3e2-7b1f-7d3a-9c1e-2f4a5b6c7d01", "0196c3e2-7b1f-7d3a-9c1e-2f4a5b6c7d02"
	answer := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(answer)
		_, _ = w.Write([]byte(`[
			{"id":"` + older + `","app_name":"web","created_at":"2026-12-26T12:01:11.750286+01:00"},
			{"id":"` + newer + `","app_name":"web","created_at":"2026-12-26T17:33:06.681658+01:00"},
			{"id":"old-staged","app_name":"web","status":"staged","created_at":"2026-12-26T17:40:00+01:00"},
			{"id":"old-discarded","app_name":"web","status":"discarded","created_at":"2026-12-26T17:50:00+01:00"},
			{"id":"dep-other","app_name":"api","created_at":"2026-12-26T18:00:00+01:00"}]`))
	}))
	defer srv.Close()
	deps := newTestDeps(srv)

	for in, want := range map[string]string{"web": newer, older: older, "nothing": "nothing"} {
		if got := deploymentIDOf(context.Background(), deps, "p1", in); got != want {
			t.Errorf("deploymentIDOf(%q) = %q, want %q", in, got, want)
		}
	}
	answer = http.StatusForbidden
	if got := deploymentIDOf(context.Background(), deps, "p1", "web"); got != "web" {
		t.Errorf("without a list the name has to stay, got %q", got)
	}
}
