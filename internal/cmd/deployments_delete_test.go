package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

const deleteURL = "/api/v1/projects/proj-42/deployments/web"

// deleteAPI serves a project list with one project (name "shop", id "proj-42") and
// records every request, the project lookup included.
func deleteAPI(t *testing.T) (*httptest.Server, func() []sandboxCall) {
	t.Helper()
	var mu sync.Mutex
	var calls []sandboxCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, sandboxCall{method: r.Method, path: r.URL.Path})
		mu.Unlock()
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects" {
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "proj-42", "name": "shop"}})
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []sandboxCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]sandboxCall(nil), calls...)
	}
}

func deletes(calls []sandboxCall) []sandboxCall {
	var out []sandboxCall
	for _, c := range calls {
		if c.method == http.MethodDelete {
			out = append(out, c)
		}
	}
	return out
}

// runDeploymentsDelete runs "deployments delete" with the given stdin and returns what it
// wrote to its stdout and to its stderr (where the confirm prompt and "Aborted." go). The
// process's own stdout must stay empty.
func runDeploymentsDelete(t *testing.T, srv *httptest.Server, stdin string, args ...string) (out, stderr string, err error) {
	t.Helper()
	r, w, perr := os.Pipe()
	if perr != nil {
		t.Fatal(perr)
	}
	oldStdout := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()

	c := deploymentsCmd(newTestDeps(srv))
	var outBuf, errBuf syncBuffer
	c.SetIn(strings.NewReader(stdin))
	c.SetOut(&outBuf)
	c.SetErr(&errBuf)
	c.SilenceUsage, c.SilenceErrors = true, true
	c.SetArgs(append([]string{"delete"}, args...))
	err = c.ExecuteContext(context.Background())

	os.Stdout = oldStdout
	_ = w.Close()
	if procStdout := <-done; procStdout != "" {
		t.Errorf("the process's stdout is not for prompts, got %q", procStdout)
	}
	_ = r.Close()
	return outBuf.String(), errBuf.String(), err
}

func TestDeploymentsDelete_TerminalAnswers(t *testing.T) {
	for _, tc := range []struct {
		name, stdin string
		deleted     bool
	}{
		{"y", "y\n", true},
		{"yes", "yes\n", true},
		{"upper Y", "Y\n", true},
		{"upper YES", "YES\n", true},
		{"n", "n\n", false},
		{"no", "no\n", false},
		{"plain Enter", "\n", false},
		{"EOF on a terminal", "", false},
		{"something else", "sure\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setTTY(t, true)
			srv, calls := deleteAPI(t)
			out, stderr, err := runDeploymentsDelete(t, srv, tc.stdin, "web", "--project", "shop")
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			d := deletes(calls())
			if tc.deleted {
				if len(d) != 1 || d[0].path != deleteURL {
					t.Fatalf("deletes = %+v, want one to %s", d, deleteURL)
				}
				if !strings.Contains(out, "Deployment web deleted.") {
					t.Errorf("out = %q", out)
				}
				return
			}
			if len(d) != 0 {
				t.Fatalf("deletes = %+v, want none", d)
			}
			if !strings.Contains(stderr, "Aborted") || strings.Contains(out, "Aborted") {
				t.Errorf("stdout = %q, stderr = %q, want Aborted on stderr only", out, stderr)
			}
		})
	}
}

func TestDeploymentsDelete_PromptNamesAppProjectAndEffect(t *testing.T) {
	setTTY(t, true)
	srv, _ := deleteAPI(t)
	out, prompt, err := runDeploymentsDelete(t, srv, "n\n", "web", "--project", "shop")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`app "web"`, `project "shop"`, "stops it", "all its deployments", "in the trash for 7 days", "volumes are kept", "still billed", "heroctl volumes destroy", "[y/N]"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt %q lacks %q", prompt, want)
		}
	}
	if out != "" {
		t.Errorf("the prompt belongs on stderr, stdout has %q", out)
	}
}

func TestDeploymentsDelete_NoTerminalWithoutYesRefusesBeforeAnyRequest(t *testing.T) {
	for _, stdin := range []string{"", "y\n"} {
		setTTY(t, false)
		srv, calls := deleteAPI(t)
		_, prompt, err := runDeploymentsDelete(t, srv, stdin, "web", "--project", "shop")
		if err == nil {
			t.Fatal("err = nil, want a refusal")
		}
		if want := "heroctl deployments delete web --project shop --yes"; !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want it to contain %q", err, want)
		}
		if !strings.Contains(err.Error(), `"web"`) || !strings.Contains(err.Error(), `"shop"`) {
			t.Errorf("err = %q, want app and project named", err)
		}
		if got := calls(); len(got) != 0 {
			t.Errorf("requests = %+v, want none", got)
		}
		if prompt != "" {
			t.Errorf("prompt printed without a terminal: %q", prompt)
		}
	}
}

func TestDeploymentsDelete_YesDeletesWithoutAskingOrReadingStdin(t *testing.T) {
	for _, tty := range []bool{false, true} {
		setTTY(t, tty)
		srv, calls := deleteAPI(t)
		out, prompt, err := runDeploymentsDelete(t, srv, "", "web", "--project", "shop", "--yes")
		if err != nil {
			t.Fatal(err)
		}
		d := deletes(calls())
		if len(d) != 1 || d[0].path != deleteURL {
			t.Fatalf("tty=%v deletes = %+v, want one to %s", tty, d, deleteURL)
		}
		if prompt != "" || strings.Contains(out, "Aborted") {
			t.Errorf("tty=%v asked anyway: stderr %q out %q", tty, prompt, out)
		}
	}
}

func TestDeploymentsDelete_HelpDocumentsYes(t *testing.T) {
	srv, _ := deleteAPI(t)
	c := deploymentsDeleteCmd(newTestDeps(srv))
	if f := c.Flags().Lookup("yes"); f == nil || f.Usage == "" {
		t.Fatal("no --yes flag with usage")
	}
	if !strings.Contains(c.Use, "--yes") || !strings.Contains(c.Long, "--yes") || !strings.Contains(c.Example, "--yes") {
		t.Errorf("--yes missing from Use/Long/Example: %q %q %q", c.Use, c.Long, c.Example)
	}
	if !strings.Contains(strings.ToLower(c.Long), "without a terminal") {
		t.Errorf("Long does not explain the no-terminal refusal: %q", c.Long)
	}
}

// The scheduled jobs of an app are deployments of their own: they outlive it, so
// the command names them.
func TestDeploymentsDelete_NamesTheJobsThatStay(t *testing.T) {
	run := func(t *testing.T, list string, status int) string {
		t.Helper()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/api/v1/projects":
				_, _ = io.WriteString(w, `[{"id":"proj-42","name":"shop"}]`)
			case r.Method == http.MethodGet:
				w.WriteHeader(status)
				_, _ = io.WriteString(w, list)
			}
		}))
		defer srv.Close()
		out, _, err := runDeploymentsDelete(t, srv, "", "web", "--project", "shop", "--yes")
		if err != nil || !strings.Contains(out, "web") {
			t.Fatalf("out %q, err %v", out, err)
		}
		return out
	}
	const jobs = `[{"app_name":"web-nightly","labels":{"hero-job-for":"web","hero-job-name":"nightly","hero-job-schedule":"0 3 * * *"}},
		{"app_name":"api-nightly","labels":{"hero-job-for":"api","hero-job-schedule":"0 3 * * *"}}]`
	const hint = "heroctl deployments delete web-nightly --project shop"
	if out := run(t, jobs, http.StatusOK); !strings.Contains(out, hint) || strings.Contains(out, "api-nightly") {
		t.Errorf("out = %q, want the app's own job and no other", out)
	}
	if out := run(t, `[]`, http.StatusOK); strings.Contains(out, "jobs") {
		t.Errorf("no jobs, no hint: %q", out)
	}
	if out := run(t, `{}`, http.StatusInternalServerError); strings.Contains(out, "jobs") {
		t.Errorf("a list that fails is no reason to complain: %q", out)
	}
}
