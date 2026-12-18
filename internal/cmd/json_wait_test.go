package cmd

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// ── deploy with volumes ──────────────────────────────────────────────────────

const volumesToml = webToml + "\n[[volumes]]\nname = \"data\"\nmount = \"/data\"\n"

// refusedBeforeAnything checks that a deploy that could not be confirmed neither
// built, pushed nor submitted anything, and changed nothing.
func refusedBeforeAnything(t *testing.T, a *waitAPI, engineCalls *atomic.Int32) {
	t.Helper()
	if engineCalls.Load() != 0 {
		t.Errorf("the container engine ran %d times", engineCalls.Load())
	}
	for _, req := range a.requests {
		if !strings.HasPrefix(req, "GET ") {
			t.Errorf("a change request was sent: %s", req)
		}
	}
}

func TestDeployWithVolumesNeedsAYesWhenNobodyCanBeAsked(t *testing.T) {
	origEngine, origLook := runEngine, lookPathFunc
	t.Cleanup(func() { runEngine, lookPathFunc = origEngine, origLook })
	lookPathFunc = func(string) (string, error) { return "/usr/bin/docker", nil }
	var engineCalls atomic.Int32
	runEngine = func(context.Context, io.Writer, string, string, ...string) error { engineCalls.Add(1); return nil }

	for _, tc := range []struct {
		name  string
		tty   bool
		stdin string
		args  []string
	}{
		{"no terminal", false, "y\n", nil},
		{"closed stdin, no terminal", false, "", nil},
		{"json on a terminal", true, "y\n", []string{"--json"}},
		{"json without a terminal", false, "", []string{"--json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engineCalls.Store(0)
			setTTY(t, tc.tty)
			a := &waitAPI{script: []readinessAnswer{ready()}}
			r := deployRun(t, context.Background(), a.server(t), tc.stdin, volumesToml, append([]string{"--build"}, tc.args...)...)
			if r.err == nil {
				t.Fatalf("a deploy with volumes that cannot be confirmed must fail:\n%s", r.stdout)
			}
			if len(tc.args) > 0 { // --json
				if want := "with --json nothing is asked, so --yes is required; to go ahead, run: heroctl deploy --project app --yes --json"; r.err.Error() != want {
					t.Errorf("error = %q, want %q", r.err, want)
				}
				mustNotContain(t, "error", r.err.Error(), "terminal")
			} else {
				mustContain(t, "error", r.err.Error(), "heroctl deploy --project app --yes", "volumes", "no terminal")
			}
			if r.stdout != "" {
				t.Errorf("stdout = %q, want empty", r.stdout)
			}
			refusedBeforeAnything(t, a, &engineCalls)
			if len(a.requests) != 0 {
				// Not even the org or the project is looked up: it stops right after hero.toml.
				t.Errorf("requests = %v, want none", a.requests)
			}
		})
	}
}

func TestDeployWithVolumesInATerminal(t *testing.T) {
	fastWaits(t)
	setTTY(t, true)
	for _, answer := range []string{"n\n", "\n", ""} {
		a := &waitAPI{script: []readinessAnswer{ready()}}
		r := deployRun(t, context.Background(), a.server(t), answer, volumesToml)
		if r.err != nil {
			t.Fatalf("declining is not an error: %v", r.err)
		}
		mustContain(t, "stderr", r.stderr, "Warning: this app has volumes attached.",
			"If an active deployment exists it will be stopped before the new one starts, causing brief downtime.",
			"Continue? [y/N]", "Aborted.")
		if r.stdout != "Deploying image docker.io/library/nginx:1.31 without building.\n" {
			t.Errorf("stdout = %q", r.stdout)
		}
		if a.posts != 0 {
			t.Errorf("declined, yet %d submissions", a.posts)
		}
	}

	a := &waitAPI{script: []readinessAnswer{ready()}}
	r := deployRun(t, context.Background(), a.server(t), "y\n", volumesToml)
	if r.err != nil || a.posts != 1 {
		t.Fatalf("err = %v, posts = %d", r.err, a.posts)
	}
	mustContain(t, "stderr", r.stderr, "Continue? [y/N]")
	mustNotContain(t, "stdout", r.stdout, "Continue?")
}

func TestDeployWithVolumesAndYesSubmitsWithoutAsking(t *testing.T) {
	fastWaits(t)
	for _, tc := range []struct {
		tty  bool
		args []string
	}{{false, nil}, {true, nil}, {false, []string{"--json"}}, {true, []string{"--json"}}} {
		setTTY(t, tc.tty)
		a := &waitAPI{script: []readinessAnswer{ready()}}
		r := deployRun(t, context.Background(), a.server(t), "", volumesToml, append([]string{"--yes"}, tc.args...)...)
		if r.err != nil || a.posts != 1 {
			t.Fatalf("tty=%v %v: err = %v, posts = %d", tc.tty, tc.args, r.err, a.posts)
		}
		if vols, _ := a.bodies[0]["volumes"].([]any); len(vols) != 1 {
			t.Errorf("volumes in the submission = %v", a.bodies[0]["volumes"])
		}
		mustNotContain(t, "output", r.stdout+r.stderr, "Continue?", "Aborted")
	}
}

// ── deployments wait ─────────────────────────────────────────────────────────

func waitRun(t *testing.T, ctx context.Context, a *waitAPI, args ...string) cmdRun {
	t.Helper()
	return runUnder(t, ctx, deploymentsCmd(newTestDeps(a.server(t))), "", append([]string{"deployments", "wait"}, args...)...)
}

func TestWaitJSON_Ready(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{script: []readinessAnswer{answer("starting", "the VM runs", ""), ready()}}
	r := waitRun(t, context.Background(), a, "dep-1", "--project", "app", "--json")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.stderr)
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, waitKeys...)
	hasFields(t, m, map[string]any{
		"deployment_id": "dep-1", "app_name": "web", "project": "app", "project_id": "proj-1", "status": "running",
		"readiness": "ready", "ready": true, "terminal": true, "vm": "running", "check": "GET /healthz",
		"failure": nil, "superseded_by": nil, "outcome": "ready", "resume_command": "heroctl deployments wait dep-1 --project app",
	})
	mustContain(t, "stderr", r.stderr, `Waiting for deployment dep-1 in project "app" (up to 5m0s).`, "starting: ", "Deployment dep-1 is ready.")
	a.onlyReads(t, 0)
}

func TestWaitJSON_TimeoutIsAResultAndAFailure(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{script: []readinessAnswer{answer("unhealthy", "the app runs but its health check does not pass", "GET /healthz returned 404")}}
	r := waitRun(t, context.Background(), a, "dep-1", "--project", "app", "--json", "--timeout", "100ms")
	if r.err == nil || !strings.Contains(r.err.Error(), "timed out") {
		t.Fatalf("err = %v", r.err)
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, withError(waitKeys, true)...)
	hasFields(t, m, map[string]any{"outcome": "timeout", "readiness": "unhealthy", "ready": false, "terminal": false,
		"failure": "GET /healthz returned 404", "resume_command": "heroctl deployments wait dep-1 --project app"})
}

func TestWaitJSON_SupersededIsNotReadyAndNamesTheNewerDeployment(t *testing.T) {
	fastWaits(t)
	s := answer("superseded", "a newer deploy replaced it", "")
	s["superseded_by"] = "dep-2"
	r := waitRun(t, context.Background(), &waitAPI{script: []readinessAnswer{s}}, "dep-1", "--project", "app", "--json")
	if r.err == nil {
		t.Fatal("a superseded deployment is not ready")
	}
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"outcome": "not_ready", "readiness": "superseded", "superseded_by": "dep-2", "terminal": true})
}

func TestWaitJSON_InterruptedIsAResult(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{script: []readinessAnswer{answer("starting", "the VM runs", "")}}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for a.pollCount() < 2 {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	r := waitRun(t, ctx, a, "dep-1", "--project", "app", "--json", "--timeout", "30s")
	if !errors.Is(r.err, errWaitInterrupted) {
		t.Fatalf("err = %v", r.err)
	}
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"outcome": "interrupted", "readiness": "starting"})
}

func TestWaitJSON_ADeploymentThatIsNotThereHasNoResult(t *testing.T) {
	fastWaits(t)
	for name, a := range map[string]*waitAPI{
		"not found":            {notFound: true},
		"an API without route": {plain: true},
		"forbidden":            {errs: map[int]int{0: http.StatusForbidden}},
	} {
		t.Run(name, func(t *testing.T) {
			r := waitRun(t, context.Background(), a, "dep-9", "--project", "app", "--json")
			if r.err == nil {
				t.Fatal("expected an error")
			}
			if r.stdout != "" {
				t.Errorf("stdout = %q, want empty", r.stdout)
			}
		})
	}
}

func TestWaitJSON_AnUnknownProjectHasNoResult(t *testing.T) {
	r := waitRun(t, context.Background(), &waitAPI{}, "dep-1", "--project", "nope", "--json")
	if r.err == nil || r.stdout != "" {
		t.Fatalf("err = %v, stdout = %q", r.err, r.stdout)
	}
}

// The default output of wait stays as it was: lines on stdout, nothing on stderr.
func TestWaitTextOutputStaysOnStdout(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{script: []readinessAnswer{answer("starting", "the VM runs", ""), ready()}}
	r := waitRun(t, context.Background(), a, "dep-1", "--project", "app")
	if r.err != nil {
		t.Fatal(r.err)
	}
	mustContain(t, "stdout", r.stdout, `Waiting for deployment dep-1 in project "app" (up to 5m0s).`, "] starting: the VM runs", "] ready: ", "Deployment dep-1 is ready.")
	if r.stderr != "" {
		t.Errorf("stderr = %q", r.stderr)
	}
	if strings.HasPrefix(strings.TrimSpace(r.stdout), "{") {
		t.Errorf("the default output must not be JSON:\n%s", r.stdout)
	}
}
