// Package mcp is a small Model Context Protocol server over stdio: JSON-RPC 2.0,
// one message per line. It knows the lifecycle (initialize, ping) and tools
// (tools/list, tools/call); heroctl supplies the tools.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"sync"
)

// ProtocolVersion is the MCP revision this server speaks.
const ProtocolVersion = "2025-06-18"

// maxMessage bounds one request line. Tool arguments are small; a client that
// sends more is broken or hostile.
const maxMessage = 4 << 20

// JSON-RPC error codes.
const (
	codeParse          = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
)

// Tool is one action an agent may call.
type Tool struct {
	Name        string
	Description string
	// InputSchema is a JSON Schema object for the arguments.
	InputSchema map[string]any
	// ReadOnly marks a tool that changes nothing. Clients use the hint to ask
	// the user before anything else runs.
	ReadOnly bool
	// Destructive marks a tool whose change is hard to undo (stop, rollback).
	Destructive bool
	Handler     func(ctx context.Context, args map[string]any) (any, error)
}

// Server holds the tools and answers requests.
type Server struct {
	Name, Version string
	// Instructions is shown to the model once, at initialize.
	Instructions string
	tools        map[string]Tool
}

// New returns a server without tools.
func New(name, version, instructions string) *Server {
	return &Server{Name: name, Version: version, Instructions: instructions, tools: map[string]Tool{}}
}

// Add registers a tool. A second tool with the same name replaces the first.
func (s *Server) Add(t Tool) { s.tools[t.Name] = t }

// ToolNames lists the registered tools, sorted.
func (s *Server) ToolNames() []string {
	names := make([]string, 0, len(s.tools))
	for n := range s.tools {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Serve reads requests from in until it ends or ctx is done, and writes the
// answers to out. Requests are answered one after another: an agent waits for
// a tool anyway, and the order of its actions stays the order it chose.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), maxMessage)
	var mu sync.Mutex
	enc := json.NewEncoder(out)
	write := func(r response) error {
		mu.Lock()
		defer mu.Unlock()
		return enc.Encode(r)
	}
	for sc.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		if resp, ok := s.handle(ctx, line); ok {
			if err := write(resp); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

// handle answers one message. ok is false for a notification, which gets no
// answer.
func (s *Server) handle(ctx context.Context, line []byte) (response, bool) {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{codeParse, "parse error"}}, true
	}
	if len(req.ID) == 0 {
		return response{}, false // notifications/initialized, notifications/cancelled
	}
	resp := response{JSONRPC: "2.0", ID: req.ID}
	if req.JSONRPC != "2.0" || req.Method == "" {
		resp.Error = &rpcError{codeInvalidRequest, "invalid request"}
		return resp, true
	}
	switch req.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": s.Name, "version": s.Version},
			"instructions":    s.Instructions,
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": s.list()}
	case "tools/call":
		result, err := s.call(ctx, req.Params)
		if err != nil {
			resp.Error = err
		} else {
			resp.Result = result
		}
	default:
		resp.Error = &rpcError{codeMethodNotFound, "method not found: " + req.Method}
	}
	return resp, true
}

func (s *Server) list() []map[string]any {
	out := make([]map[string]any, 0, len(s.tools))
	for _, name := range s.ToolNames() {
		t := s.tools[name]
		schema := t.InputSchema
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, map[string]any{
			"name":        t.Name,
			"description": t.Description,
			"inputSchema": schema,
			"annotations": map[string]any{
				"readOnlyHint":    t.ReadOnly,
				"destructiveHint": t.Destructive,
				"openWorldHint":   false,
			},
		})
	}
	return out
}

// call runs a tool. A failing tool is a result with isError, not a protocol
// error: the model reads the message and can correct itself.
func (s *Server) call(ctx context.Context, raw json.RawMessage) (map[string]any, *rpcError) {
	var p struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, &rpcError{codeInvalidParams, "invalid params"}
	}
	t, ok := s.tools[p.Name]
	if !ok {
		return nil, &rpcError{codeInvalidParams, "unknown tool: " + p.Name}
	}
	if p.Arguments == nil {
		p.Arguments = map[string]any{}
	}
	out, err := t.Handler(ctx, p.Arguments)
	if err != nil {
		return textResult(err.Error(), true), nil
	}
	text, ok := out.(string)
	if !ok {
		b, mErr := json.MarshalIndent(out, "", "  ")
		if mErr != nil {
			return textResult(fmt.Sprintf("encode result: %v", mErr), true), nil
		}
		text = string(b)
	}
	return textResult(text, false), nil
}

func textResult(text string, isError bool) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isError,
	}
}

// String reads a required string argument.
func String(args map[string]any, key string) (string, error) {
	v, ok := args[key].(string)
	if !ok || v == "" {
		return "", fmt.Errorf("argument %q is required", key)
	}
	return v, nil
}

// OptString reads an optional string argument.
func OptString(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return v
}

// OptInt reads an optional whole-number argument, bounded to [0, max].
func OptInt(args map[string]any, key string, def, max int) int {
	f, ok := args[key].(float64)
	if !ok {
		return def
	}
	n := int(f)
	if n < 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}
