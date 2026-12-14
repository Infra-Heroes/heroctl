package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// A poll interval that does not make the tests wait.
func fastWaits(t *testing.T) {
	t.Helper()
	oldPoll, oldBeat := waitPollInterval, waitHeartbeat
	waitPollInterval, waitHeartbeat = 5*time.Millisecond, time.Hour
	t.Cleanup(func() { waitPollInterval, waitHeartbeat = oldPoll, oldBeat })
}

// readinessAnswer is one answer of the by-ID status, as hero-api words it.
type readinessAnswer map[string]any

func answer(readiness, reason, failure string) readinessAnswer {
	return readinessAnswer{
		"deployment_id": "dep-1", "app_name": "web", "readiness": readiness, "reason": reason, "failure": failure,
		"vm": "running", "check": "GET /healthz",
		"ready":    readiness == "ready",
		"terminal": readiness != "starting" && readiness != "unhealthy",
	}
}

// waitAPI is a hero-api that answers the by-ID status from a script and records
// every request. It refuses anything but a GET on the status, which is how the
// tests show that waiting only reads.
type waitAPI struct {
	mu sync.Mutex
	// script is the answers in order; the last one repeats.
	script []readinessAnswer
	// errs, when set for a poll number (0-based), is answered with that HTTP status instead.
	errs map[int]int
	// notFound answers every status request with a 404; plain is one without
	// hero-api's JSON error, like a server that has no such route.
	notFound, plain bool
	// requests is every request, "METHOD /path". The app-name status is served as
	// healthy, so that anything asking it would end a wait the wrong way.
	requests []string
	// legacy, when set, is what the app-name status answers instead of "healthy".
	legacy  map[string]any
	polls   int
	posts   int
	created map[string]any
	// refuse, when set, is the HTTP status every deployment submission is refused with.
	refuse int
	// failPost, when set, is the number (1-based) of the submission that is refused
	// with a 500: the first is the app, the next ones are its jobs.
	failPost int
	// bodies is the body of every submission.
	bodies []map[string]any
}

func (a *waitAPI) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		key := r.Method + " " + r.URL.Path
		a.requests = append(a.requests, key)
		switch {
		case key == "GET /api/v1/orgs/me":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "org"})
		case key == "GET /api/v1/projects":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "proj-1", "name": "app"}})
		case key == "POST /api/v1/registry/credentials":
			_ = json.NewEncoder(w).Encode(map[string]any{"username": "u", "password": "secret"})
		case key == "GET /api/v1/projects/proj-1/volumes":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "vol-1", "name": "data", "status": "detached"}})
		case key == "GET /api/v1/projects/proj-1/deployments":
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		case key == "POST /api/v1/projects/proj-1/deployments":
			a.posts++
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			a.bodies = append(a.bodies, body)
			if a.refuse != 0 || a.failPost == a.posts {
				status := a.refuse
				if status == 0 {
					status = http.StatusInternalServerError
				}
				w.WriteHeader(status)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "insufficient balance"})
				return
			}
			w.WriteHeader(http.StatusCreated)
			created := map[string]any{"id": "dep-1", "app_name": "web", "hostname": "web.example"}
			for k, v := range a.created {
				created[k] = v
			}
			_ = json.NewEncoder(w).Encode(created)
		case strings.Contains(r.URL.Path, "/deployment-status/"):
			a.status(w, r)
		case strings.HasSuffix(r.URL.Path, "/status"):
			// The app-name status of the published CLI: whatever the app runs now.
			if a.legacy != nil {
				_ = json.NewEncoder(w).Encode(a.legacy)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"nomad_status": "running", "healthy": true})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (a *waitAPI) status(w http.ResponseWriter, r *http.Request) {
	n := a.polls
	a.polls++
	switch {
	case r.Method != http.MethodGet:
		http.Error(w, "read only", http.StatusMethodNotAllowed)
	case a.plain:
		http.Error(w, "404 page not found", http.StatusNotFound)
	case a.notFound:
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "deployment not found in this project"})
	case a.errs[n] != 0:
		w.WriteHeader(a.errs[n])
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "boom"})
	default:
		i := min(n, len(a.script)-1)
		_ = json.NewEncoder(w).Encode(a.script[i])
	}
}

func (a *waitAPI) pollCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.polls
}

// onlyReads fails the test if anything but a GET reached the API after the
// submission.
func (a *waitAPI) onlyReads(t *testing.T, allowedPosts int) {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	posts := 0
	for _, r := range a.requests {
		if !strings.HasPrefix(r, "GET ") {
			posts++
		}
		if strings.HasSuffix(r, "/status") && strings.Contains(r, "/deployments/") {
			t.Errorf("asked the app-name status, which can describe another deployment: %s", r)
		}
	}
	if posts != allowedPosts {
		t.Errorf("non-GET requests = %d, want %d: %v", posts, allowedPosts, a.requests)
	}
}

func runWaitCmd(t *testing.T, srv *httptest.Server, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	cmd := deploymentsWaitCmd(newTestDeps(srv))
	cmd.SetOut(&out)
	err := execCmd(t, cmd, args...)
	return out.String(), err
}

func TestWaitUnhealthyThenReady(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{script: []readinessAnswer{
		answer("starting", "waiting for the VM to be placed and started", ""),
		answer("unhealthy", "the app runs but its health check does not pass", "GET /healthz returned 404"),
		answer("unhealthy", "the app runs but its health check does not pass", "GET /healthz returned 404"),
		answer("unhealthy", "the app runs but its health check does not pass", "GET /healthz returned 404"),
		answer("ready", "the health check passes and it receives traffic", ""),
	}}
	srv := a.server(t)

	out, err := runWaitCmd(t, srv, "dep-1", "--project", "app")
	if err != nil {
		t.Fatalf("wait: %v\n%s", err, out)
	}
	// Changes are told once, not once per poll.
	if n := strings.Count(out, "unhealthy: GET /healthz returned 404"); n != 1 {
		t.Errorf("the failing check was reported %d times:\n%s", n, out)
	}
	for _, want := range []string{"starting: waiting for the VM", "ready: the health check passes", "dep-1"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if a.pollCount() != 5 {
		t.Errorf("polls = %d, want 5", a.pollCount())
	}
	a.onlyReads(t, 0)
}

func TestWaitStopsAtATerminalFailure(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{script: []readinessAnswer{
		answer("unhealthy", "the app runs but its health check does not pass", "GET /healthz returned 404"),
		answer("failed", "the rollout failed: Failed due to progress deadline", ""),
	}}
	out, err := runWaitCmd(t, a.server(t), "dep-1", "--project", "app", "--timeout", "10s")
	if err == nil {
		t.Fatalf("a failed deployment must exit non-zero:\n%s", out)
	}
	for _, want := range []string{"dep-1", "did not become ready", "progress deadline", "heroctl logs web --project app"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
	if a.pollCount() != 2 {
		t.Errorf("polls = %d: a terminal answer ends the wait", a.pollCount())
	}
}

func TestWaitTimesOutWithTheIDAndHowToResume(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{script: []readinessAnswer{answer("unhealthy", "the app runs but its health check does not pass", "GET /healthz returned 404")}}
	start := time.Now()
	_, err := runWaitCmd(t, a.server(t), "dep-1", "--project", "app", "--timeout", "150ms")
	if err == nil {
		t.Fatal("a timeout must exit non-zero")
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("took %s for a 150ms timeout", time.Since(start))
	}
	for _, want := range []string{"timed out after 150ms", "dep-1", "GET /healthz returned 404",
		"heroctl deployments wait dep-1 --project app", "heroctl logs web --project app"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
}

func TestWaitRejectsATimeoutThatCannotBeMet(t *testing.T) {
	a := &waitAPI{script: []readinessAnswer{answer("ready", "", "")}}
	srv := a.server(t)
	for _, v := range []string{"0", "0s", "-5m"} {
		_, err := runWaitCmd(t, srv, "dep-1", "--project", "app", "--timeout="+v)
		if err == nil || !strings.Contains(err.Error(), "--timeout must be greater than 0") {
			t.Errorf("--timeout=%s: err = %v", v, err)
		}
	}
	if a.pollCount() != 0 {
		t.Error("nothing is asked before the timeout is accepted")
	}
}

// The published CLI polled the app name, so a newer deploy of the same app made
// it report that one. A deployment that was replaced must end the wait, however
// healthy the app-name status looks (the fake says healthy).
func TestWaitNeverReportsSuccessForADeploymentThatWasReplaced(t *testing.T) {
	fastWaits(t)
	superseded := answer("superseded", "deployment dep-2 of the same app replaced it", "")
	superseded["superseded_by"] = "dep-2"
	a := &waitAPI{script: []readinessAnswer{answer("starting", "the VM runs", ""), superseded}}
	out, err := runWaitCmd(t, a.server(t), "dep-1", "--project", "app")
	if err == nil {
		t.Fatalf("a replaced deployment is not a success:\n%s", out)
	}
	if strings.Contains(out, "is ready") {
		t.Errorf("claimed ready:\n%s", out)
	}
	if !strings.Contains(err.Error(), "heroctl deployments wait dep-2 --project app") {
		t.Errorf("the error should point to the newer deployment: %v", err)
	}
	a.onlyReads(t, 0)
}

func TestWaitUnderTheWrongProjectFailsAtOnce(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{notFound: true}
	start := time.Now()
	_, err := runWaitCmd(t, a.server(t), "dep-1", "--project", "app", "--timeout", "30s")
	if err == nil {
		t.Fatal("expected an error")
	}
	if time.Since(start) > 3*time.Second || a.pollCount() != 1 {
		t.Errorf("a deployment that is not in the project is not worth retrying: %d polls in %s", a.pollCount(), time.Since(start))
	}
	for _, want := range []string{"dep-1", `project "app"`, "not found", "--project"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
}

func TestWaitAgainstAnAPIWithoutTheRoute(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{plain: true}
	_, err := runWaitCmd(t, a.server(t), "dep-1", "--project", "app", "--timeout", "30s")
	if err == nil || !strings.Contains(err.Error(), "cannot report the status of a deployment by ID") {
		t.Fatalf("err = %v", err)
	}
	if a.pollCount() != 1 {
		t.Errorf("polls = %d", a.pollCount())
	}
	// With only an ID there is no app to ask about, and the app-name status
	// could be about another deployment: it is never used here.
	a.onlyReads(t, 0)
}

func TestWaitKeepsGoingThroughTransientErrors(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{
		script: []readinessAnswer{answer("ready", "the health check passes and it receives traffic", "")},
		errs:   map[int]int{0: 500, 1: 502, 2: 500},
	}
	out, err := runWaitCmd(t, a.server(t), "dep-1", "--project", "app")
	if err != nil {
		t.Fatalf("wait: %v\n%s", err, out)
	}
	if !strings.Contains(out, "could not read the status") || !strings.Contains(out, "ready:") {
		t.Errorf("output:\n%s", out)
	}
	// The same trouble is not repeated line after line.
	if n := strings.Count(out, "could not read the status"); n > 2 {
		t.Errorf("reported %d times:\n%s", n, out)
	}
}

func TestWaitRepeatsAStateThatLastsAWhile(t *testing.T) {
	fastWaits(t)
	waitHeartbeat = 20 * time.Millisecond
	a := &waitAPI{script: []readinessAnswer{answer("starting", "the VM runs", "")}}
	out, _ := runWaitCmd(t, a.server(t), "dep-1", "--project", "app", "--timeout", "120ms")
	if !strings.Contains(out, "still starting") {
		t.Errorf("a long wait on one state should say it is still going:\n%s", out)
	}
}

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
