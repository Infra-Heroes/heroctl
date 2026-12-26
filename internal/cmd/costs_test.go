package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// runAPI runs the command against the fake API and returns stdout and stderr together.
func runAPI(t *testing.T, a *appAPI, build func(*Deps) *cobra.Command, args ...string) (string, error) {
	t.Helper()
	return runTokenCmd(t, build(newTestDeps(a.srv)), args...)
}

func sentJSON(t *testing.T, a *appAPI, route string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(a.bodies[route]), &m); err != nil {
		t.Fatalf("%s: %v (%q)", route, err, a.bodies[route])
	}
	return m
}

func TestBudgetShowAndSet(t *testing.T) {
	a := newAppAPI(t)
	a.on("GET /api/v1/orgs/me/budget", orgBudget).on("PUT /api/v1/orgs/me/budget", orgBudget)
	out, err := runAPI(t, a, budgetCmd, "show")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "show", out, "the organisation", "20.00 EUR (40%)", "50.00 EUR", "80%, 100%", "stops nothing")

	if _, err := runAPI(t, a, budgetCmd, "set", "12.5"); err != nil {
		t.Fatal(err)
	}
	if got := sentJSON(t, a, "PUT /api/v1/orgs/me/budget")["monthly_budget_eur"]; got != 12.5 {
		t.Errorf("sent %v", got)
	}
	for _, bad := range []string{"0", "-5", "abc", "1.234"} {
		if _, err := runAPI(t, a, budgetCmd, "set", "--", bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	out, err = runAPI(t, a, budgetCmd, "rm")
	if err != nil || !strings.Contains(out, "The organisation has no budget any more. It was 50.00 EUR.") {
		t.Errorf("rm: %v %q", err, out)
	}
	a.on("GET /api/v1/orgs/me/budget", map[string]any{"monthly_budget_micro_eur": 0})
	if out, err := runAPI(t, a, budgetCmd, "rm"); err != nil || out != "The organisation has no budget.\n" {
		t.Errorf("rm without a budget: %v %q", err, out)
	}
	if got := sentJSON(t, a, "PUT /api/v1/orgs/me/budget")["monthly_budget_eur"]; got != 0.0 {
		t.Errorf("rm sent %v, the API removes the budget with 0", got)
	}
}

func TestBudgetOfAProject(t *testing.T) {
	a := newAppAPI(t)
	a.on("GET /api/v1/projects/proj-1/budget", map[string]any{"project": "app", "spent_micro_eur": 1230000, "monthly_limit_micro_eur": nil,
		"percent": nil, "warn_at": []int{80, 100}})
	out, err := runAPI(t, a, budgetCmd, "show", "--project", "app")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "show", out, "project app", "1.23 EUR", "none", "heroctl budget set <euro> --project app")
	r := a.run(t, budgetCmd, "", "show", "--project", "app", "--json")
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"limit_micro_eur": nil, "percent": nil, "project": "app"})
	for _, args := range [][]string{{"show"}, {"set", "5"}, {"rm"}} {
		if _, err := runAPI(t, a, budgetCmd, append(args, "--project", "nope")...); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Errorf("%v in an unknown project: %v", args, err)
		}
	}
}

// With a workspace that names a project, "budget set 50" must still be about the
// organisation and not silently about that project.
func TestBudgetIgnoresTheProjectOfTheWorkspace(t *testing.T) {
	seedWorkspaces(t)
	root := newRootCmd()
	for _, path := range []string{"show", "set", "rm"} {
		cmd := commandByPath(root, "heroctl budget "+path)
		if _, err := activateWorkspace(cmd, ""); err != nil {
			t.Fatal(err)
		}
		if got := cmd.Flags().Lookup("project").Value.String(); got != "" {
			t.Errorf("budget %s took the project %q from the workspace", path, got)
		}
	}
}

func TestUsageTable(t *testing.T) {
	a := newAppAPI(t)
	a.on("GET /api/v1/billing/usage", usageBody)
	out, err := runAPI(t, a, billingCmd, "usage")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "usage", out, "from 2026-12-01 to 2026-12-14", "PROJECT", "APP", "336.50 vCPU-hours", "4.250000", "Total: 4.25 EUR", "0.25 EUR not yet")
	if strings.Index(out, "web") > strings.Index(out, "cheap") {
		t.Errorf("the most expensive app comes first:\n%s", out)
	}
	a.on("GET /api/v1/billing/usage", map[string]any{"from": "2026-12-01T00:00:00Z", "to": "2026-12-02T00:00:00Z", "rows": []any{}, "totals": map[string]any{}})
	if out, err = runAPI(t, a, billingCmd, "usage"); err != nil || !strings.Contains(out, "Nothing was charged from 2026-12-01 to 2026-12-01") {
		t.Errorf("empty: %v %q", err, out)
	}
}

func TestUsageGroupsAndPeriods(t *testing.T) {
	a := newAppAPI(t)
	row := func(start string, cost int, agent any) map[string]any {
		return map[string]any{"period_start": start, "cost_micro_eur": cost, "agent": agent, "usage_type": "vcpu", "line_type": "usage",
			"resource_kind": "vm", "resource_id": "r1", "labels": map[string]any{"team": "blue"}}
	}
	a.on("GET /api/v1/billing/usage", map[string]any{"from": "bad", "to": "bad", "granularity": "day",
		"group_by": []string{"agent", "usage_type", "line_type", "resource", "label:team"},
		"rows":     []any{row("2026-12-02T00:00:00Z", 9, nil), row("2026-12-01T00:00:00Z", 1, "cursor")}, "totals": map[string]any{}})
	out, err := runAPI(t, a, billingCmd, "usage")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "usage", out, "AGENT", "TEAM", "cursor", "blue", "vm r1", "from bad")
	if strings.Index(out, "2026-12-01") > strings.Index(out, "2026-12-02") {
		t.Errorf("periods are in order:\n%s", out)
	}
	for g, want := range map[string]string{"hour": "2026-12-01 10:00", "day": "2026-12-01", "month": "2026-12"} {
		if got := usagePeriod(t0, g); got != want {
			t.Errorf("usagePeriod(%s) = %q, want %q", g, got, want)
		}
	}
	if got := usagePeriod("x", "day"); got != "x" {
		t.Errorf("an unreadable time is shown as it is, got %q", got)
	}
}

// Every version of an app is a deployment of its own; the table shows the app once.
func TestUsageAddsUpTheDeploymentsOfAnApp(t *testing.T) {
	hours := func(v float64) *float64 { return &v }
	bot := "bot"
	rows := mergeUsage([]client.UsageRow{
		{AppName: "web", CostMicroEUR: 3, UsageAmount: hours(1), Unit: "h"}, {AppName: "web", CostMicroEUR: 4, UsageAmount: hours(2), Unit: "h"},
		{AppName: "api", CostMicroEUR: 1, UsageAmount: hours(1), Unit: "h"}, {AppName: "api", CostMicroEUR: 1, UsageAmount: hours(1), Unit: "GB"},
		{AppName: "web", CostMicroEUR: 9, Agent: &bot},
	})
	if len(rows) != 3 || rows[0].CostMicroEUR != 7 || *rows[0].UsageAmount != 3 || rows[1].UsageAmount != nil || rows[1].Unit != "" || rows[2].CostMicroEUR != 9 {
		t.Errorf("rows = %+v", rows)
	}
}

func TestUsageQuery(t *testing.T) {
	q, err := usageOptions{from: "2026-12-01", to: "2026-12-07"}.query()
	if err != nil || q.From.Format("2006-01-02") != "2026-12-01" || q.To.Format("2006-01-02") != "2026-12-08" {
		t.Errorf("the last day is included: %+v %v", q, err)
	}
	if q, err = (usageOptions{month: "2026-12"}).query(); err != nil || q.To.Format("2006-01-02") != "2027-01-01" {
		t.Errorf("month: %+v %v", q, err)
	}
	for name, o := range map[string]usageOptions{
		"month and from": {month: "2026-12", from: "2026-12-01"}, "bad month": {month: "12/2026"}, "bad from": {from: "x"}, "bad to": {to: "x"},
		"pdf without month": {pdf: "x.pdf"}, "pdf and csv": {pdf: "x.pdf", month: "2026-12", csv: true}, "short without pdf": {short: true},
	} {
		if _, err := o.query(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// docServer answers with a document and records the request it came from.
func docServer(t *testing.T, got *string) *Deps {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/payments" {
			_ = json.NewEncoder(w).Encode(invoicedPayments)
			return
		}
		*got = r.URL.RequestURI()
		_, _ = w.Write([]byte("%PDF-1.7 raw"))
	}))
	t.Cleanup(srv.Close)
	return newTestDeps(srv)
}

func TestUsageAsCSVAndPDF(t *testing.T) {
	var uri string
	deps := docServer(t, &uri)
	out, err := runTokenCmd(t, billingCmd(deps), "usage", "--csv", "--month", "2026-11")
	if err != nil || out != "%PDF-1.7 raw" || !strings.Contains(uri, "format=csv") || !strings.Contains(uri, "from=2026-11-01") {
		t.Errorf("csv goes to stdout as it is: %v %q %s", err, out, uri)
	}
	file := filepath.Join(t.TempDir(), "u.pdf")
	args := []string{"usage", "--month", "2026-11", "--pdf", file, "--short"}
	if _, err := runTokenCmd(t, billingCmd(deps), args...); err != nil || uri != "/api/v1/billing/usage-report.pdf?month=2026-11&variant=short" {
		t.Fatalf("pdf: %v %s", err, uri)
	}
	if b, _ := os.ReadFile(file); string(b) != "%PDF-1.7 raw" {
		t.Errorf("file = %q", b)
	}
	uri = ""
	if _, err := runTokenCmd(t, billingCmd(deps), args...); err == nil || uri != "" {
		t.Errorf("an existing file is refused before the download: %v %q", err, uri)
	}
	if _, err := runTokenCmd(t, billingCmd(deps), append(args, "--force")...); err != nil {
		t.Errorf("--force: %v", err)
	}
	a := newAppAPI(t)
	if r := a.run(t, billingCmd, "", "usage", "--csv", "--json"); r.err == nil || len(a.calls) != 0 {
		t.Errorf("--csv with --json: %v %v", r.err, a.calls)
	}
	a.on("GET /api/v1/billing/usage-report.pdf", "x")
	r := a.run(t, billingCmd, "", "usage", "--month", "2026-11", "--pdf", filepath.Join(t.TempDir(), "j.pdf"), "--json")
	hasKeys(t, jsonObject(t, r.stdout), "file", "bytes")
}

func TestInvoices(t *testing.T) {
	a := newAppAPI(t)
	a.on("GET /api/v1/payments", invoicedPayments)
	out, err := runAPI(t, a, billingCmd, "invoices")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "invoices", out, "2026-0001", "19.00%", "25.00", "tr_abc")
	mustNotContain(t, "a payment without an invoice", out, "tr_new")
	a.on("GET /api/v1/payments", map[string]any{"payments": []map[string]any{{"mollie_id": "tr_eu", "invoice_number": "2026-0002", "vat_reverse_charge": true}}})
	if out, _ = runAPI(t, a, billingCmd, "invoices"); !strings.Contains(out, "reverse charge") {
		t.Errorf("reverse charge is named:\n%s", out)
	}
	a.on("GET /api/v1/payments", map[string]any{"payments": []any{}})
	if out, _ = runAPI(t, a, billingCmd, "invoices"); !strings.Contains(out, "No invoices yet") {
		t.Errorf("empty: %q", out)
	}
}

func TestInvoiceDownload(t *testing.T) {
	var uri string
	deps := docServer(t, &uri)
	t.Chdir(t.TempDir())
	for _, tc := range []struct{ args, uri, file string }{
		{"2026-0001", "/api/v1/payments/tr_abc/invoice.pdf", "2026-0001.pdf"},
		{"tr_abc --credit-note", "/api/v1/payments/tr_abc/credit-note.pdf", "2026-0001-credit-note.pdf"},
	} {
		out, err := runTokenCmd(t, billingCmd(deps), append([]string{"invoices", "download"}, strings.Fields(tc.args)...)...)
		if err != nil || uri != tc.uri || !strings.Contains(out, tc.file) {
			t.Errorf("%s: %v %s %q", tc.args, err, uri, out)
		}
		if st, err := os.Stat(tc.file); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", tc.file, st, err)
		}
	}
	for args, want := range map[string]string{"2026-0001": "exists already", "tr_new": "no invoice yet", "nope": "no invoice \"nope\""} {
		if _, err := runTokenCmd(t, billingCmd(deps), "invoices", "download", args); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", args, err, want)
		}
	}
}

func TestDocumentNameStaysInTheDirectory(t *testing.T) {
	for in, want := range map[string]string{"2026-0001": "2026-0001", "../../etc/x": "-..-etc-x", "a/b\\c": "a-b-c", "..": "invoice", "": "invoice"} {
		if got := documentName(in); got != want {
			t.Errorf("documentName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAutoTopupShow(t *testing.T) {
	a := newAppAPI(t)
	full := map[string]any{"configured": true, "enabled": true, "has_mandate": false, "amount_eur": "25.00", "threshold_eur": "10.00",
		"schedule": "weekly", "next_run_at": t1, "last_charge_at": t0, "last_error": "card declined"}
	a.on("GET /api/v1/billing/auto-topup", full)
	out, err := runAPI(t, a, balanceCmd, "auto-topup")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "show", out, "on", "none; store one with", "25.00 EUR", "10.00 EUR", "weekly", "Next charge", "Last charge", "card declined")
	a.on("GET /api/v1/billing/auto-topup", map[string]any{"configured": false})
	if out, _ = runAPI(t, a, balanceCmd, "auto-topup"); !strings.Contains(out, "auto-topup setup <amount>") {
		t.Errorf("not set up: %q", out)
	}
	for _, args := range [][]string{{"set", "--threshold", "5"}, {"off"}} {
		if _, err := runAPI(t, a, balanceCmd, append([]string{"auto-topup"}, args...)...); err == nil || !strings.Contains(err.Error(), "no payment method yet") {
			t.Errorf("%v before the setup: %v", args, err)
		}
	}
}

// The API replaces all settings at once; what is left out must keep its value.
func TestAutoTopupSetKeepsTheRest(t *testing.T) {
	a := newAppAPI(t)
	a.on("GET /api/v1/billing/auto-topup", autoTopupOn).on("PUT /api/v1/billing/auto-topup", autoTopupOn)
	const put = "PUT /api/v1/billing/auto-topup"
	for _, tc := range []struct {
		args string
		want map[string]any
	}{
		{"set --amount 50", map[string]any{"enabled": true, "amount_eur": "50.00", "threshold_eur": "10.00", "schedule": "none"}},
		{"set --threshold none --schedule monthly", map[string]any{"enabled": true, "amount_eur": "25.00", "threshold_eur": nil, "schedule": "monthly"}},
		{"set --threshold 7.5", map[string]any{"enabled": true, "amount_eur": "25.00", "threshold_eur": "7.50", "schedule": "none"}},
		{"off", map[string]any{"enabled": false, "amount_eur": "25.00", "threshold_eur": "10.00", "schedule": "none"}},
	} {
		if _, err := runAPI(t, a, balanceCmd, append([]string{"auto-topup"}, strings.Fields(tc.args)...)...); err != nil {
			t.Fatalf("%s: %v", tc.args, err)
		}
		hasFields(t, sentJSON(t, a, put), tc.want)
	}
	for _, bad := range []string{"set", "set --amount x", "set --threshold x", "set --schedule daily", "set --threshold none"} {
		a.calls = nil
		if _, err := runAPI(t, a, balanceCmd, append([]string{"auto-topup"}, strings.Fields(bad)...)...); err == nil || len(a.changes()) != 0 {
			t.Errorf("%q: %v, sent %v", bad, err, a.changes())
		}
	}
	pending := map[string]any{"configured": true, "has_mandate": false, "amount_eur": "25.00", "schedule": "none"}
	a.on("GET /api/v1/billing/auto-topup", pending)
	if _, err := runAPI(t, a, balanceCmd, "auto-topup", "set", "--threshold", "5"); err == nil || !strings.Contains(err.Error(), "not completed") {
		t.Errorf("without a payment method: %v", err)
	}
}

func TestAutoTopupSetupAndRemove(t *testing.T) {
	a := newAppAPI(t)
	a.on("POST /api/v1/billing/auto-topup/setup", map[string]any{"payment_id": "tr_1", "checkout_url": "https://pay.test/tr_1", "amount_eur": "25.00"}).
		on("DELETE /api/v1/billing/auto-topup", map[string]any{})
	out, err := runAPI(t, a, balanceCmd, "auto-topup", "setup", "25")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "setup", out, "https://pay.test/tr_1", "auto-topup set --threshold 10")
	if _, err := runAPI(t, a, balanceCmd, "auto-topup", "setup", "x"); err == nil {
		t.Error("a bad amount was accepted")
	}
	a.routes["POST /api/v1/billing/auto-topup/setup"] = appRoute{status: 428, body: map[string]any{"error": "a billing profile is required before topping up"}}
	if _, err := runAPI(t, a, balanceCmd, "auto-topup", "setup", "25"); err == nil || !strings.Contains(err.Error(), "heroctl billing set") {
		t.Errorf("without billing details: %v", err)
	}
	if out, err = runAPI(t, a, balanceCmd, "auto-topup", "remove", "--yes"); err != nil || !strings.Contains(out, "payment method is deleted") {
		t.Errorf("remove: %v %q", err, out)
	}
}
