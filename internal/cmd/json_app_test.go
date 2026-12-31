package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"
)

// Helpers shared by the tests of --json on the app-facing command groups
// (json_deployments_test.go, json_volumes_test.go, ...).

// projPath is the API path of the project "app", which the fake API knows as proj-1.
const projPath = "/api/v1/projects/proj-1"

// appAPI is an API that records every request and answers the routes it was given,
// "METHOD /path" (without the query). A request to a route it does not know is a 404.
// The project "app" exists as proj-1.
type appAPI struct {
	mu     sync.Mutex
	calls  []string
	bodies map[string]string // last body sent to a route
	routes map[string]appRoute
	srv    *httptest.Server
	// failAfterProject makes every request but the project lookup fail.
	failAfterProject bool
	// failChanges makes every request that is not a read fail.
	failChanges bool
	// dir is a scratch folder with a file backup.sql; "{tmp}" in the arguments of a
	// case stands for it.
	dir string
}

type appRoute struct {
	status int
	body   any
}

func newAppAPI(t *testing.T) *appAPI {
	t.Helper()
	f := &appAPI{routes: map[string]appRoute{}, bodies: map[string]string{}, dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(f.dir, "backup.sql"), []byte("backup"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.on("GET /api/v1/projects", []map[string]any{{"id": "proj-1", "name": "app"}})
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *appAPI) serve(w http.ResponseWriter, r *http.Request) {
	key := r.Method + " " + r.URL.Path
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.calls = append(f.calls, key)
	f.bodies[key] = string(body)
	route, ok := f.routes[key]
	fail := (f.failAfterProject && key != "GET /api/v1/projects") || (f.failChanges && r.Method != http.MethodGet)
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case fail:
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"the API is down"}`)
	case !ok:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":"no such route in the test"}`)
	default:
		w.WriteHeader(route.status)
		if answer, ok := route.body.(func(*http.Request) any); ok {
			route.body = answer(r)
		}
		if route.body != nil {
			_ = json.NewEncoder(w).Encode(route.body)
		}
	}
}

// on answers the route with 200 and the JSON of body.
func (f *appAPI) on(key string, body any) *appAPI {
	f.mu.Lock()
	f.routes[key] = appRoute{status: http.StatusOK, body: body}
	f.mu.Unlock()
	return f
}

// all is every request, in order.
func (f *appAPI) all() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// changes are the requests that are not reads.
func (f *appAPI) changes() []string {
	var out []string
	for _, c := range f.all() {
		if !strings.HasPrefix(c, "GET ") {
			out = append(out, c)
		}
	}
	return out
}

func (f *appAPI) body(key string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bodies[key]
}

// run runs "<top> args..." as the real root would, with the fake API as its backend.
func (f *appAPI) run(t *testing.T, root func(*Deps) *cobra.Command, stdin string, args ...string) cmdRun {
	t.Helper()
	top := root(newTestDeps(f.srv))
	argv := []string{top.Name()}
	for _, a := range args {
		argv = append(argv, f.fill(a))
	}
	return runUnder(t, context.Background(), top, stdin, argv...)
}

// fill replaces "{tmp}" by the scratch folder.
func (f *appAPI) fill(s string) string { return strings.ReplaceAll(s, "{tmp}", f.dir) }

// jsonCase is one command with its fake API and what --json must print for it.
type jsonCase struct {
	name  string
	root  func(*Deps) *cobra.Command
	args  []string // below the root, without --json
	stdin string
	setup func(t *testing.T, api *appAPI)
	// array: the result is an array of items objects; otherwise one object.
	array bool
	items int
	// keys is the exact key set of the object, or of every item.
	keys []string
	// fields are values the object, or the first item, must have.
	fields map[string]any
	// changes are the requests besides reads, in order.
	changes []string
	// noFail: the command has no request that can fail the way the generic failure
	// tests send it (it sends none, or reads nothing from the API).
	noFail bool
}

func (c jsonCase) prepare(t *testing.T) *appAPI {
	t.Helper()
	api := newAppAPI(t)
	if c.setup != nil {
		c.setup(t, api)
	}
	return api
}

// wantFields are the fields of the case with "{tmp}" filled in.
func (c jsonCase) wantFields(api *appAPI) map[string]any {
	out := map[string]any{}
	for k, v := range c.fields {
		if s, ok := v.(string); ok {
			v = api.fill(s)
		}
		out[k] = v
	}
	return out
}

// checkResult checks stdout against the case: exactly one value, the exact keys.
func (c jsonCase) checkResult(t *testing.T, api *appAPI, stdout string) {
	t.Helper()
	fields := c.wantFields(api)
	if !c.array {
		m := jsonObject(t, stdout)
		hasKeys(t, m, c.keys...)
		hasFields(t, m, fields)
		return
	}
	arr := jsonArray(t, stdout)
	if len(arr) != c.items {
		t.Fatalf("%d items, want %d:\n%s", len(arr), c.items, stdout)
	}
	for i, it := range arr {
		m, ok := it.(map[string]any)
		if !ok {
			t.Fatalf("item %d is not an object: %v", i, it)
		}
		hasKeys(t, m, c.keys...)
		if i == 0 {
			hasFields(t, m, fields)
		}
	}
}

func sameRequests(t *testing.T, what string, got, want []string) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s\n got: %v\nwant: %v", what, got, want)
	}
}

// textRun is a run without --json, with what reached the process's own stdout.
type textRun struct {
	cmdRun
	procStdout string
}

// runCaptured runs fn with the process's stdout captured, to see what a command
// writes there instead of to its own writer.
func runCaptured(t *testing.T, fn func() cmdRun) textRun {
	t.Helper()
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = pw
	done := make(chan string)
	go func() { b, _ := io.ReadAll(pr); done <- string(b) }()
	r := fn()
	os.Stdout = old
	_ = pw.Close()
	proc := <-done
	_ = pr.Close()
	return textRun{cmdRun: r, procStdout: proc}
}

// ks is a key set for the test tables.
func ks(k ...string) []string { return k }

// caseNamed is the case with that name.
func caseNamed(t *testing.T, cases []jsonCase, name string) jsonCase {
	t.Helper()
	for _, c := range cases {
		if c.name == name {
			return c
		}
	}
	t.Fatalf("no case %q", name)
	return jsonCase{}
}
