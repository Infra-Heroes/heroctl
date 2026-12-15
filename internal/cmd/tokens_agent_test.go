package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// stdout runs fn and returns what it printed with fmt.Print*.
func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	runErr := fn()
	_ = w.Close()
	os.Stdout = old
	out, _ := io.ReadAll(r)
	return string(out), runErr
}

type tokenAPI struct {
	created []map[string]any
	revoked []string
}

func (a *tokenAPI) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/tokens":
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			a.created = append(a.created, in)
			out := map[string]any{"id": "t1", "name": in["name"], "scope": in["scope"], "token": "hero_pat_x", "expires_at": "2026-12-01T10:00:00Z"}
			if in["agent"] != nil {
				out["agent"] = in["agent"]
			}
			_ = json.NewEncoder(w).Encode(out)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/tokens":
			_, _ = w.Write([]byte(`[{"id":"t1","name":"claude","scope":"read","agent":"claude-code","expires_at":"2026-12-01T10:00:00Z"},{"id":"t2","name":"ci","scope":"deploy"}]`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/tokens/agents/"):
			a.revoked = append(a.revoked, strings.TrimPrefix(r.URL.Path, "/api/v1/tokens/agents/"))
			_, _ = w.Write([]byte(`{"agent":"claude-code","revoked":2}`))
		case r.URL.Path == "/api/v1/projects":
			_, _ = w.Write([]byte(`[]`))
		case r.URL.Path == "/api/v1/audit":
			_, _ = w.Write([]byte(`{"entries":[{"action":"deployment.restarted","actor":"dominik","agent":"claude-code","target":"web","created_at":"2026-11-30T10:00:00Z"},{"action":"org.updated","actor":"u9","actor_email":"ada@example.com","created_at":"2026-11-30T09:00:00Z"}],"total":2}`))
		default:
			http.Error(w, r.URL.Path, http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runTokenCmd(t *testing.T, cmd *cobra.Command, args ...string) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs(args)
	out, err := captureStdout(t, cmd.Execute)
	return out + buf.String(), err
}

func TestTokensCreateAgent(t *testing.T) {
	api := &tokenAPI{}
	deps := newTestDeps(api.server(t))
	out, err := runTokenCmd(t, tokensCmd(deps), "create", "--name", "claude", "--agent", "claude-code", "--scope", "read")
	if err != nil || !strings.Contains(out, "Agent:   claude-code") || !strings.Contains(out, "heroctl tokens revoke-agent claude-code") {
		t.Fatalf("create: %v\n%s", err, out)
	}
	if got := api.created[0]["agent"]; got != "claude-code" {
		t.Fatalf("body %v", api.created[0])
	}
	// A plain token sends no agent.
	if _, err := runTokenCmd(t, tokensCmd(deps), "create", "--name", "ci"); err != nil || api.created[1]["agent"] != nil {
		t.Fatalf("plain: %v %v", err, api.created[1])
	}
	for _, args := range [][]string{
		{"create", "--name", "x", "--agent", "bot", "--scope", "all"},
		{"create", "--name", "x", "--agent", "bot", "--expires", "31"},
	} {
		if _, err := runTokenCmd(t, tokensCmd(deps), args...); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
	if len(api.created) != 2 {
		t.Errorf("refused tokens reached the API: %v", api.created)
	}
}

func TestTokensListAndRevokeAgent(t *testing.T) {
	api := &tokenAPI{}
	deps := newTestDeps(api.server(t))
	out, err := runTokenCmd(t, tokensCmd(deps), "list")
	if err != nil || !strings.Contains(out, "AGENT") || !strings.Contains(out, "claude-code") {
		t.Fatalf("list: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if !strings.Contains(lines[len(lines)-1], " - ") {
		t.Errorf("a plain token shows no agent: %q", lines[len(lines)-1])
	}
	out, err = runTokenCmd(t, tokensCmd(deps), "revoke-agent", "claude-code", "--yes")
	if err != nil || !strings.Contains(out, "Revoked 2 tokens of agent claude-code.") || api.revoked[0] != "claude-code" {
		t.Fatalf("revoke: %v %q %v", err, out, api.revoked)
	}
}

func TestAuditNamesTheAgent(t *testing.T) {
	api := &tokenAPI{}
	out, err := runTokenCmd(t, auditCmd(newTestDeps(api.server(t))))
	if err != nil || !strings.Contains(out, "agent claude-code for dominik") || !strings.Contains(out, "ada@example.com") || strings.Contains(out, "u9") {
		t.Fatalf("audit: %v\n%s", err, out)
	}
}
