package mcp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// ErrUnauthorized is what a Builder returns when a request carries no usable
// credentials. The handler answers 401.
var ErrUnauthorized = errors.New("unauthorized")

// Builder makes the server for one HTTP request, typically with a platform
// client bound to the caller's own token. Nothing is shared between callers.
type Builder func(r *http.Request) (*Server, error)

// HTTPHandler serves MCP over Streamable HTTP without sessions: every POST
// carries one JSON-RPC message and gets one JSON answer. That is all a tool
// server needs, and it keeps no state a second caller could reach.
type HTTPHandler struct {
	Build Builder
	// AllowedOrigins lists the browser origins that may call. A request with
	// an Origin header outside it is refused (DNS rebinding); requests from
	// programs carry no Origin.
	AllowedOrigins []string
}

func (h HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "use POST with one JSON-RPC message", http.StatusMethodNotAllowed)
		return
	}
	if !h.originAllowed(r.Header.Get("Origin")) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	ct := r.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "application/json") {
		http.Error(w, "content type must be application/json", http.StatusUnsupportedMediaType)
		return
	}
	s, err := h.Build(r)
	if err != nil {
		if errors.Is(err, ErrUnauthorized) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="heroctl mcp"`)
			http.Error(w, "a bearer token is required", http.StatusUnauthorized)
			return
		}
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxMessage+1))
	if err != nil {
		http.Error(w, "read body", http.StatusBadRequest)
		return
	}
	if len(body) > maxMessage {
		http.Error(w, "message too large", http.StatusRequestEntityTooLarge)
		return
	}
	resp, ok := s.handle(r.Context(), body)
	if !ok {
		w.WriteHeader(http.StatusAccepted) // a notification
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (h HTTPHandler) originAllowed(origin string) bool {
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	for _, o := range h.AllowedOrigins {
		if strings.EqualFold(strings.TrimRight(o, "/"), origin) {
			return true
		}
	}
	return false
}

// BearerToken reads the token of an "Authorization: Bearer ..." header.
func BearerToken(r *http.Request) (string, error) {
	h := r.Header.Get("Authorization")
	const prefix = "bearer "
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return "", ErrUnauthorized
	}
	tok := strings.TrimSpace(h[len(prefix):])
	if tok == "" {
		return "", ErrUnauthorized
	}
	return tok, nil
}
