package cmd

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func TestWriteMaintenanceWarnings(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	w := func(start, end time.Duration, msg string) client.MaintenanceWindow {
		return client.MaintenanceWindow{StartsAt: now.Add(start), EndsAt: now.Add(end), Message: msg}
	}
	var buf bytes.Buffer
	writeMaintenanceWarnings(&buf, []client.MaintenanceWindow{
		w(-time.Hour, time.Hour, "jetzt"),
		w(2*time.Hour, 3*time.Hour, "spaeter"),
		w(10*24*time.Hour, 10*24*time.Hour+time.Hour, "weit weg"),
		w(-3*time.Hour, -2*time.Hour, "vorbei"),
	}, now)
	out := buf.String()
	if !strings.Contains(out, "maintenance until") || !strings.Contains(out, "jetzt") ||
		!strings.Contains(out, "maintenance planned") || !strings.Contains(out, "spaeter") {
		t.Fatalf("missing warnings:\n%s", out)
	}
	if strings.Contains(out, "weit weg") || strings.Contains(out, "vorbei") {
		t.Fatalf("too much:\n%s", out)
	}
}

func TestWarnMaintenanceAsksTheServerAndCanBeTurnedOff(t *testing.T) {
	start := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	end := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/maintenance" || r.Header.Get("Authorization") != "" {
			t.Errorf("asked %s with auth %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"windows":[{"id":"a","starts_at":"` + start + `","ends_at":"` + end + `","message":"Worker-Update"}]}`))
	}))
	defer srv.Close()

	var buf bytes.Buffer
	warnMaintenance(context.Background(), &buf, srv.URL+"/")
	if !strings.Contains(buf.String(), "Worker-Update") {
		t.Fatalf("no warning: %q", buf.String())
	}

	t.Setenv("HERO_NO_MAINTENANCE_WARNING", "1")
	buf.Reset()
	warnMaintenance(context.Background(), &buf, srv.URL)
	if buf.Len() != 0 {
		t.Fatalf("warned although turned off: %q", buf.String())
	}
}

func TestWarnMaintenanceIsSilentOnErrors(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"404":     func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) },
		"garbage": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) },
		"slow": func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
		},
	} {
		srv := httptest.NewServer(h)
		var buf bytes.Buffer
		warnMaintenance(context.Background(), &buf, srv.URL)
		srv.Close()
		if buf.Len() != 0 {
			t.Errorf("%s: %q", name, buf.String())
		}
	}
	var buf bytes.Buffer
	warnMaintenance(context.Background(), &buf, "http://[::1]:0 bad")
	if buf.Len() != 0 {
		t.Errorf("bad url: %q", buf.String())
	}
}
