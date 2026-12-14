package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func revs() []client.DeploymentRevision {
	return []client.DeploymentRevision{
		// Time-ordered ids: the start is the same, the end differs.
		{ID: "01a1d9e6-aaaa-7000-8000-00000000a1b2", Image: "api.example/org/proj:3", CPU: 1, MemoryMB: 256, Replicas: 1, Current: true},
		{ID: "01a1d9e6-bbbb-7000-8000-00000000c3d4", Image: "api.example/org/proj:2", CPU: 1, MemoryMB: 256, Replicas: 1},
		{ID: "01a1d9e6-cccc-7000-8000-00000000e5d4", Image: "api.example/org/proj:1", CPU: 2, MemoryMB: 512, Replicas: 2},
	}
}

func TestPickRevision(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		revs       []client.DeploymentRevision
		wantID     string
		wantErr    string
	}{
		{"no name is not picked here: the API chooses (defaultRevision)", "", revs(), "", "no revision given"},
		{"unique end", "a1b2", revs(), "01a1d9e6-aaaa-7000-8000-00000000a1b2", ""},
		{"the eight characters the list shows", "0000a1b2", revs(), "01a1d9e6-aaaa-7000-8000-00000000a1b2", ""},
		{"end is case-insensitive", "A1B2", revs(), "01a1d9e6-aaaa-7000-8000-00000000a1b2", ""},
		{"the whole id", "01a1d9e6-bbbb-7000-8000-00000000c3d4", revs(), "01a1d9e6-bbbb-7000-8000-00000000c3d4", ""},
		{"longer end separates two that share a tail", "c3d4", revs(), "01a1d9e6-bbbb-7000-8000-00000000c3d4", ""},
		{"the start is the same for all, so it is not a name", "01a1", revs(), "", "no revision ends with"},
		{"ambiguous end", "beef", []client.DeploymentRevision{
			{ID: "01a1d9e6-aaaa-7000-8000-00000000beef"},
			{ID: "01a1d9e6-bbbb-7000-8000-00000001beef"},
			{ID: "01a1d9e6-cccc-7000-8000-00000000a1b2"},
		}, "", "2 revisions end with"},
		{"an end shared with nothing is unknown", "0000", revs(), "", "no revision ends with"},
		{"unknown end", "zzzz", revs(), "", "no revision ends with"},
		{"too short", "d4", revs(), "", "too short"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := pickRevision(tc.revs, tc.want)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != tc.wantID {
				t.Errorf("picked %s, want %s", got.ID, tc.wantID)
			}
		})
	}
}

func TestShortImageAndID(t *testing.T) {
	if got := shortImage("api.infra-heroes.de/org/proj:42"); got != "proj:42" {
		t.Errorf("shortImage = %q", got)
	}
	if got := shortImage("nginx:1.31"); got != "nginx:1.31" {
		t.Errorf("an image without a registry must stay whole, got %q", got)
	}
	if got := shortID("01a1d9e6-aaaa-7000-8000-00000000a1b2"); got != "0000a1b2" {
		t.Errorf("shortID = %q", got)
	}
	if got := shortID("abc"); got != "abc" {
		t.Errorf("a short id must stay whole, got %q", got)
	}
}

type revisionServer struct {
	calls    []string
	revs     []client.DeploymentRevision
	rollback int // status to answer the rollback with; 0 means 200
	// extra is merged into the revisions answer: the live-revision fields of a
	// current API. Nil is an API that predates them.
	extra map[string]any
	// result is merged into the rollback answer; nil is the old four fields.
	result map[string]any
	// readiness is what the status by deployment ID answers, one entry per
	// request, the last one from then on. Nil is an API without that route.
	readiness []map[string]any
	reads     int
}

func newRevisionServer(t *testing.T, s *revisionServer) *httptest.Server {
	t.Helper()
	if s.revs == nil {
		s.revs = revs()
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		s.calls = append(s.calls, key)
		switch {
		case key == "GET /api/v1/projects":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "proj-1", "name": "app"}})
		case key == "GET /api/v1/projects/proj-1/deployments/web/revisions":
			body := map[string]any{"revisions": s.revs, "total": len(s.revs)}
			for k, v := range s.extra {
				body[k] = v
			}
			_ = json.NewEncoder(w).Encode(body)
		case strings.HasPrefix(r.URL.Path, "/api/v1/projects/proj-1/deployment-status/"):
			if len(s.readiness) == 0 {
				http.Error(w, "404 page not found", http.StatusNotFound)
				return
			}
			i := s.reads
			if i >= len(s.readiness) {
				i = len(s.readiness) - 1
			}
			s.reads++
			_ = json.NewEncoder(w).Encode(s.readiness[i])
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/rollback"):
			if s.rollback != 0 {
				w.WriteHeader(s.rollback)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "insufficient balance"})
				return
			}
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/projects/proj-1/deployments/web/revisions/"), "/rollback")
			body := map[string]any{"app_name": "web", "image": "api.example/org/proj:2", "status": "pending", "rolled_to": id}
			for k, v := range s.result {
				body[k] = v
			}
			_ = json.NewEncoder(w).Encode(body)
		default:
			http.NotFound(w, r)
		}
	}))
}

func runRevisions(t *testing.T, srv *httptest.Server, stdin string, args ...string) error {
	t.Helper()
	_, err := runRevisionsStderr(t, srv, stdin, args...)
	return err
}

// runRevisionsStderr is runRevisions that also returns what the command wrote to
// its stderr (the prompt and "Aborted." go there).
func runRevisionsStderr(t *testing.T, srv *httptest.Server, stdin string, args ...string) (string, error) {
	t.Helper()
	deps := newTestDeps(srv)
	cmd := deploymentsRollbackCmd(deps)
	if len(args) > 0 && args[0] == "revisions" {
		cmd = deploymentsRevisionsCmd(deps)
		args = args[1:]
	}
	cmd.SetArgs(args)
	cmd.SetIn(strings.NewReader(stdin))
	var stderr syncBuffer
	cmd.SetErr(&stderr)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	err := cmd.Execute()
	return stderr.String(), err
}

func rolledBack(calls []string) []string {
	var out []string
	for _, c := range calls {
		if strings.HasSuffix(c, "/rollback") {
			out = append(out, c)
		}
	}
	return out
}

func TestRevisionsList(t *testing.T) {
	s := &revisionServer{}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	if err := runRevisions(t, srv, "", "revisions", "web", "--project", "app"); err != nil {
		t.Fatal(err)
	}
	if len(rolledBack(s.calls)) != 0 {
		t.Error("listing must not roll anything back")
	}
}

func TestRevisionsList_NoRevisions(t *testing.T) {
	s := &revisionServer{revs: []client.DeploymentRevision{}}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	if err := runRevisions(t, srv, "", "revisions", "web", "--project", "app"); err != nil {
		t.Fatalf("an empty history is not an error: %v", err)
	}
}

// liveInfo is the live-revision part of a current API's answer: the newest
// revision (a1b2) is live and c3d4 is the one that served before it.
func liveInfo(previous any, reason string) map[string]any {
	return map[string]any{
		"live_revision_id":              "01a1d9e6-aaaa-7000-8000-00000000a1b2",
		"previous_live_revision_id":     previous,
		"previous_live_revision_reason": reason,
		"serving_deployment_id":         "dep-1",
	}
}

func TestRollback_DefaultIsTheRevisionTheAPIsaysServedBefore(t *testing.T) {
	// Not revs[1]: that one (c3d4) was an attempt the platform went back from,
	// and the API names e5d4 as the one that served.
	s := &revisionServer{extra: liveInfo("01a1d9e6-cccc-7000-8000-00000000e5d4", "")}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	if err := runRevisions(t, srv, "", "web", "--project", "app", "--force"); err != nil {
		t.Fatal(err)
	}
	got := rolledBack(s.calls)
	want := "POST /api/v1/projects/proj-1/deployments/web/revisions/01a1d9e6-cccc-7000-8000-00000000e5d4/rollback"
	if len(got) != 1 || got[0] != want {
		t.Fatalf("calls = %v, want exactly %s", got, want)
	}
}

func TestRollback_WithoutADefaultAsksForAnIDAndSendsNothing(t *testing.T) {
	for name, s := range map[string]*revisionServer{
		"the API cannot tell reliably": {extra: liveInfo(nil, "revision 01a1d9e6-bbbb belongs to a deployment that no longer exists; it cannot be told whether it served")},
		"an API that predates it":      {},
		"the default is out of reach":  {extra: liveInfo("01a1d9e6-ffff-7000-8000-00000000ffff", "")},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newRevisionServer(t, s)
			defer srv.Close()
			err := runRevisions(t, srv, "", "web", "--project", "app", "--force")
			if err == nil {
				t.Fatal("expected an error: there is nothing reliable to go back to")
			}
			wants := []string{"heroctl deployments rollback web <revision> --project app"}
			if name != "the default is out of reach" {
				wants = append(wants, "heroctl deployments revisions web --project app")
			}
			for _, want := range wants {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not tell the user %q", err, want)
				}
			}
			if got := rolledBack(s.calls); len(got) != 0 {
				t.Fatalf("sent %v without a revision that is known to have served", got)
			}
		})
	}
	// The reason from the API is passed on.
	s := &revisionServer{extra: liveInfo(nil, "no earlier revision is known to have served production")}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	if err := runRevisions(t, srv, "", "web", "--project", "app", "--force"); err == nil || !strings.Contains(err.Error(), "no earlier revision is known to have served production") {
		t.Errorf("err = %v, want the API's reason", err)
	}
}

func TestRollback_ShowsTheTargetBeforeAskingAndWhatWasSubmittedAfter(t *testing.T) {
	port, path, kind := int32(80), "/index.html", "http"
	rs := revs()
	rs[2].RuntimeCaptured, rs[2].Port, rs[2].HealthPath, rs[2].HealthCheckType = true, &port, &path, &kind
	newID := "01a1d9e6-dddd-7000-8000-00000000d1d1"
	s := &revisionServer{revs: rs, extra: liveInfo("01a1d9e6-cccc-7000-8000-00000000e5d4", ""), result: map[string]any{
		"id": "dep-1", "requested_revision_id": "01a1d9e6-cccc-7000-8000-00000000e5d4", "revision_id": newID,
		"applied": map[string]any{"port": 80, "health_path": "/index.html", "health_check_type": "http", "health_check_port": nil},
	}, readiness: []map[string]any{
		{"readiness": "starting", "vm": "starting", "reason": "waiting for the VM to be placed and started"},
		{"readiness": "ready", "vm": "running", "ready": true, "check": "GET /index.html"},
	}}
	waitPollInterval = time.Millisecond
	t.Cleanup(func() { waitPollInterval = time.Second })
	srv := newRevisionServer(t, s)
	defer srv.Close()

	// Declined: the target was shown, nothing was sent. The question and the
	// refusal are on stderr, the target on stdout.
	setTTY(t, true)
	var stderr string
	out, err := captureStdout(t, func() (err error) {
		stderr, err = runRevisionsStderr(t, srv, "n\n", "web", "--project", "app")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"01a1d9e6-cccc-7000-8000-00000000e5d4", "proj:1", "2 CPU, 512 MB, 2 replica(s)", "80, http /index.html",
		"Live now:    01a1d9e6-aaaa-7000-8000-00000000a1b2"} {
		if !strings.Contains(out, want) {
			t.Errorf("before the question the output lacks %q:\n%s", want, out)
		}
	}
	if !strings.Contains(stderr, "Redeploy it? [y/N]") || !strings.Contains(stderr, "Aborted.") || strings.Contains(out, "Redeploy it?") || strings.Contains(out, "Aborted.") {
		t.Errorf("the question and Aborted. belong on stderr only:\nstdout:\n%s\nstderr:\n%s", out, stderr)
	}
	if len(rolledBack(s.calls)) != 0 {
		t.Fatal("declined, yet sent")
	}

	out, err = captureStdout(t, func() error { return runRevisions(t, srv, "y\n", "web", "--project", "app") })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"submitted", "not ready yet",
		"Requested revision: 01a1d9e6-cccc-7000-8000-00000000e5d4", "New revision:       " + newID,
		"Port/check:         80, http /index.html",
		"Waiting for deployment dep-1 to become ready (up to 5m0s).", "] starting: ", "] ready", "Rollback complete: deployment dep-1 is ready and serves revision " + newID} {
		if !strings.Contains(out, want) {
			t.Errorf("after submission the output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Warning:") {
		t.Errorf("nothing was left out, yet there is a warning:\n%s", out)
	}
	// The submission lines come before the wait, and readiness is claimed only after it.
	if sub, done := strings.Index(out, "submitted"), strings.Index(out, "Rollback complete"); sub < 0 || done < sub || strings.Index(out, "Waiting for deployment") < sub {
		t.Errorf("submission, wait and result are out of order:\n%s", out)
	}
}

func TestRollback_TellsWhenTheOldRevisionDidNotCaptureThePortAndCheck(t *testing.T) {
	s := &revisionServer{extra: liveInfo("01a1d9e6-cccc-7000-8000-00000000e5d4", ""), result: map[string]any{
		"id": "dep-1", "requested_revision_id": "01a1d9e6-cccc-7000-8000-00000000e5d4", "revision_id": "01a1d9e6-dddd-7000-8000-00000000d1d1",
		"not_restored": []string{"port", "health_path", "health_check_type", "health_check_port"},
		"warning":      "revision 01a1d9e6-cccc was recorded before the listen port and health check were captured, so they were not restored; the deployment keeps its current values (port 8080, health check http /up)",
		"applied":      map[string]any{"port": 8080, "health_path": "/up", "health_check_type": "http", "health_check_port": nil},
	}}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	out, err := captureStdout(t, func() error { return runRevisions(t, srv, "", "web", "--project", "app", "--force") })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"not captured by this revision; the deployment keeps its current port and health check",
		"Warning: revision 01a1d9e6-cccc was recorded before", "keeps its current values (port 8080", "Port/check:         8080, http /up"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestRollback_AgainstAnOlderAPIAnswerStillSaysWhatItKnows(t *testing.T) {
	// Only the four fields an API from before this change answers with.
	s := &revisionServer{}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	out, err := captureStdout(t, func() error { return runRevisions(t, srv, "", "web", "e5d4", "--project", "app", "--force") })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Requested revision: 01a1d9e6-cccc-7000-8000-00000000e5d4", "New revision:       not reported by this platform version", "heroctl deployments get web --project app"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestRollback_ByIDEnd(t *testing.T) {
	s := &revisionServer{}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	if err := runRevisions(t, srv, "", "web", "e5d4", "--project", "app", "--force"); err != nil {
		t.Fatal(err)
	}
	if got := rolledBack(s.calls); len(got) != 1 || !strings.Contains(got[0], "/01a1d9e6-cccc-7000-8000-00000000e5d4/rollback") {
		t.Fatalf("calls = %v, want the revision ending e5d4", got)
	}
}

func TestRollback_AskingFirstAndDecliningSendsNothing(t *testing.T) {
	setTTY(t, true)
	s := &revisionServer{extra: liveInfo("01a1d9e6-cccc-7000-8000-00000000e5d4", "")}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	if err := runRevisions(t, srv, "n\n", "web", "--project", "app"); err != nil {
		t.Fatal(err)
	}
	if got := rolledBack(s.calls); len(got) != 0 {
		t.Fatalf("declined, yet sent %v", got)
	}
}

func TestRollback_AskingFirstAndConfirmingSendsIt(t *testing.T) {
	setTTY(t, true)
	s := &revisionServer{extra: liveInfo("01a1d9e6-cccc-7000-8000-00000000e5d4", "")}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	if err := runRevisions(t, srv, "y\n", "web", "--project", "app"); err != nil {
		t.Fatal(err)
	}
	if got := rolledBack(s.calls); len(got) != 1 {
		t.Fatalf("confirmed, but calls = %v", got)
	}
}

func TestRollback_AmbiguousOrUnknownSendsNothing(t *testing.T) {
	for _, want := range []string{"0000", "zzzz", "d4"} {
		s := &revisionServer{}
		srv := newRevisionServer(t, s)
		if err := runRevisions(t, srv, "", "web", want, "--project", "app", "--force"); err == nil {
			t.Errorf("%q: expected an error", want)
		}
		if got := rolledBack(s.calls); len(got) != 0 {
			t.Errorf("%q: sent %v although the revision was not clear", want, got)
		}
		srv.Close()
	}
}

func TestRollback_OnlyOneRevisionHasNothingToGoBackTo(t *testing.T) {
	s := &revisionServer{revs: revs()[:1]}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	err := runRevisions(t, srv, "", "web", "--project", "app", "--force")
	if err == nil || !strings.Contains(err.Error(), "no earlier revision") {
		t.Fatalf("err = %v", err)
	}
}

func TestRollback_ServerRefusalIsShown(t *testing.T) {
	s := &revisionServer{rollback: http.StatusPaymentRequired, extra: liveInfo("01a1d9e6-cccc-7000-8000-00000000e5d4", "")}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	err := runRevisions(t, srv, "", "web", "--project", "app", "--force")
	if err == nil || !strings.Contains(err.Error(), "insufficient balance") {
		t.Fatalf("err = %v, want the server's reason", err)
	}
}

func rollbackWithReadiness(t *testing.T, readiness []map[string]any, args ...string) (string, *revisionServer, error) {
	t.Helper()
	s := &revisionServer{extra: liveInfo("01a1d9e6-cccc-7000-8000-00000000e5d4", ""), result: map[string]any{
		"id": "dep-1", "requested_revision_id": "01a1d9e6-cccc-7000-8000-00000000e5d4", "revision_id": "01a1d9e6-dddd-7000-8000-00000000d1d1",
	}, readiness: readiness}
	waitPollInterval = time.Millisecond
	t.Cleanup(func() { waitPollInterval = time.Second })
	srv := newRevisionServer(t, s)
	defer srv.Close()
	out, err := captureStdout(t, func() error {
		return runRevisions(t, srv, "", append([]string{"web", "--project", "app", "--force"}, args...)...)
	})
	return out, s, err
}

func TestRollback_TimeoutNamesTheResumeCommandAndFails(t *testing.T) {
	out, _, err := rollbackWithReadiness(t, []map[string]any{{"readiness": "starting", "vm": "starting"}}, "--timeout", "30ms")
	if err == nil {
		t.Fatalf("a rollback that never became ready must fail:\n%s", out)
	}
	for _, want := range []string{"timed out", "dep-1", "heroctl deployments wait dep-1 --project app"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if !strings.Contains(out, "New revision:") || strings.Contains(out, "Rollback complete") {
		t.Errorf("the submission is reported, the success is not:\n%s", out)
	}
}

func TestRollback_TerminalFailureFails(t *testing.T) {
	out, _, err := rollbackWithReadiness(t, []map[string]any{
		{"readiness": "starting", "vm": "starting"},
		{"readiness": "failed", "vm": "none", "terminal": true, "reason": "the rollout failed: progress deadline"},
	})
	if err == nil || !strings.Contains(err.Error(), "did not become ready") || !strings.Contains(err.Error(), "progress deadline") {
		t.Fatalf("err = %v\n%s", err, out)
	}
}

func TestRollback_AgainstAnAPIWithoutStatusByIDDoesNotClaimReadiness(t *testing.T) {
	out, s, err := rollbackWithReadiness(t, nil)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if s.reads != 0 && strings.Contains(out, "Rollback complete") {
		t.Errorf("readiness claimed without a status route:\n%s", out)
	}
	if !strings.Contains(out, "cannot report a deployment by ID") || strings.Contains(out, "Rollback complete") {
		t.Errorf("output:\n%s", out)
	}
}

func TestRollback_AnAnswerWithoutADeploymentIDDoesNotWait(t *testing.T) {
	s := &revisionServer{extra: liveInfo("01a1d9e6-cccc-7000-8000-00000000e5d4", "")}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	out, err := captureStdout(t, func() error { return runRevisions(t, srv, "", "web", "--project", "app", "--force") })
	if err != nil || !strings.Contains(out, "nothing to wait for by ID") || !strings.Contains(out, "heroctl deployments get web --project app") {
		t.Errorf("err = %v\n%s", err, out)
	}
}

func TestRollback_RefusesATimeoutThatCouldNeverBeMet(t *testing.T) {
	s := &revisionServer{extra: liveInfo("01a1d9e6-cccc-7000-8000-00000000e5d4", "")}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	if err := runRevisions(t, srv, "", "web", "--project", "app", "--force", "--timeout", "0s"); err == nil || !strings.Contains(err.Error(), "--timeout") {
		t.Errorf("err = %v", err)
	}
	if len(rolledBack(s.calls)) != 0 {
		t.Error("an invalid timeout must be refused before anything is sent")
	}
}
