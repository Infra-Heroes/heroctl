package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func serve(t *testing.T, s *Server, lines ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := s.Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var res []map[string]any
	dec := json.NewDecoder(&out)
	for dec.More() {
		var m map[string]any
		if err := dec.Decode(&m); err != nil {
			t.Fatal(err)
		}
		res = append(res, m)
	}
	return res
}

func testServer() *Server {
	s := New("t", "1", "be careful")
	s.Add(Tool{Name: "echo", ReadOnly: true, Description: "echo",
		Handler: func(_ context.Context, a map[string]any) (any, error) { return a, nil }})
	s.Add(Tool{Name: "text", Handler: func(context.Context, map[string]any) (any, error) { return "plain", nil }})
	s.Add(Tool{Name: "fail", Destructive: true,
		Handler: func(context.Context, map[string]any) (any, error) { return nil, errors.New("boom") }})
	s.Add(Tool{Name: "bad", Handler: func(context.Context, map[string]any) (any, error) { return make(chan int), nil }})
	return s
}

func TestLifecycle(t *testing.T) {
	r := serve(t, testServer(),
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		``,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	if len(r) != 2 {
		t.Fatalf("a notification must get no answer: %v", r)
	}
	init := r[0]["result"].(map[string]any)
	if init["protocolVersion"] != ProtocolVersion || init["instructions"] != "be careful" {
		t.Fatalf("initialize = %v", init)
	}
	if r[1]["id"].(float64) != 2 || r[1]["error"] != nil {
		t.Fatalf("ping = %v", r[1])
	}
}

func TestToolsListCarriesHints(t *testing.T) {
	r := serve(t, testServer(), `{"jsonrpc":"2.0","id":"a","method":"tools/list"}`)
	tools := r[0]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 4 {
		t.Fatalf("tools = %v", tools)
	}
	byName := map[string]map[string]any{}
	for _, x := range tools {
		m := x.(map[string]any)
		byName[m["name"].(string)] = m
	}
	if byName["echo"]["annotations"].(map[string]any)["readOnlyHint"] != true {
		t.Error("echo is read-only")
	}
	if byName["fail"]["annotations"].(map[string]any)["destructiveHint"] != true {
		t.Error("fail is destructive")
	}
	if byName["echo"]["annotations"].(map[string]any)["idempotentHint"] != true || byName["fail"]["annotations"].(map[string]any)["idempotentHint"] != false {
		t.Error("idempotentHint")
	}
	if title("list_projects") != "List projects" || title("") != "" || byName["echo"]["title"] != "Echo" {
		t.Error("title")
	}
	if byName["text"]["inputSchema"].(map[string]any)["type"] != "object" {
		t.Error("a tool without schema gets an empty object schema")
	}
}

func TestToolsCall(t *testing.T) {
	r := serve(t, testServer(),
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"x":1}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"text"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"fail"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"nope"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":"x"}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"bad"}}`)
	text := func(i int) (string, bool) {
		res := r[i]["result"].(map[string]any)
		return res["content"].([]any)[0].(map[string]any)["text"].(string), res["isError"].(bool)
	}
	if s, e := text(0); e || !strings.Contains(s, `"x": 1`) {
		t.Errorf("echo = %q %v", s, e)
	}
	if s, e := text(1); e || s != "plain" {
		t.Errorf("text = %q %v", s, e)
	}
	if s, e := text(2); !e || s != "boom" {
		t.Errorf("a failing tool is a result with isError: %q %v", s, e)
	}
	if code := r[3]["error"].(map[string]any)["code"].(float64); code != codeInvalidParams {
		t.Errorf("unknown tool code = %v", code)
	}
	if code := r[4]["error"].(map[string]any)["code"].(float64); code != codeInvalidParams {
		t.Errorf("bad params code = %v", code)
	}
	if s, e := text(5); !e || !strings.Contains(s, "encode result") {
		t.Errorf("unencodable = %q %v", s, e)
	}
}

func TestBadMessages(t *testing.T) {
	r := serve(t, testServer(),
		`not json`,
		`{"jsonrpc":"1.0","id":1,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":2,"method":"sampling/createMessage"}`)
	for i, want := range []float64{codeParse, codeInvalidRequest, codeMethodNotFound} {
		if got := r[i]["error"].(map[string]any)["code"].(float64); got != want {
			t.Errorf("message %d: code %v, want %v", i, got, want)
		}
	}
}

func TestServeStopsWithTheContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := testServer().Serve(ctx, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"), &bytes.Buffer{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestServeReportsAWriteFailure(t *testing.T) {
	if err := testServer().Serve(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"), failWriter{}); err == nil {
		t.Fatal("want the write error")
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestArgumentHelpers(t *testing.T) {
	a := map[string]any{"s": "v", "n": float64(7), "neg": float64(-1), "big": float64(1e9), "empty": ""}
	if v, err := String(a, "s"); err != nil || v != "v" {
		t.Error(v, err)
	}
	for _, k := range []string{"empty", "missing", "n"} {
		if _, err := String(a, k); err == nil {
			t.Errorf("%s must be refused", k)
		}
	}
	if OptString(a, "s") != "v" || OptString(a, "n") != "" {
		t.Error("OptString")
	}
	if OptInt(a, "n", 1, 10) != 7 || OptInt(a, "neg", 1, 10) != 1 || OptInt(a, "big", 1, 10) != 10 || OptInt(a, "s", 3, 10) != 3 {
		t.Error("OptInt")
	}
	if got := New("a", "b", "").ToolNames(); len(got) != 0 {
		t.Error(got)
	}
}

// The server has no prompts or resources; it says so instead of an error.
func TestEmptyPromptsAndResources(t *testing.T) {
	r := serve(t, testServer(),
		`{"jsonrpc":"2.0","id":1,"method":"prompts/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"resources/list"}`)
	if p := r[0]["result"].(map[string]any)["prompts"].([]any); len(p) != 0 {
		t.Errorf("prompts %v", p)
	}
	if p := r[1]["result"].(map[string]any)["resources"].([]any); len(p) != 0 {
		t.Errorf("resources %v", p)
	}
}
