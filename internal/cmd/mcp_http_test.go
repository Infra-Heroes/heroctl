package cmd

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// The hosted server acts with the token of each request, never with one of its
// own: two callers see their own data.
func TestMCPHTTPUsesTheCallersToken(t *testing.T) {
	var mu sync.Mutex
	seen := []string{}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization"))
		mu.Unlock()
		_, _ = w.Write([]byte(`[{"id":"p1","name":"` + strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") + `-project"}]`))
	}))
	defer api.Close()

	h := httptest.NewServer(mcpHandlerForTest(&Deps{ServerURL: api.URL}))
	defer h.Close()
	for _, tok := range []string{"alice", "bob"} {
		body := callHTTP(t, h.URL, tok, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_projects"}}`)
		if !strings.Contains(body, tok+"-project") {
			t.Errorf("%s got %s", tok, body)
		}
	}
	if len(seen) != 2 || seen[0] != "Bearer alice" || seen[1] != "Bearer bob" {
		t.Fatalf("API saw %v", seen)
	}
}

func TestMCPHTTPRefusesWithoutToken(t *testing.T) {
	h := httptest.NewServer(mcpHandlerForTest(&Deps{ServerURL: "http://unused"}))
	defer h.Close()
	req, _ := http.NewRequest(http.MethodPost, h.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatal(resp.StatusCode)
	}
}

func mcpHandlerForTest(deps *Deps) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcpHTTPHandler(deps, nil, false, ""))
	return mux
}

func callHTTP(t *testing.T, base, tok, body string) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, base+"/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var b bytes.Buffer
	_, _ = b.ReadFrom(resp.Body)
	return b.String()
}

// serveMCPHTTP listens, answers health checks and stops with its context.
func TestServeMCPHTTPRunsAndStops(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveMCPHTTP(ctx, &Deps{ServerURL: "http://unused"}, addr, nil, false, "") }()

	var up bool
	for i := 0; i < 50 && !up; i++ {
		if resp, err := http.Get("http://" + addr + "/healthz"); err == nil {
			_ = resp.Body.Close()
			up = resp.StatusCode == http.StatusOK
		} else {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if !up {
		t.Fatal("server did not come up")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop")
	}
}

func TestServeMCPHTTPReportsABadAddress(t *testing.T) {
	if err := serveMCPHTTP(context.Background(), &Deps{}, "256.0.0.1:x", nil, false, ""); err == nil {
		t.Fatal("want a listen error")
	}
}

// "heroctl mcp --listen" needs no stored login: it reaches the listener (and
// fails there on the bad address) instead of asking for "heroctl login".
func TestMCPListenNeedsNoLogin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HERO_WORKSPACE", "")
	t.Setenv("HERO_TOKEN", "")
	root := newRootCmd()
	root.SetArgs([]string{"mcp", "--listen", "256.0.0.1:x"})
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	err := root.Execute()
	if err == nil || strings.Contains(err.Error(), "login") {
		t.Fatalf("err = %v", err)
	}
	if mcpListening(versionCmd()) {
		t.Error("only mcp listens")
	}
}
