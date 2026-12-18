package client

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// maxDownload bounds a document read into memory: an invoice or a report is far
// smaller, and a server that sends more is not sending one.
const maxDownload = 32 << 20

// download reads a document, such as a PDF, as it is.
func (c *Client) download(ctx context.Context, path string) ([]byte, error) {
	resp, err := c.request(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxDownload+1))
	if err != nil {
		return nil, fmt.Errorf("read document: %w", err)
	}
	if len(b) > maxDownload {
		return nil, fmt.Errorf("the document is larger than %d MB", maxDownload>>20)
	}
	return b, nil
}

// GetInvoicePDF returns the invoice of a payment, named by its payment id (tr_...).
func (c *Client) GetInvoicePDF(ctx context.Context, paymentID string) ([]byte, error) {
	return c.download(ctx, "/api/v1/payments/"+url.PathEscape(paymentID)+"/invoice.pdf")
}

// GetCreditNotePDF returns the credit note of a refunded payment.
func (c *Client) GetCreditNotePDF(ctx context.Context, paymentID string) ([]byte, error) {
	return c.download(ctx, "/api/v1/payments/"+url.PathEscape(paymentID)+"/credit-note.pdf")
}

// GetUsageReportPDF returns the monthly usage report (month is YYYY-MM): the
// detailed one, or a single page with short.
func (c *Client) GetUsageReportPDF(ctx context.Context, month string, short bool) ([]byte, error) {
	q := url.Values{"month": {month}}
	if short {
		q.Set("variant", "short")
	}
	return c.download(ctx, "/api/v1/billing/usage-report.pdf?"+q.Encode())
}
