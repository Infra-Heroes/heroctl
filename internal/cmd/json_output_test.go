package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sort"
	"strings"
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
		if err := os.WriteFile("Dockerfile", []byte("FROM scratch\n"), 0o600); err != nil {
			t.Fatal(err)
		}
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
