package cmd

import (
	"strings"
	"testing"
	"time"
)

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
