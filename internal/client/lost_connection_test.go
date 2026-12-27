package client

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Infra-Heroes/heroctl/internal/auth"
)

// breaking hangs up without an answer for the first n requests, then answers.
func breaking(t *testing.T, n int32) (*Client, *atomic.Int32) {
	t.Helper()
	var got atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if got.Add(1) <= n {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		_, _ = io.WriteString(w, `{"deployment_id":"d1","readiness":"ready"}`)
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL, "auth.invalid", "cid", &auth.Token{AccessToken: "tok", Expiry: time.Now().Add(time.Hour)}), &got
}

func TestAReadIsSentAgainWhenTheConnectionBreaks(t *testing.T) {
	c, got := breaking(t, 1)
	st, err := c.GetDeploymentReadiness(context.Background(), "p", "d1")
	if err != nil || st.Readiness != "ready" || got.Load() != 2 {
		t.Errorf("%+v, %v after %d requests", st, err, got.Load())
	}
}

// Nobody knows whether it was carried out: it is not sent twice, and the message
// does not claim that it failed.
func TestAChangeIsNotSentAgainWhenTheConnectionBreaks(t *testing.T) {
	c, got := breaking(t, 100)
	_, err := c.CreateProject(context.Background(), "p")
	if err == nil || !strings.Contains(err.Error(), "may have been done all the same") || got.Load() != 1 {
		t.Errorf("err = %v after %d requests", err, got.Load())
	}
}

func TestWaitingForTheConnectionEndsWithTheContext(t *testing.T) {
	c, got := breaking(t, 100)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := c.GetDeploymentReadiness(ctx, "p", "d1"); !errors.Is(err, context.DeadlineExceeded) || got.Load() != 1 {
		t.Errorf("err = %v after %d requests", err, got.Load())
	}
}

func TestLostConnection(t *testing.T) {
	for text, want := range map[string]bool{
		"http2: server sent GOAWAY and closed the connection; LastStreamID=5, ErrCode=NO_ERROR": true,
		"http2: client connection lost": true,
		"no such host":                  false,
	} {
		if lostConnection(errors.New(text)) != want {
			t.Errorf("%q: %v", text, !want)
		}
	}
	// Never connected: nothing was sent, and the platform may be down for long.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	c := New("http://"+addr, "auth.invalid", "cid", &auth.Token{AccessToken: "tok", Expiry: time.Now().Add(time.Hour)})
	if _, err := c.GetDeploymentReadiness(context.Background(), "p", "d1"); err == nil || lostConnection(err) {
		t.Errorf("err = %v", err)
	}
}
