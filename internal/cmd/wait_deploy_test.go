package cmd

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// deployWith runs `heroctl deploy --image` for a one-app hero.toml against the
// fake API and returns what it printed.
func deployWith(t *testing.T, ctx context.Context, srv *httptest.Server, args ...string) (string, error) {
	t.Helper()
	writeToml(t, "[app]\nname = \"web\"\n\n[deploy]\ncpu = 1\nmemory_mb = 256\nport = 8080\nhealth_path = \"/healthz\"\n")
	var out bytes.Buffer
	cmd := deployCmd(newTestDeps(srv))
	cmd.SetOut(&out)
	cmd.SetArgs(append([]string{"--project", "app", "--image", "docker.io/library/nginx:1.31", "--yes"}, args...))
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	err := cmd.ExecuteContext(ctx)
	return out.String(), err
}

func TestDeployPrintsTheIDAndWaitsOnIt(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{script: []readinessAnswer{
		answer("starting", "the VM runs", ""),
		answer("unhealthy", "the app runs but its health check does not pass", "GET /healthz returned 404"),
		answer("ready", "the health check passes and it receives traffic", ""),
	}}
	out, err := deployWith(t, context.Background(), a.server(t))
	if err != nil {
		t.Fatalf("deploy: %v\n%s", err, out)
	}
	for _, want := range []string{"deployment ID: dep-1", "unhealthy: GET /healthz returned 404", "ready:", "URL: https://web.example"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	// The ID comes before the wait's first line.
	if strings.Index(out, "dep-1") > strings.Index(out, "starting:") {
		t.Errorf("the ID must be printed right after the submission:\n%s", out)
	}
	a.onlyReads(t, 1)
}

func TestDeployTimeoutDecidesHowLongItWaits(t *testing.T) {
	fastWaits(t)
	notReady := []readinessAnswer{answer("unhealthy", "the app runs but its health check does not pass", "GET /healthz returned 404")}

	for _, timeout := range []time.Duration{150 * time.Millisecond, 600 * time.Millisecond} {
		a := &waitAPI{script: notReady}
		start := time.Now()
		_, err := deployWith(t, context.Background(), a.server(t), "--timeout", timeout.String())
		took := time.Since(start)
		if err == nil || !strings.Contains(err.Error(), "timed out after "+timeout.String()) {
			t.Fatalf("--timeout %s: err = %v", timeout, err)
		}
		if took < timeout || took > timeout+2*time.Second {
			t.Errorf("--timeout %s: waited %s", timeout, took)
		}
		// The ID and the way back are in the error, with the hint for this app.
		for _, want := range []string{"dep-1", "heroctl deployments wait dep-1 --project app", "listens on another port than 8080", "heroctl logs web --project app"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("--timeout %s: error lacks %q: %v", timeout, want, err)
			}
		}
	}
}

func TestDeployRejectsAnUnusableTimeoutBeforeSubmitting(t *testing.T) {
	a := &waitAPI{script: []readinessAnswer{answer("ready", "", "")}}
	_, err := deployWith(t, context.Background(), a.server(t), "--timeout", "0s")
	if err == nil || !strings.Contains(err.Error(), "--timeout must be greater than 0") {
		t.Fatalf("err = %v", err)
	}
	if a.posts != 0 {
		t.Error("nothing may be submitted when the wait cannot be met")
	}
}

func TestDeployFailsWhenTheDeploymentFails(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{script: []readinessAnswer{answer("failed", "the rollout failed: Failed due to progress deadline - rolling back to job version 3; deployment dep-0 is running again", "")}}
	out, err := deployWith(t, context.Background(), a.server(t))
	if err == nil {
		t.Fatalf("deploy of a failed rollout must exit non-zero:\n%s", out)
	}
	if strings.Contains(out, "URL:") {
		t.Errorf("no URL for a deployment that failed:\n%s", out)
	}
	for _, want := range []string{"dep-1", "rolling back", "heroctl logs web --project app"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
}

// --stage is submitted and left: nothing is waited for, and the status route is
// never touched.
func TestDeployStageReturnsRightAfterTheSubmission(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{created: map[string]any{"next_url": "https://web--next.example"}}
	out, err := deployWith(t, context.Background(), a.server(t), "--stage")
	if err != nil {
		t.Fatalf("deploy --stage: %v\n%s", err, out)
	}
	if a.pollCount() != 0 {
		t.Errorf("--stage polled the status %d times", a.pollCount())
	}
}

// Submit, interrupt the first wait with Ctrl-C, then continue from a brand new
// command that has nothing but the printed ID.
func TestInterruptedDeployCanBeResumedFromTheIDAlone(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{script: []readinessAnswer{answer("starting", "the VM runs", "")}}
	srv := a.server(t)

	// The real signal, sent once the wait is under way (so its handler is installed).
	go func() {
		for a.pollCount() < 2 {
			time.Sleep(time.Millisecond)
		}
		_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
	}()
	out, err := deployWith(t, context.Background(), srv)
	if err == nil || !errors.Is(err, errWaitInterrupted) {
		t.Fatalf("an interrupted wait must fail, naming the interruption: %v\n%s", err, out)
	}
	id := regexp.MustCompile(`deployment ID: (\S+?)\)`).FindStringSubmatch(out)
	if id == nil {
		t.Fatalf("no deployment ID in the output:\n%s", out)
	}
	resume := "heroctl deployments wait " + id[1] + " --project app"
	if !strings.Contains(err.Error(), resume) {
		t.Errorf("error should give the exact resume command %q: %v", resume, err)
	}

	// A fresh process: new client, new command, only the ID. The deployment became ready meanwhile.
	a.mu.Lock()
	a.script = []readinessAnswer{answer("ready", "the health check passes and it receives traffic", "")}
	postsBefore := a.posts
	a.mu.Unlock()
	out, err = runWaitCmd(t, srv, id[1], "--project", "app")
	if err != nil {
		t.Fatalf("resume: %v\n%s", err, out)
	}
	if a.posts != postsBefore || a.posts != 1 {
		t.Errorf("resuming submitted something: %d POSTs", a.posts)
	}
	a.onlyReads(t, 1)
}

func TestInterruptEndsOnlyTheWait(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{script: []readinessAnswer{answer("starting", "the VM runs", "")}}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for a.pollCount() < 2 {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	_, err := runWaitCmdCtx(t, ctx, a.server(t), "dep-1", "--project", "app", "--timeout", "30s")
	if !errors.Is(err, errWaitInterrupted) || !strings.Contains(err.Error(), "heroctl deployments wait dep-1 --project app") {
		t.Fatalf("err = %v", err)
	}
	a.onlyReads(t, 0)
}

func runWaitCmdCtx(t *testing.T, ctx context.Context, srv *httptest.Server, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	cmd := deploymentsWaitCmd(newTestDeps(srv))
	cmd.SetOut(&out)
	cmd.SetArgs(args)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	err := cmd.ExecuteContext(ctx)
	return out.String(), err
}

// A hero-api without the status by ID: deploy knows the app and has just
// submitted the deployment, so it falls back to the app-name status and reads it
// with RolloutOutcome. The route is tried first.
func TestDeployFallsBackToTheAppStatusOnAnOlderAPI(t *testing.T) {
	fastWaits(t)
	t.Run("ready", func(t *testing.T) {
		a := &waitAPI{plain: true, legacy: map[string]any{"nomad_status": "running", "healthy": true, "serving_deployment_id": "dep-1"}}
		out, err := deployWith(t, context.Background(), a.server(t))
		if err != nil {
			t.Fatalf("deploy: %v\n%s", err, out)
		}
		for _, want := range []string{"deployment ID: dep-1", "cannot report a deployment by ID yet", "URL: https://web.example"} {
			if !strings.Contains(out, want) {
				t.Errorf("output lacks %q:\n%s", want, out)
			}
		}
		if a.pollCount() != 1 || a.posts != 1 {
			t.Errorf("the by-ID route is tried once (%d), and the app deployed once (%d)", a.pollCount(), a.posts)
		}
	})
	t.Run("the platform went back to the previous version", func(t *testing.T) {
		a := &waitAPI{plain: true, legacy: map[string]any{
			"nomad_status": "running", "healthy": true, "serving_deployment_id": "dep-0", "rollout_settled": true}}
		out, err := deployWith(t, context.Background(), a.server(t))
		if err == nil || !strings.Contains(err.Error(), "went back to the previous one") || !strings.Contains(err.Error(), "dep-1") {
			t.Fatalf("a rolled-back deploy must fail, naming the ID: %v\n%s", err, out)
		}
		if strings.Contains(out, "URL:") {
			t.Errorf("no URL for a deployment that was reverted:\n%s", out)
		}
	})
	t.Run("a crashed app", func(t *testing.T) {
		a := &waitAPI{plain: true, legacy: map[string]any{"nomad_status": "dead"}}
		_, err := deployWith(t, context.Background(), a.server(t))
		if err == nil || !strings.Contains(err.Error(), "crashed on startup") || !strings.Contains(err.Error(), "heroctl logs web --project app") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("timeout keeps the ID, the resume hint and --timeout", func(t *testing.T) {
		a := &waitAPI{plain: true, legacy: map[string]any{"nomad_status": "running", "healthy": false}}
		start := time.Now()
		_, err := deployWith(t, context.Background(), a.server(t), "--timeout", "150ms")
		if err == nil || time.Since(start) > 3*time.Second {
			t.Fatalf("err = %v after %s", err, time.Since(start))
		}
		for _, want := range []string{"timed out after 150ms", "dep-1", "heroctl deployments wait dep-1 --project app", "listens on another port than 8080"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error lacks %q: %v", want, err)
			}
		}
	})
}

// An image without a shell can never start: the wait ends at once and names the
// image, not the port, and there are no logs to look at.
func TestDeployEndsAtOnceWhenTheImageCannotStart(t *testing.T) {
	fastWaits(t)
	never := answer("unhealthy", "the image cannot be started, so nothing runs", "the image x has no shell")
	never["image_problem_permanent"] = true
	a := &waitAPI{script: []readinessAnswer{answer("starting", "waiting for the VM", ""), never}}
	start := time.Now()
	_, err := deployWith(t, context.Background(), a.server(t), "--timeout", "30s")
	if err == nil || !strings.Contains(err.Error(), "dep-1 cannot start: the image x has no shell") || time.Since(start) > 10*time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}
	for _, no := range []string{"port", "heroctl logs", "timed out"} {
		if strings.Contains(err.Error(), no) {
			t.Errorf("%q does not belong here: %v", no, err)
		}
	}
}
