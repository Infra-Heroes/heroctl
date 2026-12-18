package cmd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// ── deployments rollback ─────────────────────────────────────────────────────

const (
	rbLive    = "01a1d9e6-aaaa-7000-8000-00000000a1b2"
	rbTarget  = "01a1d9e6-cccc-7000-8000-00000000e5d4"
	rbNewRev  = "01a1d9e6-dddd-7000-8000-00000000d1d1"
	rbRolled  = "/api/v1/projects/proj-1/deployments/web/revisions/" + rbTarget + "/rollback"
	rbRolledM = "POST " + rbRolled
)

func rollbackServer(t *testing.T, result map[string]any, readiness []map[string]any) (*revisionServer, *httptest.Server) {
	t.Helper()
	port, path, kind := int32(80), "/index.html", "http"
	rs := revs()
	rs[2].RuntimeCaptured, rs[2].Port, rs[2].HealthPath, rs[2].HealthCheckType = true, &port, &path, &kind
	s := &revisionServer{revs: rs, extra: liveInfo(rbTarget, ""), result: result, readiness: readiness}
	srv := newRevisionServer(t, s)
	t.Cleanup(srv.Close)
	return s, srv
}

func fullRollbackResult() map[string]any {
	return map[string]any{
		"id": "dep-1", "requested_revision_id": rbTarget, "revision_id": rbNewRev,
		"applied": map[string]any{"port": 80, "health_path": "/index.html", "health_check_type": "http", "health_check_port": nil},
	}
}

func rollbackRun(t *testing.T, ctx context.Context, srv *httptest.Server, stdin string, args ...string) cmdRun {
	t.Helper()
	return runUnder(t, ctx, deploymentsCmd(newTestDeps(srv)), stdin, append([]string{"deployments", "rollback"}, args...)...)
}

func TestRollbackJSON_ExplicitRevisionByID(t *testing.T) {
	fastWaits(t)
	s, srv := rollbackServer(t, fullRollbackResult(), []map[string]any{
		{"readiness": "starting", "vm": "starting", "reason": "waiting for the VM to be placed and started", "status": "running"},
		{"deployment_id": "dep-1", "app_name": "web", "status": "running", "readiness": "ready", "ready": true, "terminal": true, "vm": "running", "check": "GET /index.html"},
	})
	r := rollbackRun(t, context.Background(), srv, "", "web", rbTarget, "--project", "app", "--yes", "--json")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.stderr)
	}
	if got := rolledBack(s.calls); len(got) != 1 || got[0] != rbRolledM {
		t.Fatalf("rollback calls = %v, want exactly %s", got, rbRolledM)
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, withError(waitKeys, false, "requested_revision_id", "revision_id", "image", "applied", "not_restored", "warning")...)
	hasFields(t, m, map[string]any{
		"deployment_id": "dep-1", "app_name": "web", "project": "app", "project_id": "proj-1",
		"status": "running", "readiness": "ready", "ready": true, "terminal": true, "vm": "running", "check": "GET /index.html",
		"outcome": "ready", "resume_command": "heroctl deployments wait dep-1 --project app",
		"requested_revision_id": rbTarget, "revision_id": rbNewRev, "image": "api.example/org/proj:2",
		"applied":      map[string]any{"port": float64(80), "health_path": "/index.html", "health_check_type": "http", "health_check_port": nil},
		"not_restored": []any{}, "warning": nil,
	})
	// The target, the submission and the wait are progress.
	mustContain(t, "stderr", r.stderr, `Roll "web" back to revision `+rbTarget, "Image:       api.example/org/proj:1",
		`Rollback of "web" submitted`, "Requested revision: "+rbTarget, "New revision:       "+rbNewRev,
		"Waiting for deployment dep-1 to become ready", "Rollback complete: deployment dep-1 is ready")
	mustNotContain(t, "stdout", r.stdout, "Roll ", "submitted")
}

func TestRollbackJSON_ReportsWhatTheOldRevisionDidNotCapture(t *testing.T) {
	fastWaits(t)
	res := fullRollbackResult()
	res["not_restored"] = []string{"port", "health_path"}
	res["warning"] = "revision was recorded before the listen port was captured"
	res["revision_id"] = nil
	_, srv := rollbackServer(t, res, []map[string]any{{"readiness": "ready", "ready": true, "terminal": true, "vm": "running"}})
	r := rollbackRun(t, context.Background(), srv, "", "web", "e5d4", "--project", "app", "--yes", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	hasFields(t, jsonObject(t, r.stdout), map[string]any{
		"requested_revision_id": rbTarget, "revision_id": nil,
		"not_restored": []any{"port", "health_path"}, "warning": "revision was recorded before the listen port was captured",
	})
}

func TestRollbackJSON_TimeoutIsAResultAndAFailure(t *testing.T) {
	fastWaits(t)
	_, srv := rollbackServer(t, fullRollbackResult(), []map[string]any{{"readiness": "starting", "vm": "starting"}})
	r := rollbackRun(t, context.Background(), srv, "", "web", rbTarget, "--project", "app", "--yes", "--json", "--timeout", "60ms")
	if r.err == nil || !strings.Contains(r.err.Error(), "heroctl deployments wait dep-1 --project app") {
		t.Fatalf("err = %v", r.err)
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, withError(waitKeys, true, "requested_revision_id", "revision_id", "image", "applied", "not_restored", "warning")...)
	hasFields(t, m, map[string]any{"outcome": "timeout", "deployment_id": "dep-1", "revision_id": rbNewRev, "requested_revision_id": rbTarget,
		"status": "pending", "readiness": "starting", "ready": false, "resume_command": "heroctl deployments wait dep-1 --project app"})
}

func TestRollbackJSON_AFailedRollbackIsNotReady(t *testing.T) {
	fastWaits(t)
	_, srv := rollbackServer(t, fullRollbackResult(), []map[string]any{
		{"readiness": "failed", "vm": "none", "terminal": true, "reason": "the rollout failed: progress deadline"}})
	r := rollbackRun(t, context.Background(), srv, "", "web", rbTarget, "--project", "app", "--yes", "--json")
	if r.err == nil {
		t.Fatal("must fail")
	}
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"outcome": "not_ready", "readiness": "failed", "terminal": true, "revision_id": rbNewRev})
}

func TestRollbackJSON_NothingToWaitOn(t *testing.T) {
	fastWaits(t)
	t.Run("an answer without a deployment ID", func(t *testing.T) {
		_, srv := rollbackServer(t, nil, nil)
		r := rollbackRun(t, context.Background(), srv, "", "web", rbTarget, "--project", "app", "--yes", "--json")
		if r.err != nil {
			t.Fatal(r.err)
		}
		hasFields(t, jsonObject(t, r.stdout), map[string]any{"deployment_id": nil, "outcome": "submitted", "resume_command": nil,
			"requested_revision_id": rbTarget, "revision_id": nil, "applied": nil, "readiness": nil, "ready": false})
		mustContain(t, "stderr", r.stderr, "nothing to wait for by ID")
	})
	t.Run("an API without the status route", func(t *testing.T) {
		_, srv := rollbackServer(t, fullRollbackResult(), nil)
		r := rollbackRun(t, context.Background(), srv, "", "web", rbTarget, "--project", "app", "--yes", "--json")
		if r.err != nil {
			t.Fatal(r.err)
		}
		hasFields(t, jsonObject(t, r.stdout), map[string]any{"deployment_id": "dep-1", "outcome": "submitted", "readiness": nil, "ready": false,
			"resume_command": "heroctl deployments wait dep-1 --project app"})
		mustContain(t, "stderr", r.stderr, "cannot report a deployment by ID")
	})
}

func TestRollbackJSON_NeedsYesAndSendsNothingWithout(t *testing.T) {
	for _, tty := range []bool{true, false} {
		setTTY(t, tty)
		s, srv := rollbackServer(t, fullRollbackResult(), nil)
		r := rollbackRun(t, context.Background(), srv, "y\n", "web", rbTarget, "--project", "app", "--json")
		if r.err == nil {
			t.Fatalf("tty=%v: --json without --yes must fail", tty)
		}
		if want := "with --json nothing is asked, so --yes is required; to go ahead, run: heroctl deployments rollback web " + rbTarget + " --project app --yes --json"; r.err.Error() != want {
			t.Errorf("tty=%v: error = %q, want %q", tty, r.err, want)
		}
		mustNotContain(t, "error", r.err.Error(), "terminal")
		if r.stdout != "" {
			t.Errorf("tty=%v: stdout = %q, want empty", tty, r.stdout)
		}
		if got := rolledBack(s.calls); len(got) != 0 {
			t.Errorf("tty=%v: sent %v", tty, got)
		}
		mustNotContain(t, "stderr", r.stderr, "[y/N]")
	}
}

func TestRollbackJSON_ForceStillWorks(t *testing.T) {
	fastWaits(t)
	s, srv := rollbackServer(t, fullRollbackResult(), []map[string]any{{"readiness": "ready", "ready": true, "terminal": true}})
	r := rollbackRun(t, context.Background(), srv, "", "web", rbTarget, "--project", "app", "--force", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if got := rolledBack(s.calls); len(got) != 1 {
		t.Fatalf("calls = %v", got)
	}
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"outcome": "ready"})
}

func TestRollbackJSON_ARefusedRollbackHasNoResult(t *testing.T) {
	s := &revisionServer{rollback: http.StatusPaymentRequired, extra: liveInfo(rbTarget, "")}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	r := rollbackRun(t, context.Background(), srv, "", "web", "--project", "app", "--yes", "--json")
	if r.err == nil || !strings.Contains(r.err.Error(), "insufficient balance") || r.stdout != "" {
		t.Fatalf("err = %v, stdout = %q", r.err, r.stdout)
	}
	// An unknown revision fails before anything is sent, with no result either.
	r = rollbackRun(t, context.Background(), srv, "", "web", "zzzz", "--project", "app", "--yes", "--json")
	if r.err == nil || r.stdout != "" {
		t.Fatalf("err = %v, stdout = %q", r.err, r.stdout)
	}
}

// Without --json: the confirmation of a rollback is the one of the other destructive
// commands.
func TestRollbackConfirmation(t *testing.T) {
	fastWaits(t)
	t.Run("no terminal and no --yes refuses before any change", func(t *testing.T) {
		for _, stdin := range []string{"", "y\n"} {
			setTTY(t, false)
			s, srv := rollbackServer(t, fullRollbackResult(), nil)
			r := rollbackRun(t, context.Background(), srv, stdin, "web", rbTarget, "--project", "app")
			if r.err == nil {
				t.Fatal("must fail")
			}
			mustContain(t, "error", r.err.Error(), "heroctl deployments rollback web "+rbTarget+" --project app --yes", "no terminal")
			if got := rolledBack(s.calls); len(got) != 0 {
				t.Errorf("sent %v", got)
			}
			mustNotContain(t, "stderr", r.stderr, "[y/N]")
		}
	})
	t.Run("--yes and --force send exactly one request, whatever the terminal", func(t *testing.T) {
		for _, flag := range []string{"--yes", "-y", "--force"} {
			for _, tty := range []bool{false, true} {
				setTTY(t, tty)
				s, srv := rollbackServer(t, fullRollbackResult(), []map[string]any{{"readiness": "ready", "ready": true, "terminal": true}})
				r := rollbackRun(t, context.Background(), srv, "", "web", rbTarget, "--project", "app", flag)
				if r.err != nil {
					t.Fatalf("%s tty=%v: %v", flag, tty, r.err)
				}
				if got := rolledBack(s.calls); len(got) != 1 {
					t.Errorf("%s tty=%v: calls = %v", flag, tty, got)
				}
				mustNotContain(t, "output", r.stdout+r.stderr, "[y/N]", "Aborted")
				mustContain(t, "stdout", r.stdout, `Roll "web" back to revision `+rbTarget, "Rollback complete")
			}
		}
	})
	t.Run("a terminal is asked on stderr; no and Enter abort with exit 0", func(t *testing.T) {
		for _, stdin := range []string{"n\n", "\n", "sure\n", ""} {
			setTTY(t, true)
			s, srv := rollbackServer(t, fullRollbackResult(), nil)
			r := rollbackRun(t, context.Background(), srv, stdin, "web", rbTarget, "--project", "app")
			if r.err != nil {
				t.Fatalf("declining is not an error: %v", r.err)
			}
			mustContain(t, "stderr", r.stderr, "Redeploy it? [y/N]", "Aborted.")
			mustNotContain(t, "stdout", r.stdout, "Redeploy it?", "Aborted")
			mustContain(t, "stdout", r.stdout, `Roll "web" back to revision `+rbTarget)
			if got := rolledBack(s.calls); len(got) != 0 {
				t.Errorf("sent %v", got)
			}
		}
	})
	t.Run("yes on a terminal sends it", func(t *testing.T) {
		setTTY(t, true)
		s, srv := rollbackServer(t, fullRollbackResult(), []map[string]any{{"readiness": "ready", "ready": true, "terminal": true}})
		r := rollbackRun(t, context.Background(), srv, "yes\n", "web", rbTarget, "--project", "app")
		if r.err != nil || len(rolledBack(s.calls)) != 1 {
			t.Fatalf("err = %v, calls = %v", r.err, s.calls)
		}
		mustContain(t, "stderr", r.stderr, "Redeploy it? [y/N]")
	})
}

func TestRollbackHelpDocumentsYesAndHidesForce(t *testing.T) {
	c := deploymentsRollbackCmd(newTestDeps(httptest.NewServer(http.NotFoundHandler())))
	yes, force := c.Flags().Lookup("yes"), c.Flags().Lookup("force")
	if yes == nil || yes.Shorthand != "y" || yes.Usage == "" || yes.Hidden {
		t.Errorf("--yes = %+v", yes)
	}
	if force == nil || !force.Hidden {
		t.Errorf("--force must stay, hidden: %+v", force)
	}
	if strings.Contains(c.UsageString(), "--force") || !strings.Contains(c.UsageString(), "--yes") {
		t.Errorf("usage:\n%s", c.UsageString())
	}
	mustContain(t, "Long", c.Long, "--yes", "Without a", "terminal")
	mustNotContain(t, "Long", c.Long, "--force")
}
