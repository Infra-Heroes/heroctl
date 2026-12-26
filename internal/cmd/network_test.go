package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func TestParseRule(t *testing.T) {
	for in, want := range map[string]client.EgressRule{
		"api.openai.com:443":  {Target: "api.openai.com", Port: 443},
		"203.0.113.0/24":      {Target: "203.0.113.0/24"},
		"1.1.1.1:53/udp":      {Target: "1.1.1.1", Port: 53, Proto: "udp"},
		"10.0.0.0/8:5432/TCP": {Target: "10.0.0.0/8", Port: 5432, Proto: "tcp"},
		"[2001:db8::/32]:443": {Target: "2001:db8::/32", Port: 443},
		"2001:db8::1":         {Target: "2001:db8::1"},
		"[2001:db8::1]/udp":   {Target: "2001:db8::1", Proto: "udp"},
		" example.org ":       {Target: "example.org"},
	} {
		got, err := parseRule(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("parseRule(%q) = %+v, %v; want %+v", in, got, err, want)
		}
		if back, _ := parseRule(formatRule(got)); !reflect.DeepEqual(back, got) {
			t.Errorf("formatRule(%+v) = %q does not read back", got, formatRule(got))
		}
	}
	for _, bad := range []string{"", ":443", "example.org:0", "example.org:http", "[2001:db8::1:443", "example.org:70000"} {
		if _, err := parseRule(bad); err == nil {
			t.Errorf("parseRule(%q) must fail", bad)
		}
	}
	if _, err := parseRule("https://pypi.org/simple"); err == nil || !strings.Contains(err.Error(), "for example pypi.org:443") {
		t.Errorf("a web address: %v", err)
	}
}

func TestEditRules(t *testing.T) {
	cur := []client.EgressRule{{Target: "a.example.org", Port: 443}, {Target: "10.0.0.0/8"}}
	added := editRules(cur, []client.EgressRule{{Target: "A.example.org", Port: 443}, {Target: "b.example.org"}}, true)
	if len(added) != 3 || added[2].Target != "b.example.org" {
		t.Fatalf("add %+v", added)
	}
	removed := editRules(cur, []client.EgressRule{{Target: "10.0.0.0/8"}, {Target: "nope.example.org"}}, false)
	if !reflect.DeepEqual(removed, cur[:1]) {
		t.Fatalf("remove %+v", removed)
	}
}

// egressAPI fakes the egress endpoints: it keeps the list and remembers PUTs.
type egressAPI struct {
	state  client.ProjectEgress
	puts   []string
	status int
}

func (a *egressAPI) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/projects" {
			_, _ = w.Write([]byte(`[{"id":"p1","name":"web"}]`))
			return
		}
		if a.status != 0 {
			http.Error(w, `{"error":"gateway: down"}`, a.status)
			return
		}
		if r.Method == http.MethodPut {
			b, _ := io.ReadAll(r.Body)
			a.puts = append(a.puts, strings.TrimSpace(string(b)))
			var in client.ProjectEgress
			_ = json.Unmarshal(b, &in)
			a.state.Mode, a.state.Rules = in.Mode, in.Rules
		}
		_ = json.NewEncoder(w).Encode(a.state)
	}))
	t.Cleanup(srv.Close)
	return srv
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
	api := &egressAPI{state: client.ProjectEgress{Project: "web", Mode: "allow", Rules: []client.EgressRule{
		{Target: "api.example.org", Port: 443, Addresses: []string{"203.0.113.5/32"}},
		{Target: "gone.example.org", Addresses: []string{"192.0.2.1/32"}, Stale: true},
	}}}
	out, err := runNetwork(t, api.server(t), "show", "--project", "web")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"List:     allow: only the destinations below", "api.example.org:443", "203.0.113.5/32", "last known"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}

	api.state = client.ProjectEgress{Project: "web", Mode: "off", BlockedByOperator: true}
	out, _ = runNetwork(t, api.server(t), "show", "--project", "web")
	if !strings.Contains(out, "blocked by the operator") || !strings.Contains(out, "(no destinations)") {
		t.Errorf("operator:\n%s", out)
	}
	api.state.Mode = "future"
	if out, _ = runNetwork(t, api.server(t), "show", "--project", "web"); !strings.Contains(out, "List:     future") {
		t.Errorf("unknown mode:\n%s", out)
	}
}

func TestNetworkSetAddRemove(t *testing.T) {
	api := &egressAPI{state: client.ProjectEgress{Project: "web", Mode: "off"}}
	srv := api.server(t)

	if _, err := runNetwork(t, srv, "set", "--project", "web", "--mode", "allow", "--rule", "api.example.org:443", "--rule", "10.0.0.0/8"); err != nil {
		t.Fatal(err)
	}
	if _, err := runNetwork(t, srv, "add", "--project", "web", "pypi.org:443/tcp"); err != nil {
		t.Fatal(err)
	}
	if _, err := runNetwork(t, srv, "remove", "--project", "web", "10.0.0.0/8"); err != nil {
		t.Fatal(err)
	}
	// Off without --rule keeps the list.
	if _, err := runNetwork(t, srv, "set", "--project", "web", "--mode", "off"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`{"mode":"allow","rules":[{"port":443,"target":"api.example.org"},{"target":"10.0.0.0/8"}]}`,
		`{"mode":"allow","rules":[{"port":443,"target":"api.example.org"},{"target":"10.0.0.0/8"},{"port":443,"proto":"tcp","target":"pypi.org"}]}`,
		`{"mode":"allow","rules":[{"port":443,"target":"api.example.org"},{"port":443,"proto":"tcp","target":"pypi.org"}]}`,
		`{"mode":"off","rules":[{"port":443,"target":"api.example.org"},{"port":443,"proto":"tcp","target":"pypi.org"}]}`,
	}
	if !reflect.DeepEqual(api.puts, want) {
		t.Fatalf("puts\n%s\nwant\n%s", strings.Join(api.puts, "\n"), strings.Join(want, "\n"))
	}
}

func TestNetworkErrors(t *testing.T) {
	api := &egressAPI{state: client.ProjectEgress{Project: "web", Mode: "allow"}}
	srv := api.server(t)
	for name, args := range map[string][]string{
		"bad rule":          {"set", "--project", "web", "--mode", "allow", "--rule", "x:0"},
		"bad rule on add":   {"add", "--project", "web", "x:http"},
		"unknown project":   {"show", "--project", "ghost"},
		"set unknown":       {"set", "--project", "ghost", "--mode", "deny"},
		"add unknown":       {"add", "--project", "ghost", "a.example.org"},
		"remove not listed": {"remove", "--project", "web", "a.example.org"},
		"no mode":           {"set", "--project", "web"},
		"no project":        {"show"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := runNetwork(t, srv, args...); err == nil {
				t.Fatal("want an error")
			}
		})
	}
	api.status = http.StatusBadGateway
	for _, args := range [][]string{
		{"show", "--project", "web"}, {"set", "--project", "web", "--mode", "off"},
		{"set", "--project", "web", "--mode", "deny"}, {"add", "--project", "web", "a.example.org"},
	} {
		if _, err := runNetwork(t, srv, args...); err == nil {
			t.Errorf("%v must report the API error", args)
		}
	}
}

func TestMCPGetNetwork(t *testing.T) {
	api := &egressAPI{state: client.ProjectEgress{Project: "web", Mode: "deny", Rules: []client.EgressRule{{Target: "203.0.113.0/24"}}}}
	text, isErr := mcpCall(t, newTestDeps(api.server(t)), false, "", "get_network", map[string]any{"project": "web"})
	if isErr || !strings.Contains(text, `"mode": "deny"`) || !strings.Contains(text, "203.0.113.0/24") {
		t.Fatalf("%v %s", isErr, text)
	}
	if _, isErr := mcpCall(t, newTestDeps(api.server(t)), false, "", "get_network", nil); !isErr {
		t.Error("project is required")
	}
}
