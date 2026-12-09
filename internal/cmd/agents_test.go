package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

type agentAPI struct {
	puts    []map[string]any
	deleted []string
	killed  []string
	empty   bool
}

func (a *agentAPI) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/agent-budgets":
			if a.empty {
				_, _ = w.Write([]byte(`{"budgets":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"budgets":[{"agent":"claude-code","daily_limit_eur":5,"max_vms":2,"spent_today_eur":1.25,"running_vms":1},{"agent":"cursor","daily_limit_eur":null,"max_vms":1,"spent_today_eur":0,"running_vms":0}]}`))
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/agent-budgets/"):
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			a.puts = append(a.puts, in)
			in["agent"] = strings.TrimPrefix(r.URL.Path, "/api/v1/agent-budgets/")
			_ = json.NewEncoder(w).Encode(in)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/agents/gone/kill":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"only an owner or admin can stop an agent"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/agents/claude-ai/kill":
			_, _ = w.Write([]byte(`{"agent":"claude-ai","revoked_tokens":0,"stopped_vms":1,"blocked":true}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/unblock"):
			agent := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/agents/"), "/unblock")
			_, _ = w.Write([]byte(`{"agent":"` + agent + `","unblocked":` + strconv.FormatBool(agent == "claude-ai") + `}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/kill"):
			a.killed = append(a.killed, strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/agents/"), "/kill"))
			_, _ = w.Write([]byte(`{"agent":"claude-code","revoked_tokens":3,"stopped_vms":2}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/agent-budgets/gone":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no budget for this agent"}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/agent-budgets/"):
			a.deleted = append(a.deleted, strings.TrimPrefix(r.URL.Path, "/api/v1/agent-budgets/"))
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, r.URL.Path, http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAgentsBudgetList(t *testing.T) {
	api := &agentAPI{}
	deps := newTestDeps(api.server(t))
	out, err := runTokenCmd(t, agentsCmd(deps), "budget", "list")
	if err != nil || !strings.Contains(out, "SPENT TODAY") || !strings.Contains(out, "1.25 EUR") || !strings.Contains(out, "5.00 EUR") {
		t.Fatalf("list: %v\n%s", err, out)
	}
	cursor := out[strings.Index(out, "cursor"):]
	if !strings.Contains(cursor, " - ") {
		t.Errorf("no daily limit shows as a dash: %q", cursor)
	}
	api.empty = true
	if out, err := runTokenCmd(t, agentsCmd(deps), "budget", "list"); err != nil || !strings.Contains(out, "No agent budgets") {
		t.Errorf("empty: %v %q", err, out)
	}
}

func TestAgentsBudgetSet(t *testing.T) {
	api := &agentAPI{}
	deps := newTestDeps(api.server(t))
	out, err := runTokenCmd(t, agentsCmd(deps), "budget", "set", "claude-code", "--daily", "5", "--max-vms", "2")
	if err != nil || !strings.Contains(out, "Agent claude-code: 5.00 EUR a day, at most 2 VMs.") {
		t.Fatalf("set: %v %q", err, out)
	}
	if api.puts[0]["daily_limit_eur"] != 5.0 || api.puts[0]["max_vms"] != 2.0 {
		t.Errorf("body %v", api.puts[0])
	}
	// One limit only: the other one goes as null, which removes it.
	out, err = runTokenCmd(t, agentsCmd(deps), "budget", "set", "cursor", "--max-vms", "0")
	if err != nil || api.puts[1]["daily_limit_eur"] != nil || api.puts[1]["max_vms"] != 0.0 || !strings.Contains(out, "no daily limit, at most 0 VMs") {
		t.Errorf("vms only: %v %v %q", err, api.puts[1], out)
	}
	for _, args := range [][]string{
		{"budget", "set", "x"},
		{"budget", "set", "x", "--daily", "0"},
		{"budget", "set", "x", "--max-vms", "-1"},
		{"budget", "set"},
	} {
		if _, err := runTokenCmd(t, agentsCmd(deps), args...); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
	if len(api.puts) != 2 {
		t.Errorf("refused budgets reached the API: %v", api.puts)
	}
	if out, err := runTokenCmd(t, agentsCmd(deps), "budget", "set", "x", "--daily", "1.5"); err != nil || !strings.Contains(out, "1.50 EUR a day, no VM limit") {
		t.Errorf("daily only: %v %q", err, out)
	}
}

func TestAgentsBudgetRm(t *testing.T) {
	api := &agentAPI{}
	deps := newTestDeps(api.server(t))
	out, err := runTokenCmd(t, agentsCmd(deps), "budget", "rm", "claude-code")
	if err != nil || !strings.Contains(out, "Agent claude-code has no budget any more.") || api.deleted[0] != "claude-code" {
		t.Fatalf("rm: %v %q %v", err, out, api.deleted)
	}
	if _, err := runTokenCmd(t, agentsCmd(deps), "budget", "rm", "gone"); err == nil || !strings.Contains(err.Error(), "no budget for this agent") {
		t.Errorf("rm unknown: %v", err)
	}
}

func TestAgentsKill(t *testing.T) {
	api := &agentAPI{}
	deps := newTestDeps(api.server(t))
	out, err := runTokenCmd(t, agentsCmd(deps), "kill", "claude-code", "--yes")
	if err != nil || !strings.Contains(out, "Agent claude-code stopped: 3 tokens revoked, 2 VMs stopped.") || api.killed[0] != "claude-code" {
		t.Fatalf("kill: %v %q %v", err, out, api.killed)
	}
	if _, err := runTokenCmd(t, agentsCmd(deps), "kill", "gone", "--yes"); err == nil || !strings.Contains(err.Error(), "only an owner or admin") {
		t.Errorf("refused: %v", err)
	}

	old := stdinIsTerminal
	t.Cleanup(func() { stdinIsTerminal = old })
	stdinIsTerminal = func() bool { return false }
	if _, err := runTokenCmd(t, agentsCmd(deps), "kill", "claude-code"); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("without a terminal: %v", err)
	}
	stdinIsTerminal = func() bool { return true }
	cmd := agentsCmd(deps)
	cmd.SetIn(strings.NewReader("n\n"))
	if out, err := runTokenCmd(t, cmd, "kill", "claude-code"); err != nil || !strings.Contains(out, "Aborted.") {
		t.Errorf("declined: %v %q", err, out)
	}
	cmd = agentsCmd(deps)
	cmd.SetIn(strings.NewReader("y\n"))
	if _, err := runTokenCmd(t, cmd, "kill", "claude-code"); err != nil || len(api.killed) != 2 {
		t.Errorf("confirmed: %v %v", err, api.killed)
	}
}

func TestAgentsKillAndUnblockAConnectorAgent(t *testing.T) {
	deps := newTestDeps((&agentAPI{}).server(t))
	out, err := runTokenCmd(t, agentsCmd(deps), "kill", "claude-ai", "--yes")
	if err != nil || !strings.Contains(out, "heroctl agents unblock claude-ai") {
		t.Fatalf("kill: %v %q", err, out)
	}
	out, err = runTokenCmd(t, agentsCmd(deps), "unblock", "claude-ai")
	if err != nil || !strings.Contains(out, "Agent claude-ai may sign in again.") {
		t.Fatalf("unblock: %v %q", err, out)
	}
	out, err = runTokenCmd(t, agentsCmd(deps), "unblock", "bot")
	if err != nil || !strings.Contains(out, "Agent bot was not blocked.") {
		t.Fatalf("unblock unblocked: %v %q", err, out)
	}
}
