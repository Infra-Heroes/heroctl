package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

// The --json cases of the commands about money: budget, usage, invoices, auto top-up
// and estimate.

var (
	autoTopupOn = map[string]any{"configured": true, "enabled": true, "has_mandate": true, "payment_method": "Visa ****4242",
		"amount_eur": "25.00", "threshold_eur": "10.00", "schedule": "none", "next_run_at": nil, "last_charge_at": t1, "last_error": "", "mode": "live"}
	autoTopupKeys = ks("configured", "enabled", "payment_method", "amount_eur", "threshold_eur", "schedule", "next_run_at", "last_charge_at", "last_error")

	budgetKeys = ks("scope", "project", "limit_micro_eur", "spent_micro_eur", "percent", "warn_at_percent")
	orgBudget  = map[string]any{"monthly_budget_micro_eur": 50000000, "spent_micro_eur": 20000000, "percent": 40, "notice_at": []int{80, 100}}

	invoicedPayments = map[string]any{"payments": []map[string]any{
		{"id": "p-3", "mollie_id": "tr_new", "amount_eur": "5.00", "status": "paid", "created_at": t1},
		{"id": "p-1", "mollie_id": "tr_abc", "amount_eur": "25.00", "status": "paid", "invoice_number": "2026-0001", "invoiced_at": t0,
			"vat_rate": "19.00", "vat_reverse_charge": false, "refunded_eur": "25.00", "created_at": t0},
	}}

	usageBody = map[string]any{"from": "2026-12-01T00:00:00Z", "to": "2026-12-15T00:00:00Z", "granularity": "month",
		"group_by": []string{"project", "deployment"}, "rows": []map[string]any{
			{"period_start": "2026-12-01T00:00:00Z", "period_end": "2027-01-01T00:00:00Z", "project_name": "app", "app_name": "cheap", "cost_micro_eur": 1500},
			{"period_start": "2026-12-01T00:00:00Z", "period_end": "2027-01-01T00:00:00Z", "project_name": "app", "app_name": "web", "cost_micro_eur": 4250000,
				"usage_amount": 336.5, "unit": "vCPU-hours"},
		}, "totals": map[string]any{"cost_micro_eur": 4251500, "settled_micro_eur": 4000000, "unsettled_micro_eur": 251500}}
)

func costCases() []jsonCase {
	topup := func(t *testing.T, a *appAPI) {
		a.on("GET "+"/api/v1/billing/auto-topup", autoTopupOn).on("PUT /api/v1/billing/auto-topup", autoTopupOn).
			on("DELETE /api/v1/billing/auto-topup", map[string]any{})
	}
	put := []string{"PUT /api/v1/billing/auto-topup"}
	const projectBudget = "/api/v1/projects/proj-1/budget"
	return []jsonCase{
		{name: "balance auto-topup", root: balanceCmd, args: []string{"auto-topup"}, setup: topup, keys: autoTopupKeys,
			fields: map[string]any{"configured": true, "enabled": true, "payment_method": "Visa ****4242", "amount_eur": "25.00",
				"threshold_eur": "10.00", "schedule": "none", "next_run_at": nil, "last_charge_at": t1, "last_error": nil}},
		{name: "balance auto-topup set", root: balanceCmd, args: []string{"auto-topup", "set", "--threshold", "10"}, setup: topup,
			keys: autoTopupKeys, fields: map[string]any{"enabled": true}, changes: put},
		{name: "balance auto-topup off", root: balanceCmd, args: []string{"auto-topup", "off"}, setup: topup,
			keys: autoTopupKeys, fields: map[string]any{"configured": true}, changes: put},
		{name: "balance auto-topup remove", root: balanceCmd, args: []string{"auto-topup", "remove", "--yes"}, setup: topup,
			keys: ks("removed"), fields: map[string]any{"removed": true}, changes: []string{"DELETE /api/v1/billing/auto-topup"}},
		{name: "balance auto-topup setup", root: balanceCmd, args: []string{"auto-topup", "setup", "25"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("POST /api/v1/billing/auto-topup/setup", map[string]any{"payment_id": "tr_1", "checkout_url": "https://pay.test/tr_1", "amount_eur": "25.00"})
			},
			keys: ks("payment_id", "amount_eur", "checkout_url"), fields: map[string]any{"payment_id": "tr_1", "checkout_url": "https://pay.test/tr_1"},
			changes: []string{"POST /api/v1/billing/auto-topup/setup"}},
		{name: "billing invoices", root: billingCmd, args: []string{"invoices"},
			setup: func(t *testing.T, a *appAPI) { a.on("GET /api/v1/payments", invoicedPayments) },
			array: true, items: 1, keys: ks("invoice_number", "invoiced_at", "amount_eur", "vat_rate", "vat_reverse_charge", "refunded_eur", "payment_id"),
			fields: map[string]any{"invoice_number": "2026-0001", "invoiced_at": t0, "amount_eur": "25.00", "vat_rate": "19.00",
				"refunded_eur": "25.00", "payment_id": "tr_abc"}},
		{name: "billing invoices download", root: billingCmd, args: []string{"invoices", "download", "2026-0001", "-o", "{tmp}/i.pdf"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET /api/v1/payments", invoicedPayments).on("GET /api/v1/payments/tr_abc/invoice.pdf", "PDF")
			},
			keys:   ks("invoice_number", "payment_id", "credit_note", "file", "bytes"),
			fields: map[string]any{"invoice_number": "2026-0001", "payment_id": "tr_abc", "credit_note": false, "file": "{tmp}/i.pdf"}},
		{name: "billing usage", root: billingCmd, args: []string{"usage"},
			setup:  func(t *testing.T, a *appAPI) { a.on("GET /api/v1/billing/usage", usageBody) },
			keys:   ks("from", "to", "granularity", "group_by", "total_micro_eur", "settled_micro_eur", "unsettled_micro_eur", "rows"),
			fields: map[string]any{"granularity": "month", "total_micro_eur": 4251500.0, "settled_micro_eur": 4000000.0, "unsettled_micro_eur": 251500.0}},
		{name: "budget show", root: budgetCmd, args: []string{"show"},
			setup: func(t *testing.T, a *appAPI) { a.on("GET /api/v1/orgs/me/budget", orgBudget) }, keys: budgetKeys,
			fields: map[string]any{"scope": "org", "project": nil, "limit_micro_eur": 50000000.0, "spent_micro_eur": 20000000.0, "percent": 40.0}},
		{name: "budget set", root: budgetCmd, args: []string{"set", "50", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("PUT "+projectBudget, map[string]any{"project": "app", "period": "2026-12", "monthly_limit_micro_eur": 50000000,
					"spent_micro_eur": 0, "percent": 0, "warn_at": []int{80, 100}})
			},
			keys: budgetKeys, fields: map[string]any{"scope": "project", "project": "app", "limit_micro_eur": 50000000.0, "percent": 0.0},
			changes: []string{"PUT " + projectBudget}},
		{name: "budget rm", root: budgetCmd, args: []string{"rm", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+projectBudget, map[string]any{"project": "app", "monthly_limit_micro_eur": 50000000})
				a.on("DELETE "+projectBudget, map[string]any{})
			},
			keys: ks("scope", "project", "removed"), fields: map[string]any{"scope": "project", "project": "app", "removed": true},
			changes: []string{"DELETE " + projectBudget}},
		{name: "estimate", root: estimateCmd, args: []string{"{tmp}/hero.toml"},
			setup: func(t *testing.T, a *appAPI) {
				if err := os.WriteFile(filepath.Join(a.dir, "hero.toml"), []byte(webToml), 0o600); err != nil {
					t.Fatal(err)
				}
				a.on("GET /api/v1/billing/estimate", map[string]any{"hourly_micro_eur": 14000, "monthly_micro_eur": 10220000})
			},
			keys:   ks("file", "app_name", "scale_to_zero", "uncounted_volumes", "min", "max"),
			fields: map[string]any{"file": "{tmp}/hero.toml", "app_name": "web", "scale_to_zero": false}},
	}
}
