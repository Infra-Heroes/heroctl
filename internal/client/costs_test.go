package client

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Infra-Heroes/heroctl/internal/auth"
)

func costClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(srv.URL, "auth.test", "id", &auth.Token{AccessToken: "tok", Expiry: time.Now().Add(time.Hour)})
}

func TestCostAndOperationRequests(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		call func(*Client) error
		want string
	}{
		{"org budget", func(c *Client) error { _, err := c.GetOrgBudget(ctx); return err }, "GET /api/v1/orgs/me/budget"},
		{"set org budget", func(c *Client) error { _, err := c.SetOrgBudget(ctx, 5); return err }, "PUT /api/v1/orgs/me/budget"},
		{"project budget", func(c *Client) error { _, err := c.GetProjectBudget(ctx, "p1"); return err }, "GET /api/v1/projects/p1/budget"},
		{"set project budget", func(c *Client) error { _, err := c.SetProjectBudget(ctx, "p1", 5); return err }, "PUT /api/v1/projects/p1/budget"},
		{"delete project budget", func(c *Client) error { return c.DeleteProjectBudget(ctx, "p1") }, "DELETE /api/v1/projects/p1/budget"},
		{"usage", func(c *Client) error {
			_, err := c.GetUsage(ctx, UsageQuery{From: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
				Granularity: "day", GroupBy: []string{"project", "label:team"}})
			return err
		}, "GET /api/v1/billing/usage?from=2026-12-01T00%3A00%3A00Z&granularity=day&group_by=project&group_by=label%3Ateam&to=2026-12-02T00%3A00%3A00Z"},
		{"usage csv", func(c *Client) error { _, err := c.GetUsageCSV(ctx, UsageQuery{}); return err }, "GET /api/v1/billing/usage?format=csv"},
		{"usage pdf", func(c *Client) error { _, err := c.GetUsageReportPDF(ctx, "2026-11", false); return err }, "GET /api/v1/billing/usage-report.pdf?month=2026-11"},
		{"estimate", func(c *Client) error { _, err := c.EstimateCost(ctx, 1, 512, 5); return err }, "GET /api/v1/billing/estimate?memory_mb=512&storage_gb=5&vcpu=1"},
		{"invoice", func(c *Client) error { _, err := c.GetInvoicePDF(ctx, "tr_1"); return err }, "GET /api/v1/payments/tr_1/invoice.pdf"},
		{"credit note", func(c *Client) error { _, err := c.GetCreditNotePDF(ctx, "../x"); return err }, "GET /api/v1/payments/..%2Fx/credit-note.pdf"},
		{"requests", func(c *Client) error { _, err := c.GetDeploymentRequests(ctx, "p1", "web", 7); return err }, "GET /api/v1/projects/p1/deployments/web/requests?days=7"},
		{"autoscale", func(c *Client) error { _, err := c.SetAutoscale(ctx, "p1", "web", nil); return err }, "PUT /api/v1/projects/p1/deployments/web/autoscale"},
		{"auto top-up", func(c *Client) error { _, err := c.GetAutoTopup(ctx); return err }, "GET /api/v1/billing/auto-topup"},
		{"auto top-up setup", func(c *Client) error { _, err := c.SetupAutoTopup(ctx, "25.00"); return err }, "POST /api/v1/billing/auto-topup/setup"},
		{"auto top-up set", func(c *Client) error { _, err := c.UpdateAutoTopup(ctx, AutoTopupSettings{}); return err }, "PUT /api/v1/billing/auto-topup"},
		{"auto top-up delete", func(c *Client) error { return c.DeleteAutoTopup(ctx) }, "DELETE /api/v1/billing/auto-topup"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got, bearer string
			c := costClient(t, func(w http.ResponseWriter, r *http.Request) {
				got, bearer = r.Method+" "+r.URL.RequestURI(), r.Header.Get("Authorization")
				_, _ = w.Write([]byte(`{}`))
			})
			if err := tc.call(c); err != nil {
				t.Fatal(err)
			}
			if got != tc.want || bearer != "Bearer tok" {
				t.Errorf("request %q (%s), want %q", got, bearer, tc.want)
			}
		})
	}
}

func TestPublicPricingSendsNoLogin(t *testing.T) {
	var bearer string
	c := costClient(t, func(w http.ResponseWriter, r *http.Request) {
		bearer = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"vcpu_hour_micro_eur":7}`))
	})
	p, err := c.GetPublicPricing(context.Background())
	if err != nil || p.VCPUHourMicroEUR != 7 || bearer != "" {
		t.Errorf("pricing = %+v, %v, login %q", p, err, bearer)
	}
}

func TestDownload(t *testing.T) {
	doc := []byte("%PDF-1.7\x00\xff")
	c := costClient(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(doc) })
	if b, err := c.GetInvoicePDF(context.Background(), "tr_1"); err != nil || !bytes.Equal(b, doc) {
		t.Errorf("document = %q, %v", b, err)
	}
	c = costClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"no invoice issued for this payment yet"}`))
	})
	var se *StatusError
	if _, err := c.GetInvoicePDF(context.Background(), "tr_1"); !errors.As(err, &se) || se.Code != 404 || !strings.Contains(err.Error(), "no invoice issued") {
		t.Errorf("a refusal is the API's own error: %v", err)
	}
	c = costClient(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(make([]byte, maxDownload+1)) })
	if _, err := c.GetInvoicePDF(context.Background(), "tr_1"); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("an endless document: %v", err)
	}
	c = costClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("cut"))
	})
	if _, err := c.GetInvoicePDF(context.Background(), "tr_1"); err == nil {
		t.Error("a document that was cut off was accepted")
	}
}
