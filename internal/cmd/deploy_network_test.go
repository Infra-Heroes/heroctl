package cmd

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/toml"
)

func TestNetworkRulesFromHeroToml(t *testing.T) {
	if r, err := networkRules(nil); r != nil || err != nil {
		t.Fatalf("nil section: %v %v", r, err)
	}
	r, err := networkRules(&toml.NetworkConfig{Mode: "allow", Rules: []string{"api.example.org:443/tcp", "[2001:db8::/32]:443"}})
	if err != nil || len(r) != 2 || r[0].Port != 443 || r[1].Target != "2001:db8::/32" {
		t.Fatalf("rules %+v %v", r, err)
	}
	if _, err := networkRules(&toml.NetworkConfig{Mode: "allow", Rules: []string{"a.example.org:99999"}}); err == nil || !strings.Contains(err.Error(), "[network]") {
		t.Fatalf("bad port accepted: %v", err)
	}
}

func applyWith(t *testing.T, api *egressAPI, n *toml.NetworkConfig) (string, error) {
	t.Helper()
	deps := newTestDeps(api.server(t))
	rules, err := networkRules(n)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err = applyNetwork(context.Background(), deps, &out, "p1", "web", n, rules)
	return out.String(), err
}

func TestApplyNetwork(t *testing.T) {
	// No section: nothing is read or written.
	api := &egressAPI{status: 500}
	if out, err := applyWith(t, api, nil); err != nil || out != "" {
		t.Fatalf("nil: %q %v", out, err)
	}

	// An empty project gets the list without a warning.
	api = &egressAPI{state: client.ProjectEgress{Mode: "off"}}
	out, err := applyWith(t, api, &toml.NetworkConfig{Mode: "allow", Rules: []string{"api.example.org:443"}})
	if err != nil || strings.Contains(out, "Warning") || !strings.Contains(out, "Network: allow, 1 rules.") || len(api.puts) != 1 {
		t.Fatalf("first: %q %v %v", out, err, api.puts)
	}

	// The same list again is not sent.
	out, err = applyWith(t, api, &toml.NetworkConfig{Mode: "allow", Rules: []string{"api.example.org:443"}})
	if err != nil || !strings.Contains(out, "unchanged") || len(api.puts) != 1 {
		t.Fatalf("same: %q %v %v", out, err, api.puts)
	}

	// A different list replaces it, with a warning naming the project.
	out, err = applyWith(t, api, &toml.NetworkConfig{Mode: "deny", Rules: []string{"203.0.113.0/24"}})
	if err != nil || !strings.Contains(out, `Warning: hero.toml [network] replaces the outbound list of project "web" (was allow, 1 rules)`) || len(api.puts) != 2 {
		t.Fatalf("replace: %q %v %v", out, err, api.puts)
	}
	if api.state.Mode != "deny" || api.state.Rules[0].Target != "203.0.113.0/24" {
		t.Fatalf("state %+v", api.state)
	}
}

func TestApplyNetworkErrors(t *testing.T) {
	api := &egressAPI{status: 502}
	if _, err := applyWith(t, api, &toml.NetworkConfig{Mode: "off"}); err == nil || !strings.Contains(err.Error(), "get network") {
		t.Fatalf("get error: %v", err)
	}
	// Reading works, the platform refuses the list.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			http.Error(w, `{"error":"rule 1: \"gone.example.org\" does not resolve"}`, http.StatusUnprocessableEntity)
			return
		}
		_, _ = w.Write([]byte(`{"mode":"off","rules":[]}`))
	}))
	t.Cleanup(srv.Close)
	var out bytes.Buffer
	n := &toml.NetworkConfig{Mode: "allow", Rules: []string{"gone.example.org"}}
	rules, _ := networkRules(n)
	err := applyNetwork(context.Background(), newTestDeps(srv), &out, "p1", "web", n, rules)
	if err == nil || !strings.Contains(err.Error(), "set network") || !strings.Contains(err.Error(), "does not resolve") {
		t.Fatalf("put error: %v", err)
	}
}

func TestValidateChecksNetworkRules(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hero.toml")
	body := "[app]\nname = \"web\"\n[deploy]\nhealth_path = \"/\"\n[network]\nmode = \"allow\"\nrules = [\"a.example.org:0\"]\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := validateCmd(&Deps{})
	cmd.SetArgs([]string{path})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "port must be 1 to 65535") {
		t.Fatalf("validate: %v", err)
	}
}
