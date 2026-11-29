package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// networkAPI fakes the two network endpoints and remembers what was sent.
func networkAPI(t *testing.T, state map[string]any, status int) (*httptest.Server, *[]string) {
	t.Helper()
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/projects" {
			_, _ = w.Write([]byte(`[{"id":"p1","name":"web"}]`))
			return
		}
		if r.URL.Path != "/api/v1/projects/p1/network" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPut {
			b, _ := io.ReadAll(r.Body)
			sent = append(sent, strings.TrimSpace(string(b)))
		}
		if status != http.StatusOK {
			http.Error(w, `{"error":"gateway: down"}`, status)
			return
		}
		_ = json.NewEncoder(w).Encode(state)
	}))
	t.Cleanup(srv.Close)
	return srv, &sent
}

func runNetwork(t *testing.T, srv *httptest.Server, args ...string) (string, error) {
	t.Helper()
	cmd := networkCmd(newTestDeps(srv))
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestNetworkShow(t *testing.T) {
	for name, c := range map[string]struct {
		state map[string]any
		want  []string
		not   string
	}{
		"open": {map[string]any{"project": "web", "egress": "open", "egress_effective": "open"},
			[]string{"Outbound: open"}, "operator"},
		"blocked by owner": {map[string]any{"project": "web", "egress": "blocked", "egress_effective": "blocked"},
			[]string{"Outbound: blocked"}, "operator"},
		"blocked by operator": {map[string]any{"project": "web", "egress": "open", "egress_effective": "blocked", "blocked_by_operator": true},
			[]string{"Outbound: blocked", "blocked by the operator"}, "your setting"},
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := networkAPI(t, c.state, http.StatusOK)
			out, err := runNetwork(t, srv, "show", "--project", "web")
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range c.want {
				if !strings.Contains(out, w) {
					t.Errorf("missing %q in %s", w, out)
				}
			}
			if strings.Contains(out, c.not) {
				t.Errorf("unexpected %q in %s", c.not, out)
			}
		})
	}
}

func TestNetworkBlockAndOpen(t *testing.T) {
	srv, sent := networkAPI(t, map[string]any{"project": "web", "egress": "blocked", "egress_effective": "blocked"}, http.StatusOK)
	if out, err := runNetwork(t, srv, "block-egress", "--project", "web"); err != nil || !strings.Contains(out, "Outbound: blocked") {
		t.Fatalf("%v %s", err, out)
	}
	if _, err := runNetwork(t, srv, "open-egress", "--project", "web"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(*sent, ";") != `{"egress":"blocked"};{"egress":"open"}` {
		t.Fatalf("sent %v", *sent)
	}
}

// The owner's own setting is shown when it differs from what the gateway does.
func TestNetworkShowsTheOwnersSetting(t *testing.T) {
	srv, _ := networkAPI(t, map[string]any{"project": "web", "egress": "open", "egress_effective": "blocked"}, http.StatusOK)
	out, err := runNetwork(t, srv, "show", "--project", "web")
	if err != nil || !strings.Contains(out, "your setting: open") {
		t.Fatalf("%v %s", err, out)
	}
}

func TestNetworkErrors(t *testing.T) {
	srv, _ := networkAPI(t, nil, http.StatusBadGateway)
	for _, args := range [][]string{{"show", "--project", "web"}, {"block-egress", "--project", "web"}} {
		if _, err := runNetwork(t, srv, args...); err == nil {
			t.Errorf("%v must fail", args)
		}
	}
	for _, args := range [][]string{{"show", "--project", "ghost"}, {"open-egress", "--project", "ghost"}} {
		if _, err := runNetwork(t, srv, args...); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Errorf("%v: %v", args, err)
		}
	}
	if _, err := runNetwork(t, srv, "show"); err == nil {
		t.Error("--project is required")
	}
}

func TestMCPGetNetwork(t *testing.T) {
	srv, _ := networkAPI(t, map[string]any{"project": "web", "egress": "open", "egress_effective": "open"}, http.StatusOK)
	text, isErr := mcpCall(t, newTestDeps(srv), false, "", "get_network", map[string]any{"project": "web"})
	if isErr || !strings.Contains(text, `"egress_effective": "open"`) {
		t.Fatalf("%v %s", isErr, text)
	}
	if _, isErr := mcpCall(t, newTestDeps(srv), false, "", "get_network", nil); !isErr {
		t.Error("project is required")
	}
}
