package client

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Infra-Heroes/heroctl/internal/auth"
)

// limited answers 429 for the first refusals requests, then 200.
func limited(t *testing.T, refusals int, contentType, body string) (*Client, *[]string) {
	t.Helper()
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, string(b))
		if len(got) <= refusals {
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, body)
			return
		}
		_, _ = io.WriteString(w, `{"id":"p1","name":"p"}`)
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL, "auth.invalid", "cid", &auth.Token{AccessToken: "tok", Expiry: time.Now().Add(time.Hour)}), &got
}

func TestABurstOfRequestsIsWaitedOut(t *testing.T) {
	c, got := limited(t, 2, "text/plain", "Too Many Requests")
	if _, err := c.CreateProject(context.Background(), "p"); err != nil {
		t.Fatal(err)
	}
	if len(*got) != 3 || !strings.Contains((*got)[2], `"name":"p"`) {
		t.Errorf("requests = %q, want three with the same body", *got)
	}
}

func TestARateLimitThatStaysIsExplained(t *testing.T) {
	c, got := limited(t, 100, "text/plain", "Too Many Requests")
	_, err := c.CreateProject(context.Background(), "p")
	if err == nil || !strings.Contains(err.Error(), "too many requests") {
		t.Errorf("err = %v", err)
	}
	if len(*got) != maxRateLimitRetries+1 {
		t.Errorf("%d requests", len(*got))
	}
}

func TestTheAPIsOwnLimitIsShownAtOnce(t *testing.T) {
	c, got := limited(t, 100, "application/json", `{"error":"one code per hour"}`)
	_, err := c.CreateProject(context.Background(), "p")
	if err == nil || err.Error() != "one code per hour" || len(*got) != 1 {
		t.Errorf("err = %v after %d requests", err, len(*got))
	}
}

func TestWaitingForTheLimitEndsWithTheContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c := New(srv.URL, "auth.invalid", "cid", &auth.Token{AccessToken: "tok", Expiry: time.Now().Add(time.Hour)})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.CreateProject(ctx, "p"); err == nil {
		t.Error("no error")
	}
}

func TestRateLimitPause(t *testing.T) {
	for _, tc := range []struct {
		after string
		try   int
		want  time.Duration
	}{{"", 0, 500 * time.Millisecond}, {"", 3, 4 * time.Second}, {"2", 0, 2 * time.Second}, {"600", 0, 5 * time.Second}, {"x", 1, time.Second}} {
		if got := rateLimitPause(&http.Response{Header: http.Header{"Retry-After": {tc.after}}}, tc.try); got != tc.want {
			t.Errorf("after %q, try %d: %v, want %v", tc.after, tc.try, got, tc.want)
		}
	}
}
