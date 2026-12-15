package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

// ── helpers ──────────────────────────────────────────────────────────────────

// jsonRoot puts sub under a root that has the --json flag and the guard of the real
// root, so that a command built on its own can be run as "heroctl <sub> --json".
func jsonRoot(sub *cobra.Command) *cobra.Command {
	root := &cobra.Command{
		Use:          "heroctl",
		SilenceUsage: true, SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error { return checkJSONSupported(cmd) },
	}
	addJSONFlag(root)
	root.AddCommand(sub)
	return root
}

// cmdRun is what a command wrote to stdout and stderr, and how it ended.
type cmdRun struct {
	stdout, stderr string
	err            error
}

func runUnder(t *testing.T, ctx context.Context, sub *cobra.Command, stdin string, args ...string) cmdRun {
	t.Helper()
	root := jsonRoot(sub)
	var out, errOut syncBuffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetIn(strings.NewReader(stdin))
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	return cmdRun{stdout: out.String(), stderr: errOut.String(), err: err}
}

// oneJSON decodes stdout, which must hold exactly one JSON value and nothing else.
func oneJSON(t *testing.T, stdout string) any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%q", err, stdout)
	}
	if tok, err := dec.Token(); !errors.Is(err, io.EOF) {
		t.Fatalf("stdout holds more than one JSON value (next: %v, %v):\n%q", tok, err, stdout)
	}
	return v
}

func jsonObject(t *testing.T, stdout string) map[string]any {
	t.Helper()
	m, ok := oneJSON(t, stdout).(map[string]any)
	if !ok {
		t.Fatalf("stdout is not a JSON object:\n%s", stdout)
	}
	return m
}

func jsonArray(t *testing.T, stdout string) []any {
	t.Helper()
	a, ok := oneJSON(t, stdout).([]any)
	if !ok {
		t.Fatalf("stdout is not a JSON array:\n%s", stdout)
	}
	return a
}

// hasKeys fails unless the object has exactly these keys: a documented field must be
// there (null when unknown), and nothing else, such as the environment, may be.
func hasKeys(t *testing.T, m map[string]any, keys ...string) {
	t.Helper()
	var got []string
	for k := range m {
		got = append(got, k)
	}
	sort.Strings(got)
	want := append([]string(nil), keys...)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("keys differ\n got: %v\nwant: %v", got, want)
	}
}

// hasFields fails unless every field is present with exactly that value (numbers are
// float64, null is nil).
func hasFields(t *testing.T, m map[string]any, want map[string]any) {
	t.Helper()
	for k, w := range want {
		g, ok := m[k]
		if !ok {
			t.Errorf("field %q is missing", k)
			continue
		}
		if !reflect.DeepEqual(g, w) {
			t.Errorf("field %q = %#v, want %#v", k, g, w)
		}
	}
}

var waitKeys = []string{"deployment_id", "app_name", "project", "project_id", "status", "readiness", "ready", "terminal",
	"vm", "reason", "check", "failure", "superseded_by", "outcome", "resume_command"}

func withError(keys []string, failed bool, extra ...string) []string {
	out := append(append([]string(nil), keys...), extra...)
	if failed {
		out = append(out, "error")
	}
	return out
}

func mustContain(t *testing.T, what, got string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Errorf("%s lacks %q:\n%s", what, w, got)
		}
	}
}

func mustNotContain(t *testing.T, what, got string, unwanted ...string) {
	t.Helper()
	for _, w := range unwanted {
		if strings.Contains(got, w) {
			t.Errorf("%s has %q:\n%s", what, w, got)
		}
	}
}

const webToml = "[app]\nname = \"web\"\n\n[deploy]\ncpu = 1\nmemory_mb = 256\nport = 8080\nhealth_path = \"/healthz\"\n"

// deployRun runs "heroctl deploy" against the fake API in a directory with the given
// hero.toml. --image is given unless the args contain --build.
func deployRun(t *testing.T, ctx context.Context, srv *httptest.Server, stdin, toml string, args ...string) cmdRun {
	t.Helper()
	writeToml(t, toml)
	full := []string{"deploy", "--project", "app"}
	if len(args) > 0 && args[0] == "--build" {
		args = args[1:]
	} else {
		full = append(full, "--image", "docker.io/library/nginx:1.31")
	}
	return runUnder(t, ctx, deployCmd(newTestDeps(srv)), stdin, append(full, args...)...)
}

func ready() readinessAnswer {
	a := answer("ready", "the health check passes and it receives traffic", "")
	a["status"] = "running"
	return a
}

// ── deploy ───────────────────────────────────────────────────────────────────

func TestDeployJSON_ReadyIsOneResultOnStdoutAndTheRestOnStderr(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{
		script:  []readinessAnswer{answer("starting", "the VM runs", ""), ready()},
		created: map[string]any{"status": "pending"},
	}
	r := deployRun(t, context.Background(), a.server(t), "", webToml, "--yes", "--json")
	if r.err != nil {
		t.Fatalf("deploy: %v\n%s", r.err, r.stderr)
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, withError(waitKeys, false, "image", "url", "submitted", "staged", "next_url", "worker")...)
	hasFields(t, m, map[string]any{
		"deployment_id": "dep-1", "app_name": "web", "project": "app", "project_id": "proj-1",
		"status": "running", "readiness": "ready", "ready": true, "terminal": true,
		"vm": "running", "reason": "the health check passes and it receives traffic", "check": "GET /healthz",
		"failure": nil, "superseded_by": nil,
		"outcome": "ready", "resume_command": "heroctl deployments wait dep-1 --project app",
		"image": "docker.io/library/nginx:1.31", "url": "https://web.example", "submitted": true, "staged": false,
		"next_url": nil, "worker": false,
	})

	// Everything a person reads is on stderr, the ID first.
	mustContain(t, "stderr", r.stderr,
		"Deployment ID: dep-1. Resume the wait with: heroctl deployments wait dep-1 --project app",
		"Deploying image docker.io/library/nginx:1.31 without building.",
		`Deployment "web" submitted (deployment ID: dep-1)`, "starting: ", "ready: ", "URL: https://web.example")
	if i, j := strings.Index(r.stderr, "Deployment ID: dep-1."), strings.Index(r.stderr, "starting:"); i < 0 || j < i {
		t.Errorf("the resume line must come right after the submission, before the wait:\n%s", r.stderr)
	}
	a.onlyReads(t, 1)
}

func TestDeployJSON_TheEnvironmentIsNeverInTheResult(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{script: []readinessAnswer{ready()}}
	r := deployRun(t, context.Background(), a.server(t), "", webToml+"\n[env]\nPLAIN = \"hunter2\"\n", "--yes", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	mustNotContain(t, "stdout", r.stdout, "hunter2", "PLAIN", `"env"`)
}

func TestDeployJSON_TimeoutAfterSubmissionKeepsTheIDAndFails(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{
		script:  []readinessAnswer{answer("unhealthy", "the app runs but its health check does not pass", "GET /healthz returned 404")},
		created: map[string]any{"status": "pending"},
	}
	r := deployRun(t, context.Background(), a.server(t), "", webToml, "--yes", "--json", "--timeout", "150ms")
	if r.err == nil || !strings.Contains(r.err.Error(), "timed out after 150ms") {
		t.Fatalf("err = %v", r.err)
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, withError(waitKeys, true, "image", "url", "submitted", "staged", "next_url", "worker")...)
	hasFields(t, m, map[string]any{
		"deployment_id": "dep-1", "status": "pending", "readiness": "unhealthy", "ready": false, "terminal": false,
		"failure": "GET /healthz returned 404", "outcome": "timeout", "submitted": true,
		"resume_command": "heroctl deployments wait dep-1 --project app", "url": "https://web.example",
	})
	if e, _ := m["error"].(string); e != r.err.Error() {
		t.Errorf("error = %q, want the command's error %q", e, r.err)
	}
	// The same resume command is on stderr from the moment the ID was known.
	mustContain(t, "stderr", r.stderr, "Resume the wait with: heroctl deployments wait dep-1 --project app")
	a.onlyReads(t, 1)
}

func TestDeployJSON_ATerminalFailureIsNotReady(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{script: []readinessAnswer{answer("failed", "the rollout failed: progress deadline", "")}}
	r := deployRun(t, context.Background(), a.server(t), "", webToml, "--yes", "--json")
	if r.err == nil {
		t.Fatal("a failed deployment must exit non-zero")
	}
	m := jsonObject(t, r.stdout)
	hasFields(t, m, map[string]any{"outcome": "not_ready", "readiness": "failed", "ready": false, "terminal": true, "deployment_id": "dep-1", "submitted": true})
	if m["error"] == nil {
		t.Error("no error field")
	}
	mustNotContain(t, "stderr", r.stderr, "URL:")
}

func TestDeployJSON_InterruptedIsTold(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{script: []readinessAnswer{answer("starting", "the VM runs", "")}}
	srv := a.server(t)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for a.pollCount() < 2 {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	r := deployRun(t, ctx, srv, "", webToml, "--yes", "--json", "--timeout", "30s")
	if !errors.Is(r.err, errWaitInterrupted) {
		t.Fatalf("err = %v", r.err)
	}
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"outcome": "interrupted", "deployment_id": "dep-1", "readiness": "starting",
		"resume_command": "heroctl deployments wait dep-1 --project app"})
}

func TestDeployJSON_StageIsSubmittedNotWaitedFor(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{created: map[string]any{"next_url": "https://web--next.example", "status": "staged"}}
	r := deployRun(t, context.Background(), a.server(t), "", webToml, "--yes", "--json", "--stage")
	if r.err != nil {
		t.Fatal(r.err)
	}
	m := jsonObject(t, r.stdout)
	hasFields(t, m, map[string]any{"outcome": "submitted", "staged": true, "next_url": "https://web--next.example", "readiness": nil,
		"ready": false, "deployment_id": "dep-1", "status": "staged", "submitted": true})
	mustContain(t, "stderr", r.stderr, "Staged", "heroctl deployments promote web --project app")
	if a.pollCount() != 0 {
		t.Errorf("--stage polled %d times", a.pollCount())
	}
}

func TestDeployJSON_ARefusedSubmissionHasNoResult(t *testing.T) {
	a := &waitAPI{refuse: http.StatusPaymentRequired}
	r := deployRun(t, context.Background(), a.server(t), "", webToml, "--yes", "--json")
	if r.err == nil || !strings.Contains(r.err.Error(), "insufficient balance") {
		t.Fatalf("err = %v", r.err)
	}
	if r.stdout != "" {
		t.Errorf("nothing was submitted, so stdout must be empty, got %q", r.stdout)
	}
}

func TestDeployJSON_ABadHeroTomlHasNoResult(t *testing.T) {
	a := &waitAPI{}
	r := deployRun(t, context.Background(), a.server(t), "", "[app]\nname = \"web\"\nmemroy_mb = 3\n", "--yes", "--json")
	if r.err == nil || r.stdout != "" || a.posts != 0 {
		t.Fatalf("err = %v, stdout = %q, posts = %d", r.err, r.stdout, a.posts)
	}
}

func TestDeployJSON_JobsFailAfterReadyKeepsTheReadyResultWithTheError(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{script: []readinessAnswer{ready()}, failPost: 2}
	toml := webToml + "\n[[jobs]]\nname = \"cleanup\"\nschedule = \"0 3 * * *\"\ncommand = \"./cleanup\"\n"
	r := deployRun(t, context.Background(), a.server(t), "", toml, "--yes", "--json")
	if r.err == nil || !strings.Contains(r.err.Error(), `job "cleanup"`) {
		t.Fatalf("err = %v", r.err)
	}
	m := jsonObject(t, r.stdout)
	hasFields(t, m, map[string]any{"outcome": "ready", "ready": true, "readiness": "ready", "deployment_id": "dep-1"})
	if e, _ := m["error"].(string); !strings.Contains(e, `job "cleanup"`) {
		t.Errorf("error = %q", e)
	}
}

func TestDeployJSON_ReportsAWorkerAndAPrivateAppWithoutAURL(t *testing.T) {
	fastWaits(t)
	a := &waitAPI{script: []readinessAnswer{ready()}, created: map[string]any{"hostname": ""}}
	toml := "[app]\nname = \"web\"\n\n[deploy]\ncpu = 1\nmemory_mb = 256\nport = 8080\nprivate = true\nhealth_path = \"/healthz\"\n"
	r := deployRun(t, context.Background(), a.server(t), "", toml, "--yes", "--json")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.stderr)
	}
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"url": nil, "worker": false})
	mustNotContain(t, "stderr", r.stderr, "URL:")
}

func TestDeployJSON_AnOlderAPIFallsBackToTheAppStatus(t *testing.T) {
	fastWaits(t)
	t.Run("ready", func(t *testing.T) {
		a := &waitAPI{plain: true, legacy: map[string]any{"nomad_status": "running", "healthy": true, "serving_deployment_id": "dep-1"}}
		r := deployRun(t, context.Background(), a.server(t), "", webToml, "--yes", "--json")
		if r.err != nil {
			t.Fatalf("%v\n%s", r.err, r.stderr)
		}
		hasFields(t, jsonObject(t, r.stdout), map[string]any{"outcome": "ready", "ready": true, "readiness": nil, "vm": nil, "deployment_id": "dep-1"})
		mustContain(t, "stderr", r.stderr, "cannot report a deployment by ID yet")
	})
	t.Run("the platform went back", func(t *testing.T) {
		a := &waitAPI{plain: true, legacy: map[string]any{"nomad_status": "running", "healthy": true, "serving_deployment_id": "dep-0", "rollout_settled": true}}
		r := deployRun(t, context.Background(), a.server(t), "", webToml, "--yes", "--json")
		if r.err == nil {
			t.Fatal("a reverted deploy must fail")
		}
		hasFields(t, jsonObject(t, r.stdout), map[string]any{"outcome": "not_ready", "ready": false, "readiness": nil, "deployment_id": "dep-1"})
	})
	t.Run("timeout", func(t *testing.T) {
		a := &waitAPI{plain: true, legacy: map[string]any{"nomad_status": "running", "healthy": false}}
		r := deployRun(t, context.Background(), a.server(t), "", webToml, "--yes", "--json", "--timeout", "100ms")
		if r.err == nil {
			t.Fatal("a timeout must fail")
		}
		hasFields(t, jsonObject(t, r.stdout), map[string]any{"outcome": "timeout", "deployment_id": "dep-1"})
	})
}

// With a build, the container engine's output is progress too: stderr in JSON mode,
// stdout as always otherwise.
func TestDeployBuildOutputGoesWhereTheModeSays(t *testing.T) {
	fastWaits(t)
	origEngine, origLook := runEngine, lookPathFunc
	t.Cleanup(func() { runEngine, lookPathFunc = origEngine, origLook })
	lookPathFunc = func(string) (string, error) { return "/usr/bin/docker", nil }
	var calls []string
	runEngine = func(_ context.Context, out io.Writer, _, _ string, args ...string) error {
		calls = append(calls, args[0])
		_, _ = fmt.Fprintf(out, "engine says: %s\n", args[0])
		return nil
	}

	t.Run("json", func(t *testing.T) {
		calls = nil
		a := &waitAPI{script: []readinessAnswer{ready()}}
		r := deployRun(t, context.Background(), a.server(t), "", webToml, "--build", "--yes", "--json")
		if r.err != nil {
			t.Fatalf("%v\n%s", r.err, r.stderr)
		}
		if strings.Join(calls, ",") != "build,login,push" {
			t.Errorf("engine calls = %v", calls)
		}
		mustContain(t, "stderr", r.stderr, "Building ", "engine says: build", "Logging into registry", "Pushing ", "engine says: push")
		m := jsonObject(t, r.stdout) // nothing of the engine on stdout, or this would not parse
		if img, _ := m["image"].(string); !strings.Contains(img, "/org/app:") {
			t.Errorf("image = %q, want the built, pushed reference", img)
		}
		mustNotContain(t, "stdout", r.stdout, "engine says", "Building")
	})
	t.Run("text", func(t *testing.T) {
		calls = nil
		a := &waitAPI{script: []readinessAnswer{ready()}}
		r := deployRun(t, context.Background(), a.server(t), "", webToml, "--build", "--yes")
		if r.err != nil {
			t.Fatalf("%v\n%s", r.err, r.stderr)
		}
		mustContain(t, "stdout", r.stdout, "Building ", "engine says: build", "Pushing ", "URL: https://web.example", "ready: ")
		if r.stderr != "" {
			t.Errorf("the default output is on stdout, stderr has %q", r.stderr)
		}
		mustNotContain(t, "stdout", r.stdout, "Resume the wait with")
	})
}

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

// ── deployments list ─────────────────────────────────────────────────────────

func listRun(t *testing.T, l *listAPI, args ...string) cmdRun {
	t.Helper()
	srv := l.server(t)
	return runUnder(t, context.Background(), deploymentsCmd(newTestDeps(srv)), "", append([]string{"deployments", "list", "--project", "app"}, args...)...)
}

var listRowKeys = []string{"app_name", "deployment_id", "status", "url", "hostname", "service_scope", "image", "cpu", "memory_mb", "port",
	"replicas", "min_replicas", "max_replicas", "created_at"}

func TestListJSON_OneObjectPerApp(t *testing.T) {
	web := drow("w2", "web", "running")
	web["is_serving"], web["attempt_count"] = true, 4
	web["latest_attempt"] = map[string]any{"id": "w3", "status": "failed", "image": "img/web:w3", "created_at": "2026-12-02T10:00:00Z", "updated_at": "2026-12-02T10:05:00Z"}
	web["staged"] = map[string]any{"id": "w4", "status": "staged", "image": "img/web:w4", "created_at": "2026-12-03T10:00:00Z", "next_url": "https://web--next.example"}
	web["env"] = map[string]any{"PLAIN": "hunter2"}
	priv := drow("p1", "db", "running")
	priv["hostname"], priv["service_scope"] = "", "internal"
	priv["is_serving"], priv["attempt_count"] = true, 1
	r := listRun(t, &listAPI{perApp: []map[string]any{priv, web}}, "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	mustNotContain(t, "stdout", r.stdout, "hunter2", `"env"`)
	rows := jsonArray(t, r.stdout)
	if len(rows) != 2 {
		t.Fatalf("rows = %d", len(rows))
	}
	db, w := rows[0].(map[string]any), rows[1].(map[string]any)
	hasKeys(t, w, append([]string{"is_serving", "attempt_count", "latest_attempt", "staged"}, listRowKeys...)...)
	hasFields(t, w, map[string]any{
		"app_name": "web", "deployment_id": "w2", "status": "running", "is_serving": true, "url": "https://web.example", "hostname": "web.example",
		"service_scope": "public", "image": "img/web:w2", "cpu": float64(1), "memory_mb": float64(256), "port": float64(80),
		"replicas": float64(1), "min_replicas": float64(1), "max_replicas": float64(1), "created_at": "2026-12-01T10:00:00Z", "attempt_count": float64(4),
		"latest_attempt": map[string]any{"deployment_id": "w3", "status": "failed", "image": "img/web:w3", "created_at": "2026-12-02T10:00:00Z", "updated_at": "2026-12-02T10:05:00Z"},
		"staged":         map[string]any{"deployment_id": "w4", "status": "staged", "image": "img/web:w4", "created_at": "2026-12-03T10:00:00Z", "next_url": "https://web--next.example"},
	})
	// A private app has no hostname: no URL, not an invented one.
	hasFields(t, db, map[string]any{"app_name": "db", "url": nil, "hostname": nil, "service_scope": "internal", "latest_attempt": nil, "staged": nil})
	if r.stderr != "" {
		t.Errorf("stderr = %q", r.stderr)
	}
}

func TestListJSON_AnEmptyProjectIsAnEmptyArray(t *testing.T) {
	for _, args := range [][]string{{"--json"}, {"--json", "--history"}} {
		r := listRun(t, &listAPI{perApp: []map[string]any{}, history: []map[string]any{}}, args...)
		if r.err != nil {
			t.Fatal(r.err)
		}
		if got := jsonArray(t, r.stdout); len(got) != 0 {
			t.Errorf("%v: %v", args, got)
		}
		if strings.TrimSpace(r.stdout) != "[]" {
			t.Errorf("%v: stdout = %q, want []", args, r.stdout)
		}
		mustNotContain(t, "stdout", r.stdout, "No deployments")
	}
}

func TestListJSON_HistoryIsEveryAttempt(t *testing.T) {
	r := listRun(t, &listAPI{history: attempts()}, "--json", "--history")
	if r.err != nil {
		t.Fatal(r.err)
	}
	rows := jsonArray(t, r.stdout)
	if len(rows) != 6 {
		t.Fatalf("rows = %d, want every attempt", len(rows))
	}
	first := rows[0].(map[string]any)
	hasKeys(t, first, listRowKeys...)
	hasFields(t, first, map[string]any{"app_name": "web", "deployment_id": "w1", "status": "stopped", "url": "https://web.example"})
	if _, has := first["is_serving"]; has {
		t.Error("a history row has no is_serving")
	}
}

func TestListTextOutputStaysOnStdout(t *testing.T) {
	l := &listAPI{perApp: perAppView()}
	r := listRun(t, l)
	if r.err != nil {
		t.Fatal(r.err)
	}
	mustContain(t, "stdout", r.stdout, "APP", "NOTES", "web", "jobs", "--history")
	if r.stderr != "" {
		t.Errorf("stderr = %q", r.stderr)
	}
	r = listRun(t, &listAPI{perApp: []map[string]any{}})
	if r.stdout != "No deployments for this project.\n" {
		t.Errorf("stdout = %q", r.stdout)
	}
	r = listRun(t, &listAPI{history: attempts()}, "--history")
	mustContain(t, "stdout", r.stdout, "APP", "STATUS", "REPLICAS", "web")
}

// ── deployments get ──────────────────────────────────────────────────────────

var getKeys = []string{"app_name", "project", "serving", "deployment_id", "live_revision_id", "live_revision_reason", "status",
	"vm", "readiness", "ready", "terminal", "reason", "check", "failure", "readiness_error", "healthy",
	"url", "hostname", "service_scope", "image", "cpu", "memory_mb", "port", "replicas", "min_replicas", "max_replicas",
	"health_path", "health_check_type", "labels", "created_at", "logs_command", "latest_attempt", "staged"}

func getJSON(t *testing.T, d *detailAPI) (cmdRun, map[string]any) {
	t.Helper()
	srv := d.server(t)
	r := runUnder(t, context.Background(), deploymentsCmd(newTestDeps(srv)), "", "deployments", "get", "web", "--project", "app", "--json")
	if r.err != nil {
		t.Fatalf("get: %v\n%s", r.err, r.stderr)
	}
	return r, jsonObject(t, r.stdout)
}

func TestGetJSON_TheServingDeploymentWithANewerAttemptAndAStagedVersion(t *testing.T) {
	live := "01a1d9e6-aaaa-7000-8000-00000000a1b2"
	d := &detailAPI{
		detail: map[string]any{
			"id": "w3", "app_name": "web", "status": "failed", "image": "img/web:w3", "hostname": "web.example", "service_scope": "public",
			"replicas": 1, "min_replicas": 1, "max_replicas": 3, "labels": map[string]any{"team": "shop"},
			"env":            map[string]any{"PLAIN": "hunter2"},
			"serving":        map[string]any{"id": "w2", "status": "running", "image": "img/web:w2", "created_at": "2026-12-01T10:00:00Z", "cpu": 2, "memory_mb": 512, "replicas": 2, "port": 8080, "health_path": "/healthz", "health_check_type": "http", "live_revision_id": live},
			"latest_attempt": map[string]any{"id": "w3", "status": "failed", "image": "img/web:w3", "created_at": "2026-12-02T10:00:00Z"},
			"staged":         map[string]any{"id": "w4", "status": "staged", "image": "img/web:w4", "created_at": "2026-12-03T10:00:00Z", "next_url": "https://web--next.example"},
		},
		readiness: map[string]map[string]any{
			"w2": {"readiness": "ready", "ready": true, "terminal": true, "vm": "running", "check": "GET /healthz"},
			"w3": {"readiness": "failed", "terminal": true},
		},
	}
	r, m := getJSON(t, d)
	hasKeys(t, m, getKeys...)
	hasFields(t, m, map[string]any{
		"app_name": "web", "project": "app", "serving": true, "deployment_id": "w2", "live_revision_id": live, "live_revision_reason": nil,
		"status": "running", "vm": "running", "readiness": "ready", "ready": true, "terminal": true, "reason": nil, "check": "GET /healthz", "failure": nil,
		"readiness_error": nil, "healthy": nil,
		"url": "https://web.example", "hostname": "web.example", "service_scope": "public", "image": "img/web:w2",
		"cpu": float64(2), "memory_mb": float64(512), "port": float64(8080), "replicas": float64(2), "min_replicas": float64(1), "max_replicas": float64(3),
		"health_path": "/healthz", "health_check_type": "http", "labels": map[string]any{"team": "shop"}, "created_at": "2026-12-01T10:00:00Z",
		"logs_command":   "heroctl logs web --project app",
		"latest_attempt": map[string]any{"deployment_id": "w3", "status": "failed", "image": "img/web:w3", "created_at": "2026-12-02T10:00:00Z", "readiness": "failed"},
		"staged":         map[string]any{"deployment_id": "w4", "status": "staged", "image": "img/web:w4", "created_at": "2026-12-03T10:00:00Z", "next_url": "https://web--next.example"},
	})
	mustNotContain(t, "stdout", r.stdout, "hunter2", `"env"`)
}

func TestGetJSON_NothingServesShowsTheLatestAttempt(t *testing.T) {
	d := &detailAPI{
		detail: map[string]any{"id": "w3", "app_name": "web", "status": "failed", "image": "img/web:w3", "serving": nil,
			"latest_attempt": map[string]any{"id": "w3", "status": "failed", "image": "img/web:w3", "created_at": "2026-12-02T10:00:00Z"}},
		readiness: map[string]map[string]any{"w3": {"readiness": "failed", "terminal": true, "vm": "none", "reason": "the rollout failed"}},
	}
	_, m := getJSON(t, d)
	hasFields(t, m, map[string]any{"serving": false, "deployment_id": "w3", "live_revision_id": nil, "readiness": "failed", "reason": "the rollout failed",
		"latest_attempt": nil, "labels": map[string]any{}, "url": nil, "hostname": nil, "service_scope": "public", "health_path": nil})
}

func TestGetJSON_AnAPIThatDoesNotSayWhatServesIsNull(t *testing.T) {
	_, m := getJSON(t, &detailAPI{detail: map[string]any{"id": "w1", "app_name": "web", "status": "running"}})
	hasFields(t, m, map[string]any{"serving": nil, "deployment_id": "w1", "live_revision_id": nil})
}

func TestGetJSON_ReadinessThatCannotBeReadIsNullWithTheReason(t *testing.T) {
	t.Run("the health flag only", func(t *testing.T) {
		srv := getAPI{byID: 0, legacy: map[string]any{"nomad_status": "running", "healthy": true}}.server(t)
		r := runUnder(t, context.Background(), deploymentsCmd(newTestDeps(srv)), "", "deployments", "get", "web", "--project", "app", "--json")
		if r.err != nil {
			t.Fatal(r.err)
		}
		m := jsonObject(t, r.stdout)
		hasKeys(t, m, getKeys...)
		hasFields(t, m, map[string]any{"vm": nil, "readiness": nil, "ready": nil, "terminal": nil, "reason": nil, "check": nil, "failure": nil, "healthy": true})
		if e, _ := m["readiness_error"].(string); e == "" {
			t.Error("readiness_error should say why")
		}
		mustNotContain(t, "stdout", r.stdout, "unknown", "not ready")
	})
	t.Run("nothing at all", func(t *testing.T) {
		srv := getAPI{byID: 0}.server(t)
		r := runUnder(t, context.Background(), deploymentsCmd(newTestDeps(srv)), "", "deployments", "get", "web", "--project", "app", "--json")
		if r.err != nil {
			t.Fatal(r.err)
		}
		m := jsonObject(t, r.stdout)
		hasFields(t, m, map[string]any{"readiness": nil, "healthy": nil})
		if e, _ := m["readiness_error"].(string); e == "" {
			t.Error("readiness_error should say why")
		}
		mustNotContain(t, "stdout", r.stdout, `"unknown"`)
	})
}

func TestGetJSON_ANotFoundAppHasNoResult(t *testing.T) {
	srv := getAPI{byID: 200}.server(t)
	r := runUnder(t, context.Background(), deploymentsCmd(newTestDeps(srv)), "", "deployments", "get", "ghost", "--project", "app", "--json")
	if r.err == nil || r.stdout != "" {
		t.Fatalf("err = %v, stdout = %q", r.err, r.stdout)
	}
}

// ── deployments revisions ────────────────────────────────────────────────────

var revisionsKeys = []string{"app_name", "project", "total", "live_revision_id", "live_revision_reason", "previous_live_revision_id",
	"previous_live_revision_reason", "serving_deployment_id", "revisions"}

func revisionsRun(t *testing.T, srv *httptest.Server, args ...string) cmdRun {
	t.Helper()
	return runUnder(t, context.Background(), deploymentsCmd(newTestDeps(srv)), "", append([]string{"deployments", "revisions", "web", "--project", "app"}, args...)...)
}

func TestRevisionsJSON_AnObjectWithTheListUnderRevisions(t *testing.T) {
	port, path, kind := int32(80), "/index.html", "http"
	rs := revs()
	rs[2].RuntimeCaptured, rs[2].Port, rs[2].HealthPath, rs[2].HealthCheckType = true, &port, &path, &kind
	rs[2].CreatedBy, rs[2].CreatedAt = "sascha", "2026-12-01T10:00:00Z"
	dep := "dep-1"
	rs[0].DeploymentID = &dep
	s := &revisionServer{revs: rs, extra: liveInfo(rbTarget, "")}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	r := revisionsRun(t, srv, "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, revisionsKeys...)
	hasFields(t, m, map[string]any{"app_name": "web", "project": "app", "total": float64(3), "live_revision_id": rbLive, "live_revision_reason": nil,
		"previous_live_revision_id": rbTarget, "previous_live_revision_reason": nil, "serving_deployment_id": "dep-1"})
	list := m["revisions"].([]any)
	if len(list) != 3 {
		t.Fatalf("revisions = %d", len(list))
	}
	first, last := list[0].(map[string]any), list[2].(map[string]any)
	revKeys := []string{"revision_id", "deployment_id", "image", "cpu", "memory_mb", "replicas", "live", "created_by", "created_at",
		"runtime_captured", "port", "health_path", "health_check_type", "health_check_port"}
	hasKeys(t, first, revKeys...)
	hasKeys(t, last, revKeys...)
	hasFields(t, first, map[string]any{"revision_id": rbLive, "deployment_id": "dep-1", "image": "api.example/org/proj:3", "cpu": float64(1), "memory_mb": float64(256),
		"replicas": float64(1), "live": true, "created_by": nil, "created_at": nil, "runtime_captured": false, "port": nil, "health_path": nil,
		"health_check_type": nil, "health_check_port": nil})
	hasFields(t, last, map[string]any{"revision_id": rbTarget, "deployment_id": nil, "live": false, "created_by": "sascha", "created_at": "2026-12-01T10:00:00Z",
		"runtime_captured": true, "port": float64(80), "health_path": "/index.html", "health_check_type": "http", "health_check_port": nil})
	if r.stderr != "" {
		t.Errorf("stderr = %q", r.stderr)
	}
}

func TestRevisionsJSONEdgeCases(t *testing.T) {
	t.Run("none yet", func(t *testing.T) {
		s := &revisionServer{revs: nil}
		s.revs = revs()[:0]
		srv := newRevisionServer(t, s)
		defer srv.Close()
		r := revisionsRun(t, srv, "--json")
		if r.err != nil {
			t.Fatal(r.err)
		}
		m := jsonObject(t, r.stdout)
		hasKeys(t, m, revisionsKeys...)
		hasFields(t, m, map[string]any{"total": float64(0), "revisions": []any{}})
		mustNotContain(t, "output", r.stdout+r.stderr, "no revisions yet")
	})
	t.Run("an older API does not say what is live", func(t *testing.T) {
		srv := newRevisionServer(t, &revisionServer{})
		defer srv.Close()
		r := revisionsRun(t, srv, "--json")
		if r.err != nil {
			t.Fatal(r.err)
		}
		hasFields(t, jsonObject(t, r.stdout), map[string]any{"live_revision_id": nil, "live_revision_reason": nil, "previous_live_revision_id": nil,
			"previous_live_revision_reason": nil, "serving_deployment_id": nil})
	})
	t.Run("the reasons are passed on", func(t *testing.T) {
		s := &revisionServer{extra: map[string]any{"live_revision_id": nil, "live_revision_reason": "no revision was recorded", "previous_live_revision_id": nil,
			"previous_live_revision_reason": "none served before"}}
		srv := newRevisionServer(t, s)
		defer srv.Close()
		r := revisionsRun(t, srv, "--json")
		if r.err != nil {
			t.Fatal(r.err)
		}
		hasFields(t, jsonObject(t, r.stdout), map[string]any{"live_revision_id": nil, "live_revision_reason": "no revision was recorded",
			"previous_live_revision_id": nil, "previous_live_revision_reason": "none served before"})
	})
	t.Run("an unknown app has no result", func(t *testing.T) {
		srv := newRevisionServer(t, &revisionServer{})
		defer srv.Close()
		r := runUnder(t, context.Background(), deploymentsCmd(newTestDeps(srv)), "", "deployments", "revisions", "ghost", "--project", "app", "--json")
		if r.err == nil || r.stdout != "" {
			t.Fatalf("err = %v, stdout = %q", r.err, r.stdout)
		}
	})
}

func TestRevisionsTextOutputStaysOnStdout(t *testing.T) {
	s := &revisionServer{extra: liveInfo(rbTarget, "")}
	srv := newRevisionServer(t, s)
	defer srv.Close()
	r := revisionsRun(t, srv)
	if r.err != nil {
		t.Fatal(r.err)
	}
	mustContain(t, "stdout", r.stdout, "REVISION", "a1b2", "Live revision: "+rbLive, "Rollback without a revision goes to: 0000e5d4")
	if r.stderr != "" {
		t.Errorf("stderr = %q", r.stderr)
	}
	empty := &revisionServer{}
	empty.revs = revs()[:0]
	srv2 := newRevisionServer(t, empty)
	defer srv2.Close()
	if r := revisionsRun(t, srv2); r.stdout != "web has no revisions yet.\n" {
		t.Errorf("stdout = %q", r.stdout)
	}
}

func TestGetTextOutputStaysOnStdout(t *testing.T) {
	srv := getAPI{byID: 200, body: map[string]any{"readiness": "ready", "ready": true, "terminal": true, "vm": "running", "check": "GET /healthz"}}.server(t)
	r := runUnder(t, context.Background(), deploymentsCmd(newTestDeps(srv)), "", "deployments", "get", "web", "--project", "app")
	if r.err != nil {
		t.Fatal(r.err)
	}
	mustContain(t, "stdout", r.stdout, "App:       web", "ID:        dep-1", "Readiness: ready", "Hostname:  web.example")
	if r.stderr != "" || strings.HasPrefix(strings.TrimSpace(r.stdout), "{") {
		t.Errorf("stdout:\n%s\nstderr: %q", r.stdout, r.stderr)
	}
}

// ── --json on commands that do not support it ────────────────────────────────

func TestJSONOnAnUnsupportedCommandIsRefusedBeforeAnything(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	t.Setenv("HERO_API_URL", srv.URL)
	t.Setenv("HERO_TOKEN", "t")
	for _, tc := range []struct {
		path string
		args []string
	}{
		{"heroctl projects list", []string{"projects", "list", "--json"}},
		{"heroctl deployments stop", []string{"deployments", "stop", "web", "--project", "p", "--json"}},
		{"heroctl deployments delete", []string{"deployments", "delete", "web", "--project", "p", "--yes", "--json"}},
		{"heroctl version", []string{"version", "--json"}},
	} {
		root := newRootCmd()
		var out, errOut syncBuffer
		root.SetOut(&out)
		root.SetErr(&errOut)
		root.SetArgs(tc.args)
		err := root.ExecuteContext(context.Background())
		if err == nil || err.Error() != tc.path+" does not support --json yet" {
			t.Errorf("%v: err = %v, want %q", tc.args, err, tc.path+" does not support --json yet")
		}
		if out.String() != "" {
			t.Errorf("%v: stdout = %q", tc.args, out.String())
		}
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("%d requests reached the API", n)
	}
}

// jsonPending lists the commands that neither support --json nor are a permanent
// exception, because they are not converted yet (parts b and c of the package).
// The list only shrinks: converting a command, or making it an exception, must
// take it off, and the test says so. Sorted by command path.
var jsonPending = []string{
	"heroctl accept-invite",
	"heroctl agents approval",
	"heroctl agents budget list",
	"heroctl agents budget rm",
	"heroctl agents budget set",
	"heroctl agents kill",
	"heroctl agents unblock",
	"heroctl approvals approve",
	"heroctl approvals deny",
	"heroctl approvals get",
	"heroctl approvals list",
	"heroctl audit",
	"heroctl balance",
	"heroctl balance ledger",
	"heroctl balance payments",
	"heroctl balance topup",
	"heroctl billing",
	"heroctl billing set",
	"heroctl ci github",
	"heroctl db destroy",
	"heroctl db list",
	"heroctl deployments alerts delete",
	"heroctl deployments alerts list",
	"heroctl deployments alerts set",
	"heroctl deployments console-access",
	"heroctl deployments delete",
	"heroctl deployments discard",
	"heroctl deployments env list",
	"heroctl deployments env set",
	"heroctl deployments env unset",
	"heroctl deployments events",
	"heroctl deployments metrics",
	"heroctl deployments promote",
	"heroctl deployments restart",
	"heroctl deployments schedule",
	"heroctl deployments staged",
	"heroctl deployments start",
	"heroctl deployments stop",
	"heroctl deployments update",
	"heroctl domains challenge",
	"heroctl domains list",
	"heroctl domains verify",
	"heroctl init",
	"heroctl jobs list",
	"heroctl jobs run",
	"heroctl jobs runs",
	"heroctl members invitations list",
	"heroctl members invitations revoke",
	"heroctl members invite",
	"heroctl members list",
	"heroctl members remove",
	"heroctl members set-role",
	"heroctl members transfer-owner",
	"heroctl network add",
	"heroctl network remove",
	"heroctl network set",
	"heroctl network show",
	"heroctl notifications add",
	"heroctl notifications delete",
	"heroctl notifications list",
	"heroctl notifications test",
	"heroctl orgs",
	"heroctl orgs list",
	"heroctl orgs set-limits",
	"heroctl orgs switch",
	"heroctl preview delete",
	"heroctl pricing",
	"heroctl projects",
	"heroctl projects create",
	"heroctl projects delete",
	"heroctl projects get",
	"heroctl projects list",
	"heroctl projects members add",
	"heroctl projects members list",
	"heroctl projects members remove",
	"heroctl sandbox create",
	"heroctl sandbox delete",
	"heroctl sandbox list",
	"heroctl sandbox reset",
	"heroctl sandbox start",
	"heroctl sandbox stop",
	"heroctl secrets delete",
	"heroctl secrets list",
	"heroctl secrets set",
	"heroctl teams add",
	"heroctl teams create",
	"heroctl teams delete",
	"heroctl teams grant",
	"heroctl teams list",
	"heroctl teams remove",
	"heroctl teams revoke",
	"heroctl tokens create",
	"heroctl tokens delete",
	"heroctl tokens list",
	"heroctl tokens revoke-agent",
	"heroctl validate",
	"heroctl version",
	"heroctl volumes cp",
	"heroctl volumes create",
	"heroctl volumes destroy",
	"heroctl volumes list",
	"heroctl volumes ls",
	"heroctl volumes resize",
	"heroctl volumes rm",
	"heroctl volumes snapshots create",
	"heroctl volumes snapshots delete",
	"heroctl volumes snapshots list",
	"heroctl volumes snapshots restore",
	"heroctl volumes snapshots schedule",
	"heroctl workspace create",
	"heroctl workspace current",
	"heroctl workspace delete",
	"heroctl workspace list",
	"heroctl workspace set",
	"heroctl workspace use",
}

// checkJSONTree walks the tree under root and reports every runnable command (the
// root and hidden ones included) that is not accounted for: it must support --json,
// be a permanent exception, or be listed as pending. It also reports a command that
// is both marked and an exception, a pending entry that is marked or an exception
// now, and a pending entry that is not a command any more.
func checkJSONTree(root *cobra.Command, pending []string) []string {
	var problems []string
	inPending := map[string]bool{}
	for _, p := range pending {
		inPending[p] = true
	}
	seen := map[string]bool{}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		path := c.CommandPath()
		if c.Runnable() {
			seen[path] = true
			marked, exception := supportsJSON(c), jsonException(c) != ""
			switch {
			case marked && exception:
				problems = append(problems, path+" is marked as supporting --json and as an exception")
			case (marked || exception) && inPending[path]:
				problems = append(problems, path+" is converted or an exception now: take it off the pending list")
			case !marked && !exception && !inPending[path]:
				problems = append(problems, path+" neither supports --json nor is a listed exception")
			}
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	for _, p := range pending {
		if !seen[p] {
			problems = append(problems, p+" is on the pending list but is not a runnable command")
		}
	}
	sort.Strings(problems)
	return problems
}

func TestEveryCommandSupportsJSONOrIsAnException(t *testing.T) {
	root := newRootCmd()
	if !sort.StringsAreSorted(jsonPending) {
		t.Error("jsonPending is not sorted")
	}
	for _, p := range checkJSONTree(root, jsonPending) {
		t.Error(p)
	}
	if f := root.PersistentFlags().Lookup("json"); f == nil || f.Value.Type() != "bool" {
		t.Errorf("no persistent --json flag on the root: %+v", f)
	}
}

func TestTheJSONTreeCheckFailsForACommandThatIsNeitherMarkedNorAnException(t *testing.T) {
	build := func() (root, marked, excepted, plain, container *cobra.Command) {
		run := func(*cobra.Command, []string) error { return nil }
		root = &cobra.Command{Use: "heroctl", RunE: run}
		marked = &cobra.Command{Use: "marked", RunE: run}
		excepted = &cobra.Command{Use: "excepted", RunE: run}
		plain = &cobra.Command{Use: "plain", RunE: run}
		container = &cobra.Command{Use: "group"} // not runnable: needs nothing
		markJSON(marked)
		markNoJSON(excepted, "it is interactive")
		markNoJSON(root, "it starts the interactive TUI")
		container.AddCommand(&cobra.Command{Use: "inner", Hidden: true, RunE: run})
		root.AddCommand(marked, excepted, plain, container)
		return
	}
	root, _, _, _, _ := build()
	got := checkJSONTree(root, nil)
	want := []string{"heroctl group inner neither supports --json nor is a listed exception", "heroctl plain neither supports --json nor is a listed exception"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("problems = %q, want %q", got, want)
	}
	if got := checkJSONTree(root, []string{"heroctl group inner", "heroctl plain"}); len(got) != 0 {
		t.Errorf("with both listed: %q", got)
	}
	// The list must shrink: a pending entry that is marked, an exception or gone is an error.
	got = checkJSONTree(root, []string{"heroctl group inner", "heroctl plain", "heroctl marked", "heroctl excepted", "heroctl gone", "heroctl group"})
	want = []string{
		"heroctl excepted is converted or an exception now: take it off the pending list",
		"heroctl gone is on the pending list but is not a runnable command",
		"heroctl group is on the pending list but is not a runnable command",
		"heroctl marked is converted or an exception now: take it off the pending list",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("problems = %q, want %q", got, want)
	}
	// Both marks on one command is a mistake.
	_, marked, _, _, _ := build()
	markNoJSON(marked, "x")
	root2 := &cobra.Command{Use: "heroctl", RunE: func(*cobra.Command, []string) error { return nil }}
	markNoJSON(root2, "x")
	root2.AddCommand(marked)
	got = checkJSONTree(root2, nil)
	if len(got) != 1 || !strings.Contains(got[0], "marked as supporting --json and as an exception") {
		t.Errorf("problems = %q", got)
	}
}

func TestTheRootHelpListsTheExceptionsThatAreMarked(t *testing.T) {
	root := newRootCmd()
	annotated := map[string]string{} // short name -> reason
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if r := jsonException(c); r != "" {
			name := strings.TrimPrefix(c.CommandPath(), "heroctl ")
			if c == root {
				name = rootName
			}
			annotated[name] = r
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	listed := map[string]string{}
	for _, line := range strings.Split(root.Long, "\n") {
		if !strings.HasPrefix(line, "  ") {
			continue
		}
		names, reason, ok := strings.Cut(strings.TrimSpace(line), ": ")
		if !ok {
			t.Fatalf("help line %q has no reason", line)
		}
		for _, n := range strings.Split(names, ", ") {
			listed[n] = reason
		}
	}
	if !reflect.DeepEqual(listed, annotated) {
		t.Errorf("the root help lists\n %v\nthe marked exceptions are\n %v", listed, annotated)
	}
	if len(annotated) != 10 {
		t.Errorf("%d exceptions: %v", len(annotated), annotated)
	}
	mustContain(t, "root help", root.Long, "--json", "stdout")
}

func TestJSONOnAnExceptionNamesTheReasonAndSendsNothing(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	t.Setenv("HERO_API_URL", srv.URL)
	t.Setenv("HERO_TOKEN", "t")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"logs", "web", "--project", "p", "--json"}, "heroctl logs does not support --json: it passes the app's log lines through as they come"},
		{[]string{"logs", "web", "--project", "p", "-f", "--json"}, "heroctl logs does not support --json: it passes the app's log lines through as they come"},
		{[]string{"--json"}, "heroctl does not support --json: it starts the interactive TUI"},
		{[]string{"tui", "--json"}, "heroctl tui does not support --json: it starts the interactive TUI"},
		{[]string{"console", "web", "--project", "p", "--json"}, "heroctl console does not support --json: it opens an interactive session"},
		{[]string{"sandbox", "exec", "dev", "--project", "p", "--json", "--", "ls"}, "heroctl sandbox exec does not support --json: it prints the output of the command it runs"},
		{[]string{"login", "--json"}, "heroctl login does not support --json: it is interactive"},
		{[]string{"mcp", "--json"}, "heroctl mcp does not support --json: it speaks the MCP protocol on stdin and stdout"},
	} {
		root := newRootCmd()
		var out, errOut syncBuffer
		root.SetOut(&out)
		root.SetErr(&errOut)
		root.SetArgs(tc.args)
		err := root.ExecuteContext(context.Background())
		if err == nil || err.Error() != tc.want {
			t.Errorf("%v: err = %v, want %q", tc.args, err, tc.want)
		}
		if out.String() != "" {
			t.Errorf("%v: stdout = %q", tc.args, out.String())
		}
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("%d requests reached the API", n)
	}
}
