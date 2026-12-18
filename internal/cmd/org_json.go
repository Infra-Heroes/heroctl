package cmd

import (
	"time"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/workspace"
)

// The JSON results of the org and account commands: balance, billing, pricing, orgs,
// agents, approvals, audit, members, notifications, projects, teams, tokens, ci, init,
// validate, version and workspace. Every result is built field by field: a client.*
// struct carries what must not be printed (a token, a signing key).

// withJSON marks cmd as supporting --json and appends the description of what it prints
// to its help. A command with only a short text gets that as its long text.
func withJSON(cmd *cobra.Command, result string) *cobra.Command {
	long := cmd.Long
	if long == "" {
		long = cmd.Short + "."
	}
	cmd.Long = longWithJSON(long, result)
	return markJSON(cmd)
}

// timeOrNil is the JSON value of a time the API may not have reported.
func timeOrNil(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

// emptyToNil is a string the API reports as null or as empty: null for both.
func emptyToNil(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}

// optTimeOrNil is timeOrNil for an optional time.
func optTimeOrNil(t *time.Time) *string {
	if t == nil {
		return nil
	}
	return timeOrNil(*t)
}

// ── balance, orgs, pricing, billing ──────────────────────────────────────────

// balanceFactsJSON is what the org's balance answers, shared by orgs and balance. The
// amounts are the exact micro-euro integers hero-api bills with; the rounded euro floats
// it also sends are left out.
type balanceFactsJSON struct {
	// BillingMode is null from an API that does not report it.
	BillingMode               *string `json:"billing_mode"`
	BalanceMicroEUR           int64   `json:"balance_micro_eur"`
	PromotionalCreditMicroEUR int64   `json:"promotional_credit_micro_eur"`
	// SpendableCreditMicroEUR is null from an API that does not split the credit.
	SpendableCreditMicroEUR *int64 `json:"spendable_credit_micro_eur"`
}

func newBalanceFacts(b *client.Balance) balanceFactsJSON {
	return balanceFactsJSON{
		BillingMode: strOrNil(b.BillingMode), BalanceMicroEUR: b.MicroEUR,
		PromotionalCreditMicroEUR: b.PromotionalMicroEUR, SpendableCreditMicroEUR: b.SpendableMicroEUR,
	}
}

// balanceJSON is the result of balance.
type balanceJSON struct {
	OrgID string `json:"org_id"`
	Name  string `json:"name"`
	balanceFactsJSON
	BurnMicroEURHour *int64   `json:"burn_micro_eur_hour"`
	HoursLeft        *float64 `json:"hours_left"`
	// GraceUntil is set only while the org is inside the grace window after its balance
	// hit zero.
	GraceUntil *string `json:"grace_until"`
}

func newBalanceJSON(org *client.Org, b *client.Balance) balanceJSON {
	return balanceJSON{
		OrgID: org.ID, Name: org.Name, balanceFactsJSON: newBalanceFacts(b),
		BurnMicroEURHour: b.BurnMicroEURHour, HoursLeft: b.HoursLeft, GraceUntil: strOrNil(b.GraceUntil),
	}
}

// orgJSON is the result of orgs.
type orgJSON struct {
	OrgID       string  `json:"org_id"`
	ZitadelID   string  `json:"zitadel_id"`
	Name        string  `json:"name"`
	VMCap       int32   `json:"vm_cap"`
	RunningVMs  int64   `json:"running_vms"`
	MaxProjects int32   `json:"max_projects"`
	CreatedAt   *string `json:"created_at"`
	balanceFactsJSON
}

func newOrgJSON(org *client.Org, b *client.Balance) orgJSON {
	return orgJSON{
		OrgID: org.ID, ZitadelID: org.ZitadelID, Name: org.Name, VMCap: org.VmCap, RunningVMs: org.RunningVMs,
		MaxProjects: org.MaxProjects, CreatedAt: strOrNil(org.CreatedAt), balanceFactsJSON: newBalanceFacts(b),
	}
}

// orgLimitsJSON is the result of orgs set-limits.
type orgLimitsJSON struct {
	OrgID       string `json:"org_id"`
	Name        string `json:"name"`
	MaxProjects int32  `json:"max_projects"`
	VMCap       int32  `json:"vm_cap"`
	MaxCPU      int32  `json:"max_cpu"`
	MaxMemoryMB int32  `json:"max_memory_mb"`
}

// myOrgJSON is one organisation of orgs list.
type myOrgJSON struct {
	OrgID     string `json:"org_id"`
	ZitadelID string `json:"zitadel_id"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	Current   bool   `json:"current"`
}

// orgSwitchedJSON is the result of orgs switch: the org now used, all null for "-".
type orgSwitchedJSON struct {
	OrgID     *string `json:"org_id"`
	ZitadelID *string `json:"zitadel_id"`
	Name      *string `json:"name"`
	Role      *string `json:"role"`
}

func newOrgSwitched(o client.MyOrg) orgSwitchedJSON {
	return orgSwitchedJSON{OrgID: strOrNil(o.ID), ZitadelID: strOrNil(o.ZitadelID), Name: strOrNil(o.Name), Role: strOrNil(o.Role)}
}

// ledgerEntryJSON is one entry of balance ledger.
type ledgerEntryJSON struct {
	EntryID       string  `json:"entry_id"`
	DeltaMicroEUR int64   `json:"delta_micro_eur"`
	Reason        string  `json:"reason"`
	CreatedAt     *string `json:"created_at"`
}

// ledgerJSON is the result of balance ledger: the page, and where it lies in the whole.
type ledgerJSON struct {
	Total   int64             `json:"total"`
	Limit   int32             `json:"limit"`
	Offset  int32             `json:"offset"`
	Entries []ledgerEntryJSON `json:"entries"`
}

func newLedgerJSON(l *client.Ledger) ledgerJSON {
	out := ledgerJSON{Total: l.Total, Limit: l.Limit, Offset: l.Offset, Entries: make([]ledgerEntryJSON, 0, len(l.Entries))}
	for _, e := range l.Entries {
		out.Entries = append(out.Entries, ledgerEntryJSON{EntryID: e.ID, DeltaMicroEUR: e.DeltaMicroEUR, Reason: e.Reason, CreatedAt: strOrNil(e.CreatedAt)})
	}
	return out
}

// paymentJSON is one payment of balance payments. PaymentID is the payment provider's
// ID, the one balance topup prints.
type paymentJSON struct {
	PaymentID     string  `json:"payment_id"`
	AmountEUR     *string `json:"amount_eur"`
	Status        string  `json:"status"`
	InvoiceNumber *string `json:"invoice_number"`
	CreatedAt     *string `json:"created_at"`
}

// checkoutJSON is the result of balance topup.
type checkoutJSON struct {
	PaymentID   string `json:"payment_id"`
	AmountEUR   string `json:"amount_eur"`
	CheckoutURL string `json:"checkout_url"`
}

// pricingJSON is the result of pricing.
type pricingJSON struct {
	VCPUHourMicroEUR   int64 `json:"vcpu_hour_micro_eur"`
	GBRAMHourMicroEUR  int64 `json:"gb_ram_hour_micro_eur"`
	GBDiskHourMicroEUR int64 `json:"gb_disk_hour_micro_eur"`
	MinTopUpMicroEUR   int64 `json:"min_topup_micro_eur"`
	MaxTopUpMicroEUR   int64 `json:"max_topup_micro_eur"`
}

// billingProfileJSON is the result of billing and billing set. Without a profile Set is
// false and everything else is null.
type billingProfileJSON struct {
	Set                bool    `json:"set"`
	RecipientType      *string `json:"recipient_type"`
	Name               *string `json:"name"`
	Email              *string `json:"email"`
	Street             *string `json:"street"`
	PostalCode         *string `json:"postal_code"`
	City               *string `json:"city"`
	Country            *string `json:"country"`
	VATNumber          *string `json:"vat_number"`
	OrganizationNumber *string `json:"organization_number"`
	VATRate            *string `json:"vat_rate"`
	VATReverseCharge   bool    `json:"vat_reverse_charge"`
}

func newBillingProfileJSON(p *client.BillingProfile) billingProfileJSON {
	return billingProfileJSON{
		Set: true, RecipientType: strOrNil(p.RecipientType), Name: strOrNil(p.Name), Email: strOrNil(p.Email),
		Street: strOrNil(p.Street), PostalCode: strOrNil(p.PostalCode), City: strOrNil(p.City), Country: strOrNil(p.Country),
		VATNumber: strOrNil(p.VATNumber), OrganizationNumber: strOrNil(p.OrganizationNumber), VATRate: strOrNil(p.VATRate),
		VATReverseCharge: p.VATReverseCharge,
	}
}

// ── files on this machine ────────────────────────────────────────────────────

// ciGitHubJSON is the result of ci github. The deploy token itself is never in it, only
// who it is. Error is set when the command failed after it had written files or made
// the token.
type ciGitHubJSON struct {
	Project string   `json:"project"`
	Branch  string   `json:"branch"`
	Image   *string  `json:"image"`
	Preview bool     `json:"preview"`
	Files   []string `json:"files"`
	// SecretSet says that the repository secret was set; SecretName is its name then.
	SecretSet      bool    `json:"secret_set"`
	SecretName     *string `json:"secret_name"`
	TokenID        *string `json:"token_id"`
	TokenName      *string `json:"token_name"`
	TokenProjectID *string `json:"token_project_id"`
	Error          *string `json:"error,omitempty"`
}

// initJSON is the result of init. Files are the paths below Directory that were written.
// Error is set when the command failed after it had written some of them.
type initJSON struct {
	Name           string   `json:"name"`
	Lang           string   `json:"lang"`
	Directory      string   `json:"directory"`
	Project        *string  `json:"project"`
	Files          []string `json:"files"`
	GitInitialized bool     `json:"git_initialized"`
	// Detected is there only with --existing.
	Detected *initDetectedJSON `json:"detected,omitempty"`
	Error    *string           `json:"error,omitempty"`
}

// validateJSON is the result of validate; Errors has one text per problem.
type validateJSON struct {
	File    string   `json:"file"`
	Valid   bool     `json:"valid"`
	AppName *string  `json:"app_name"`
	Errors  []string `json:"errors"`
}

type versionJSON struct {
	Version string `json:"version"`
}

// workspaceJSON is one workspace.
type workspaceJSON struct {
	Name    string  `json:"name"`
	Active  bool    `json:"active"`
	Project *string `json:"project"`
	Server  *string `json:"server"`
	Login   bool    `json:"login"`
}

type workspaceDeletedJSON struct {
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
}

// newWorkspaceJSON describes the workspace name of f; active is the name of the one in use.
func newWorkspaceJSON(name, active string, ws workspace.Workspace) workspaceJSON {
	return workspaceJSON{
		Name: name, Active: name == active, Project: strOrNil(ws.Project), Server: strOrNil(ws.Server), Login: workspaceHasLogin(name),
	}
}
