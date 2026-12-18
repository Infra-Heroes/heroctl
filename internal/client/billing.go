package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// Org represents a hero-api organisation.
type Org struct {
	ID          string `json:"ID"`
	ZitadelID   string `json:"ZitadelID"`
	Name        string `json:"Name"`
	VmCap       int32  `json:"VmCap"`
	RunningVMs  int64  `json:"RunningVMs"`
	MaxProjects int32  `json:"MaxProjects"`
	CreatedAt   string `json:"CreatedAt"`
}

// Balance is the response from GET /api/v1/orgs/{id}/balance.
//
// hero-api stores prepaid balances as micro-euro (1 EUR = 1 000 000) so
// sub-cent usage is billed with integer arithmetic, and sends both that
// integer and a float for display. MicroEUR is the authoritative one; EUR is
// only ever a fallback for a response that omits it.
type Balance struct {
	MicroEUR int64   `json:"balance_micro_eur"`
	EUR      float64 `json:"balance_eur"`
	// Newer APIs keep customer-paid balance separate from promotional credit.
	// A pointer distinguishes a genuine zero spendable balance from an older
	// API response that does not expose the credit breakdown yet.
	BillingMode         string `json:"billing_mode"`
	PromotionalMicroEUR int64  `json:"promotional_credit_micro_eur"`
	SpendableMicroEUR   *int64 `json:"spendable_credit_micro_eur"`
	// GraceUntil is present only while the org is inside the grace window that
	// follows a balance hitting zero. Empty means not in grace, so its absence
	// needs no separate check.
	GraceUntil string `json:"grace_until"`
	// BurnMicroEURHour is what everything running costs per hour now, and
	// HoursLeft how long the balance lasts at that rate. Nil from older APIs;
	// HoursLeft also while nothing costs.
	BurnMicroEURHour *int64   `json:"burn_micro_eur_hour"`
	HoursLeft        *float64 `json:"hours_left"`
}

// LedgerEntry is one row of the balance history.
type LedgerEntry struct {
	ID            string  `json:"id"`
	DeltaMicroEUR int64   `json:"delta_micro_eur"`
	DeltaEUR      float64 `json:"delta_eur"`
	Reason        string  `json:"reason"`
	CreatedAt     string  `json:"created_at"`
}

// Ledger is the response from GET /api/v1/balance/ledger.
type Ledger struct {
	Entries []LedgerEntry `json:"entries"`
	Total   int64         `json:"total"`
	Limit   int32         `json:"limit"`
	Offset  int32         `json:"offset"`
}

// Pricing is the response from GET /api/v1/pricing: the rates the billing
// worker actually charges by, read from the same constants, plus the bounds on
// a top-up.
//
// Only the integer micro-euro fields are taken. The endpoint also sends *_eur
// floats for display, but formatting those here would reintroduce exactly the
// rounding the integers exist to avoid.
type Pricing struct {
	VCPUHourMicroEUR   int64 `json:"vcpu_hour_micro_eur"`
	GBRAMHourMicroEUR  int64 `json:"gb_ram_hour_micro_eur"`
	GBDiskHourMicroEUR int64 `json:"gb_disk_hour_micro_eur"`
	MinTopUpMicroEUR   int64 `json:"min_topup_micro_eur"`
	MaxTopUpMicroEUR   int64 `json:"max_topup_micro_eur"`
}

// Payment is one row of the payment history.
//
// Status is what the customer needs to know rather than Mollie's own field: a
// refund or chargeback leaves Mollie on "paid", and hero-api reports
// "refunded" for those instead.
type Payment struct {
	ID       string `json:"id"`
	MollieID string `json:"mollie_id"`
	// AmountEUR is a decimal string, not a float: it is the gross amount that
	// went on an invoice, and must be reproduced exactly as invoiced.
	AmountEUR     string `json:"amount_eur"`
	Status        string `json:"status"`
	CheckoutURL   string `json:"checkout_url"`
	InvoiceNumber string `json:"invoice_number"`
	CreatedAt     string `json:"created_at"`
	// InvoicedAt, VATRate and VATReverseCharge describe the invoice; empty until
	// there is one. RefundedEUR is what was paid back, a decimal string.
	InvoicedAt       string `json:"invoiced_at"`
	VATRate          string `json:"vat_rate"`
	VATReverseCharge bool   `json:"vat_reverse_charge"`
	RefundedEUR      string `json:"refunded_eur"`
}

// Checkout is the response from POST /api/v1/payments/checkout.
type Checkout struct {
	PaymentID   string `json:"payment_id"`
	CheckoutURL string `json:"checkout_url"`
	AmountEUR   string `json:"amount_eur"`
}

// BillingProfile is the org's invoiceable identity. hero-api requires one
// before it will open a checkout, because every sale must be invoiced and the
// VAT treatment follows the recipient's country and business status.
type BillingProfile struct {
	RecipientType      string `json:"recipient_type"`
	Name               string `json:"name"`
	Email              string `json:"email"`
	Street             string `json:"street"`
	PostalCode         string `json:"postal_code"`
	City               string `json:"city"`
	Country            string `json:"country"`
	VATNumber          string `json:"vat_number"`
	OrganizationNumber string `json:"organization_number"`
	// Derived by hero-api from the fields above; read-only.
	VATRate          string `json:"vat_rate,omitempty"`
	VATReverseCharge bool   `json:"vat_reverse_charge,omitempty"`
}

// Signup creates a new account without requiring authentication.
func (c *Client) Signup(ctx context.Context, req SignupRequest) (*SignupResponse, error) {
	var out SignupResponse
	return &out, c.doOpen(ctx, http.MethodPost, "/api/v1/signup", req, &out)
}

// GetOrg fetches the authenticated user's org.
func (c *Client) GetOrg(ctx context.Context) (*Org, error) {
	var out Org
	return &out, c.do(ctx, http.MethodGet, "/api/v1/orgs/me", nil, &out)
}

// CreateOrg creates (or returns the existing) org for the authenticated user.
func (c *Client) CreateOrg(ctx context.Context, name string) (*Org, error) {
	var out Org
	return &out, c.do(ctx, http.MethodPost, "/api/v1/orgs", map[string]string{"name": name}, &out)
}

// GetBalance returns the current prepaid balance for the given internal org ID.
func (c *Client) GetBalance(ctx context.Context, orgID string) (*Balance, error) {
	var out Balance
	return &out, c.do(ctx, http.MethodGet, "/api/v1/orgs/"+orgID+"/balance", nil, &out)
}

// GetLedger returns the org's balance history, newest first.
func (c *Client) GetLedger(ctx context.Context, limit, offset int) (*Ledger, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	path := "/api/v1/balance/ledger"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out Ledger
	return &out, c.do(ctx, http.MethodGet, path, nil, &out)
}

// GetPricing returns the published rates and top-up bounds. hero-api owns
// every one of these numbers; nothing here may invent or cache a price.
func (c *Client) GetPricing(ctx context.Context) (*Pricing, error) {
	var out Pricing
	return &out, c.do(ctx, http.MethodGet, "/api/v1/pricing", nil, &out)
}

// ListPayments returns the org's payment history.
func (c *Client) ListPayments(ctx context.Context) ([]Payment, error) {
	var out struct {
		Payments []Payment `json:"payments"`
	}
	return out.Payments, c.do(ctx, http.MethodGet, "/api/v1/payments", nil, &out)
}

// CreateCheckout opens a Mollie checkout for a top-up of amountEUR and returns
// where to send the browser.
//
// amountEUR is a decimal string rather than a number because that is what
// hero-api and Mollie both want, and because a float64 cannot hold "25.00"
// exactly — the one place a cent may not be lost is the amount being charged.
func (c *Client) CreateCheckout(ctx context.Context, amountEUR string) (*Checkout, error) {
	var out Checkout
	body := map[string]string{"amount_eur": amountEUR}
	return &out, c.do(ctx, http.MethodPost, "/api/v1/payments/checkout", body, &out)
}

// GetBillingProfile returns the org's billing identity.
func (c *Client) GetBillingProfile(ctx context.Context) (*BillingProfile, error) {
	var out BillingProfile
	return &out, c.do(ctx, http.MethodGet, "/api/v1/billing/profile", nil, &out)
}

// PutBillingProfile creates or replaces the org's billing identity.
func (c *Client) PutBillingProfile(ctx context.Context, p BillingProfile) (*BillingProfile, error) {
	var out BillingProfile
	return &out, c.do(ctx, http.MethodPut, "/api/v1/billing/profile", p, &out)
}

// OrgLimits is the response from PATCH /api/v1/orgs/{id}/limits.
type OrgLimits struct {
	ID          string `json:"ID"`
	Name        string `json:"Name"`
	MaxProjects int32  `json:"MaxProjects"`
	VmCap       int32  `json:"VmCap"`
	MaxCpu      int32  `json:"MaxCpu"`
	MaxMemoryMb int32  `json:"MaxMemoryMb"`
}

// UpdateOrgLimits updates org limits (platform admins only). Nil fields are
// left unchanged.
func (c *Client) UpdateOrgLimits(ctx context.Context, orgID string, maxProjects, vmCap, maxCPU, maxMemoryMB *int32) (*OrgLimits, error) {
	body := map[string]any{}
	if maxProjects != nil {
		body["max_projects"] = *maxProjects
	}
	if vmCap != nil {
		body["vm_cap"] = *vmCap
	}
	if maxCPU != nil {
		body["max_cpu"] = *maxCPU
	}
	if maxMemoryMB != nil {
		body["max_memory_mb"] = *maxMemoryMB
	}
	var out OrgLimits
	return &out, c.do(ctx, http.MethodPatch, "/api/v1/orgs/"+orgID+"/limits", body, &out)
}
