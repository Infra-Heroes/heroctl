package mcp

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func httpHandler(build Builder) http.Handler {
	if build == nil {
		build = func(r *http.Request) (*Server, error) {
			if _, err := BearerToken(r); err != nil {
				return nil, err
			}
			return testServer(), nil
		}
	}
	return HTTPHandler{Build: build, AllowedOrigins: []string{"https://app.example.org/"}}
}

func post(h http.Handler, body string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer tok")
	for k, v := range hdr {
		if v == "" {
			r.Header.Del(k)
		} else {
			r.Header.Set(k, v)
		}
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, r)
	return rr
}

func TestHTTPAnswersOneMessage(t *testing.T) {
	rr := post(httpHandler(nil), `{"jsonrpc":"2.0","id":7,"method":"tools/list"}`, nil)
	if rr.Code != http.StatusOK || rr.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), `"id":7`) || !strings.Contains(rr.Body.String(), `"echo"`) {
		t.Fatal(rr.Body.String())
	}
}

func TestHTTPNotificationIsAccepted(t *testing.T) {
	rr := post(httpHandler(nil), `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil)
	if rr.Code != http.StatusAccepted || rr.Body.Len() != 0 {
		t.Fatalf("%d %q", rr.Code, rr.Body.String())
	}
}

func TestHTTPRefusals(t *testing.T) {
	ok := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for name, c := range map[string]struct {
		body string
		hdr  map[string]string
		want int
	}{
		"no token":         {ok, map[string]string{"Authorization": ""}, http.StatusUnauthorized},
		"basic auth":       {ok, map[string]string{"Authorization": "Basic eDp5"}, http.StatusUnauthorized},
		"empty bearer":     {ok, map[string]string{"Authorization": "Bearer   "}, http.StatusUnauthorized},
		"foreign origin":   {ok, map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		"broken origin":    {ok, map[string]string{"Origin": "::"}, http.StatusForbidden},
		"not json":         {ok, map[string]string{"Content-Type": "text/plain"}, http.StatusUnsupportedMediaType},
		"too large":        {strings.Repeat("x", maxMessage+1), nil, http.StatusRequestEntityTooLarge},
		"allowed origin":   {ok, map[string]string{"Origin": "https://app.example.org"}, http.StatusOK},
		"lowercase bearer": {ok, map[string]string{"Authorization": "bearer tok"}, http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			rr := post(httpHandler(nil), c.body, c.hdr)
			if rr.Code != c.want {
				t.Fatalf("status %d, want %d: %s", rr.Code, c.want, rr.Body.String())
			}
			if c.want == http.StatusUnauthorized && rr.Header().Get("WWW-Authenticate") == "" {
				t.Error("401 must say how to authenticate")
			}
		})
	}
}

func TestHTTPOnlyPost(t *testing.T) {
	rr := httptest.NewRecorder()
	httpHandler(nil).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if rr.Code != http.StatusMethodNotAllowed || rr.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("%d %v", rr.Code, rr.Header())
	}
}

func TestHTTPBuilderFailureIsNotLeaked(t *testing.T) {
	h := httpHandler(func(*http.Request) (*Server, error) { return nil, errors.New("db password wrong") })
	rr := post(h, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil)
	if rr.Code != http.StatusInternalServerError || strings.Contains(rr.Body.String(), "password") {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
}

type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("reset") }

func TestHTTPBodyReadError(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/mcp", failingBody{})
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer t")
	rr := httptest.NewRecorder()
	httpHandler(nil).ServeHTTP(rr, r)
	if rr.Code != http.StatusBadRequest {
		t.Fatal(rr.Code)
	}
}

func TestBearerToken(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r.Header.Set("Authorization", "Bearer  abc ")
	if tok, err := BearerToken(r); err != nil || tok != "abc" {
		t.Fatal(tok, err)
	}
}
