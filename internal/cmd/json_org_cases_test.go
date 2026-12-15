package cmd

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/workspace"
)

// The cases of --json on the org and account commands: one per command, with the fake
// API it needs, the exact key set and the values the first item or the object has.

const (
	t0 = "2026-12-01T10:00:00Z"
	t1 = "2026-12-14T10:00:00Z"
)

// The secrets the fake API holds. None may reach stdout or stderr, but the three the
// product decided to show once (see orgAllowed).
const (
	secretPAT        = "hero_pat_secret"
	secretInvite     = "inv-token-secret"
	secretSigningKey = "whsec_secret"
	secretChannelURL = "https://hooks.slack.test/secret-url"
	secretAccept     = "tok-accept-secret"
)

var orgSecrets = []string{secretPAT, secretInvite, secretSigningKey, secretChannelURL, secretAccept}

// orgAllowed are the secrets a command may print, by case name.
var orgAllowed = map[string][]string{
	"tokens create":     {secretPAT},
	"members invite":    {secretInvite},
	"notifications add": {secretSigningKey},
}

func noDeps(f func() *cobra.Command) func(*Deps) *cobra.Command {
	return func(*Deps) *cobra.Command { return f() }
}

var (
	orgMe = map[string]any{"ID": "org-1", "ZitadelID": "zit-1", "Name": "Acme", "VmCap": 5, "RunningVMs": 2, "MaxProjects": 3, "CreatedAt": t0}

	orgBalance = map[string]any{
		"balance_micro_eur": 12345678, "balance_eur": 12.35, "billing_mode": "prepaid",
		"promotional_credit_micro_eur": 500000, "spendable_credit_micro_eur": 12845678,
		"burn_micro_eur_hour": 250000, "hours_left": 51.4,
	}

	orgMembers = []map[string]any{
		{"id": "m1", "principal_id": "user-1", "principal_type": "user", "email": "anna@example.com", "role": "owner", "created_at": t0},
		{"id": "m2", "principal_id": "user-2", "principal_type": "user", "email": "bob@example.com", "role": "member", "created_at": t1},
	}

	orgTeams = map[string]any{"teams": []map[string]any{
		{"id": "team-1", "name": "backend",
			"members":  []map[string]any{{"principal_id": "user-1", "email": "anna@example.com"}},
			"projects": []map[string]any{{"project_id": "proj-1", "project_name": "app", "role": "editor"}}},
		{"id": "team-2", "name": "empty", "members": []any{}, "projects": []any{}},
	}}

	orgChannels = map[string]any{"channels": []map[string]any{
		{"id": "ch-1", "name": "ops", "kind": "slack", "enabled": true, "last_sent_at": t1},
		{"id": "ch-2", "name": "hook", "kind": "webhook", "enabled": true, "last_error": "timeout"},
	}}

	approvalPending = map[string]any{
		"id": "ap-1", "agent": "claude-code", "action": "deploy", "method": "POST", "path": "/api/v1/projects/proj-1/deployments",
		"status": "pending", "requested_by": "user-1", "created_at": t0, "expires_at": t1,
		"decided_by": nil, "decided_at": nil, "used_at": nil,
	}
	approvalApproved = map[string]any{
		"id": "ap-1", "agent": "claude-code", "action": "deploy", "method": "POST", "path": "/api/v1/projects/proj-1/deployments",
		"status": "approved", "requested_by": "user-1", "created_at": t0, "expires_at": t1,
		"decided_by": "user-9", "decided_at": t1, "used_at": nil,
	}
	approvalKeys = ks("approval_id", "agent", "action", "method", "path", "status", "requested_by", "created_at", "expires_at", "decided_by", "decided_at", "used_at")

	orgProjects = []map[string]any{{"id": "proj-1", "name": "app", "created_at": t0}}
)

var (
	balanceKeys = ks("org_id", "name", "billing_mode", "balance_micro_eur", "promotional_credit_micro_eur", "spendable_credit_micro_eur",
		"burn_micro_eur_hour", "hours_left", "grace_until")
	profileKeys = ks("set", "recipient_type", "name", "email", "street", "postal_code", "city", "country", "vat_number",
		"organization_number", "vat_rate", "vat_reverse_charge")
	projectKeys   = ks("project_id", "name", "created_at")
	workspaceKeys = ks("name", "active", "project", "server", "login")
	tokenListKeys = ks("token_id", "name", "scope", "agent", "project_id", "project", "created_at", "last_used_at", "expires_at", "expired")
	profileBody   = map[string]any{
		"recipient_type": "business", "name": "Acme GmbH", "email": "billing@acme.test", "street": "Teststr. 1", "postal_code": "10115",
		"city": "Berlin", "country": "DE", "vat_number": "DE123456789", "organization_number": "", "vat_rate": "0", "vat_reverse_charge": true,
	}
)

// inScratch makes the scratch folder of the API the working directory.
func inScratch(t *testing.T, a *appAPI) { t.Helper(); t.Chdir(a.dir) }

// seedWorkspaces gives the test its own workspaces.json: "default" and "acme" (active,
// project shop, a server, with a login).
func seedWorkspaces(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	old := workspace.Dir
	workspace.Dir = func() (string, error) { return d, nil }
	t.Cleanup(func() { workspace.Dir = old })
	t.Setenv("HERO_WORKSPACE", "")
	f := &workspace.File{Current: "acme", Workspaces: map[string]workspace.Workspace{
		workspace.Default: {},
		"acme":            {Project: "shop", Server: "https://api.acme.test"},
	}}
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	p, err := workspace.TokenFile("acme")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func withWorkspaces(t *testing.T, _ *appAPI) { seedWorkspaces(t) }

func orgCases() []jsonCase {
	var all []jsonCase
	for _, g := range [][]jsonCase{balanceCases(), orgsCases(), agentCases(), approvalCases(), memberCases(), notificationCases(),
		projectCases(), teamCases(), tokenCases(), localCases(), workspaceCases()} {
		all = append(all, g...)
	}
	return all
}

func balanceCases() []jsonCase {
	return []jsonCase{
		{
			name: "balance", root: balanceCmd,
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET /api/v1/orgs/me", orgMe).on("GET /api/v1/orgs/org-1/balance", orgBalance)
			},
			keys: balanceKeys,
			fields: map[string]any{"org_id": "org-1", "name": "Acme", "billing_mode": "prepaid", "balance_micro_eur": 12345678.0,
				"promotional_credit_micro_eur": 500000.0, "spendable_credit_micro_eur": 12845678.0, "burn_micro_eur_hour": 250000.0,
				"hours_left": 51.4, "grace_until": nil},
		},
		{
			name: "balance ledger", root: balanceCmd, args: []string{"ledger"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET /api/v1/balance/ledger", map[string]any{"total": 3, "limit": 20, "offset": 0, "entries": []map[string]any{
					{"id": "le-1", "delta_micro_eur": 25000000, "delta_eur": 25, "reason": "top-up", "created_at": t1},
					{"id": "le-2", "delta_micro_eur": -1500, "delta_eur": -0.0015, "reason": "usage", "created_at": t0},
				}})
			},
			keys:   ks("total", "limit", "offset", "entries"),
			fields: map[string]any{"total": 3.0, "limit": 20.0, "offset": 0.0},
		},
		{
			name: "balance payments", root: balanceCmd, args: []string{"payments"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET /api/v1/payments", map[string]any{"payments": []map[string]any{
					{"id": "p-1", "mollie_id": "tr_abc", "amount_eur": "25.00", "status": "paid", "checkout_url": "https://pay.test/x", "invoice_number": "2026-0001", "created_at": t0},
					{"id": "p-2", "mollie_id": "tr_def", "amount_eur": "", "status": "open", "checkout_url": "https://pay.test/y", "created_at": t1},
				}})
			},
			array: true, items: 2, keys: ks("payment_id", "amount_eur", "status", "invoice_number", "created_at"),
			fields: map[string]any{"payment_id": "tr_abc", "amount_eur": "25.00", "status": "paid", "invoice_number": "2026-0001", "created_at": t0},
		},
		{
			name: "balance topup", root: balanceCmd, args: []string{"topup", "25"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("POST /api/v1/payments/checkout", map[string]any{"payment_id": "tr_123", "checkout_url": "https://pay.test/checkout/tr_123", "amount_eur": "25.00"})
			},
			keys:    ks("payment_id", "amount_eur", "checkout_url"),
			fields:  map[string]any{"payment_id": "tr_123", "amount_eur": "25.00", "checkout_url": "https://pay.test/checkout/tr_123"},
			changes: []string{"POST /api/v1/payments/checkout"},
		},
		{
			name: "billing", root: billingCmd,
			setup: func(t *testing.T, a *appAPI) { a.on("GET /api/v1/billing/profile", profileBody) },
			keys:  profileKeys,
			fields: map[string]any{"set": true, "recipient_type": "business", "name": "Acme GmbH", "email": "billing@acme.test", "street": "Teststr. 1",
				"postal_code": "10115", "city": "Berlin", "country": "DE", "vat_number": "DE123456789", "organization_number": nil, "vat_rate": "0",
				"vat_reverse_charge": true},
		},
		{
			name: "billing set", root: billingCmd,
			args: []string{"set", "--type", "business", "--name", "Acme GmbH", "--email", "billing@acme.test", "--street", "Teststr. 1",
				"--postal-code", "10115", "--city", "Berlin", "--country", "DE", "--vat-number", "DE123456789"},
			setup: func(t *testing.T, a *appAPI) { a.on("PUT /api/v1/billing/profile", profileBody) },
			keys:  profileKeys,
			fields: map[string]any{"set": true, "recipient_type": "business", "name": "Acme GmbH", "country": "DE", "vat_number": "DE123456789",
				"organization_number": nil, "vat_rate": "0", "vat_reverse_charge": true},
			changes: []string{"PUT /api/v1/billing/profile"},
		},
		{
			name: "pricing", root: pricingCmd,
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET /api/v1/pricing", map[string]any{"vcpu_hour_micro_eur": 12000, "gb_ram_hour_micro_eur": 3000, "gb_disk_hour_micro_eur": 100,
					"min_topup_micro_eur": 5000000, "max_topup_micro_eur": 500000000})
			},
			keys: ks("vcpu_hour_micro_eur", "gb_ram_hour_micro_eur", "gb_disk_hour_micro_eur", "min_topup_micro_eur", "max_topup_micro_eur"),
			fields: map[string]any{"vcpu_hour_micro_eur": 12000.0, "gb_ram_hour_micro_eur": 3000.0, "gb_disk_hour_micro_eur": 100.0,
				"min_topup_micro_eur": 5000000.0, "max_topup_micro_eur": 500000000.0},
		},
	}
}

func orgsCases() []jsonCase {
	mine := map[string]any{"orgs": []map[string]any{
		{"id": "org-1", "zitadel_id": "zit-1", "name": "Acme", "role": "owner", "current": true},
		{"id": "org-2", "zitadel_id": "zit-2", "name": "Beta", "role": "admin", "current": false},
	}}
	return []jsonCase{
		{
			name: "orgs", root: orgsCmd,
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET /api/v1/orgs/me", orgMe).on("GET /api/v1/orgs/org-1/balance", orgBalance)
			},
			keys: ks("org_id", "zitadel_id", "name", "vm_cap", "running_vms", "max_projects", "created_at", "billing_mode", "balance_micro_eur",
				"promotional_credit_micro_eur", "spendable_credit_micro_eur"),
			fields: map[string]any{"org_id": "org-1", "zitadel_id": "zit-1", "name": "Acme", "vm_cap": 5.0, "running_vms": 2.0, "max_projects": 3.0,
				"created_at": t0, "billing_mode": "prepaid", "balance_micro_eur": 12345678.0, "promotional_credit_micro_eur": 500000.0,
				"spendable_credit_micro_eur": 12845678.0},
		},
		{
			name: "orgs list", root: orgsCmd, args: []string{"list"},
			setup: func(t *testing.T, a *appAPI) { a.on("GET /api/v1/orgs/mine", mine) },
			array: true, items: 2, keys: ks("org_id", "zitadel_id", "name", "role", "current"),
			fields: map[string]any{"org_id": "org-1", "zitadel_id": "zit-1", "name": "Acme", "role": "owner", "current": true},
		},
		{
			name: "orgs set-limits", root: orgsCmd, args: []string{"set-limits", "--vm-cap", "5"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET /api/v1/orgs/me", orgMe).on("PATCH /api/v1/orgs/org-1/limits",
					map[string]any{"ID": "org-1", "Name": "Acme", "MaxProjects": 3, "VmCap": 5, "MaxCpu": 8, "MaxMemoryMb": 16384})
			},
			keys:    ks("org_id", "name", "max_projects", "vm_cap", "max_cpu", "max_memory_mb"),
			fields:  map[string]any{"org_id": "org-1", "name": "Acme", "max_projects": 3.0, "vm_cap": 5.0, "max_cpu": 8.0, "max_memory_mb": 16384.0},
			changes: []string{"PATCH /api/v1/orgs/org-1/limits"},
		},
		{
			name: "orgs switch", root: orgsCmd, args: []string{"switch", "Beta"},
			setup:  func(t *testing.T, a *appAPI) { seedWorkspaces(t); a.on("GET /api/v1/orgs/mine", mine) },
			keys:   ks("org_id", "zitadel_id", "name", "role"),
			fields: map[string]any{"org_id": "org-2", "zitadel_id": "zit-2", "name": "Beta", "role": "admin"},
		},
		{
			name: "orgs switch back", root: orgsCmd, args: []string{"switch", "-"},
			setup: withWorkspaces, noFail: true,
			keys:   ks("org_id", "zitadel_id", "name", "role"),
			fields: map[string]any{"org_id": nil, "zitadel_id": nil, "name": nil, "role": nil},
		},
	}
}

func agentCases() []jsonCase {
	const when = "2026-12-01T10:00:00Z"
	return []jsonCase{
		{
			name: "agents budget list", root: agentsCmd, args: []string{"budget", "list"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET /api/v1/agent-budgets", map[string]any{"day_started_at": t1, "budgets": []map[string]any{
					{"agent": "claude-code", "daily_limit_eur": 5, "max_vms": 2, "spent_today_eur": 1.25, "running_vms": 1, "updated_by": "user-1", "updated_at": when},
					{"agent": "cursor", "daily_limit_eur": nil, "max_vms": nil, "spent_today_eur": 0, "running_vms": 0, "updated_by": "user-1", "updated_at": when},
				}})
			},
			array: true, items: 2, keys: ks("agent", "daily_limit_eur", "max_vms", "spent_today_eur", "running_vms", "updated_by", "updated_at"),
			fields: map[string]any{"agent": "claude-code", "daily_limit_eur": 5.0, "max_vms": 2.0, "spent_today_eur": 1.25, "running_vms": 1.0,
				"updated_by": "user-1", "updated_at": when},
		},
		{
			name: "agents budget set", root: agentsCmd, args: []string{"budget", "set", "claude-code", "--daily", "5", "--max-vms", "2"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("PUT /api/v1/agent-budgets/claude-code", map[string]any{"agent": "claude-code", "daily_limit_eur": 5, "max_vms": 2, "updated_by": "user-1", "updated_at": when})
			},
			keys:    ks("agent", "daily_limit_eur", "max_vms", "updated_by", "updated_at"),
			fields:  map[string]any{"agent": "claude-code", "daily_limit_eur": 5.0, "max_vms": 2.0, "updated_by": "user-1", "updated_at": when},
			changes: []string{"PUT /api/v1/agent-budgets/claude-code"},
		},
		{
			name: "agents budget rm", root: agentsCmd, args: []string{"budget", "rm", "claude-code"},
			setup:   func(t *testing.T, a *appAPI) { a.on("DELETE /api/v1/agent-budgets/claude-code", nil) },
			keys:    ks("agent", "removed"),
			fields:  map[string]any{"agent": "claude-code", "removed": true},
			changes: []string{"DELETE /api/v1/agent-budgets/claude-code"},
		},
		{
			name: "agents kill", root: agentsCmd, args: []string{"kill", "claude-code", "--yes"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("POST /api/v1/agents/claude-code/kill", map[string]any{"agent": "claude-code", "revoked_tokens": 3, "stopped_vms": 2, "blocked": true})
			},
			keys:    ks("agent", "revoked_tokens", "stopped_vms", "blocked"),
			fields:  map[string]any{"agent": "claude-code", "revoked_tokens": 3.0, "stopped_vms": 2.0, "blocked": true},
			changes: []string{"POST /api/v1/agents/claude-code/kill"},
		},
		{
			name: "agents unblock", root: agentsCmd, args: []string{"unblock", "claude-ai"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("POST /api/v1/agents/claude-ai/unblock", map[string]any{"agent": "claude-ai", "unblocked": true})
			},
			keys:    ks("agent", "unblocked"),
			fields:  map[string]any{"agent": "claude-ai", "unblocked": true},
			changes: []string{"POST /api/v1/agents/claude-ai/unblock"},
		},
		{
			name: "agents approval", root: agentsCmd, args: []string{"approval", "claude-code", "on"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("PUT /api/v1/agent-policies/claude-code", map[string]any{"agent": "claude-code", "require_approval": true, "updated_at": when})
			},
			keys:    ks("agent", "require_approval"),
			fields:  map[string]any{"agent": "claude-code", "require_approval": true},
			changes: []string{"PUT /api/v1/agent-policies/claude-code"},
		},
	}
}

func approvalCases() []jsonCase {
	return []jsonCase{
		{
			name: "approvals list", root: approvalsCmd, args: []string{"list"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET /api/v1/approvals", map[string]any{"approvals": []any{approvalPending}})
			},
			array: true, items: 1, keys: approvalKeys,
			fields: map[string]any{"approval_id": "ap-1", "agent": "claude-code", "action": "deploy", "method": "POST", "status": "pending",
				"requested_by": "user-1", "created_at": t0, "expires_at": t1, "decided_by": nil, "decided_at": nil, "used_at": nil},
		},
		{
			name: "approvals get", root: approvalsCmd, args: []string{"get", "ap-1"},
			setup:  func(t *testing.T, a *appAPI) { a.on("GET /api/v1/approvals/ap-1", approvalApproved) },
			keys:   approvalKeys,
			fields: map[string]any{"approval_id": "ap-1", "status": "approved", "decided_by": "user-9", "decided_at": t1, "used_at": nil},
		},
		{
			name: "approvals approve", root: approvalsCmd, args: []string{"approve", "ap-1"},
			setup:   func(t *testing.T, a *appAPI) { a.on("POST /api/v1/approvals/ap-1/approve", approvalApproved) },
			keys:    approvalKeys,
			fields:  map[string]any{"approval_id": "ap-1", "status": "approved", "decided_by": "user-9"},
			changes: []string{"POST /api/v1/approvals/ap-1/approve"},
		},
		{
			name: "approvals deny", root: approvalsCmd, args: []string{"deny", "ap-1"},
			setup: func(t *testing.T, a *appAPI) {
				denied := map[string]any{}
				for k, v := range approvalApproved {
					denied[k] = v
				}
				denied["status"] = "denied"
				a.on("POST /api/v1/approvals/ap-1/deny", denied)
			},
			keys:    approvalKeys,
			fields:  map[string]any{"approval_id": "ap-1", "status": "denied"},
			changes: []string{"POST /api/v1/approvals/ap-1/deny"},
		},
		{
			name: "audit", root: auditCmd,
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET /api/v1/audit", map[string]any{"total": 3, "entries": []map[string]any{
					{"action": "deploy.create", "actor": "user-1", "actor_email": "anna@example.com", "agent": "", "target": "web", "detail": "image web:2", "created_at": t1},
					{"action": "api.request", "actor": "user-1", "created_at": t1},
					{"action": "member.invite", "actor": "user-2", "actor_email": "", "agent": "claude-code", "target": "", "detail": "", "created_at": t0},
				}})
			},
			array: true, items: 2, keys: ks("action", "actor", "actor_email", "agent", "target", "detail", "created_at"),
			fields: map[string]any{"action": "deploy.create", "actor": "user-1", "actor_email": "anna@example.com", "agent": nil, "target": "web",
				"detail": "image web:2", "created_at": t1},
		},
	}
}

func memberCases() []jsonCase {
	return []jsonCase{
		{
			name: "members list", root: membersCmd, args: []string{"list"},
			setup: func(t *testing.T, a *appAPI) { a.on("GET /api/v1/members", orgMembers) },
			array: true, items: 2, keys: ks("principal_id", "principal_type", "email", "role", "created_at"),
			fields: map[string]any{"principal_id": "user-1", "principal_type": "user", "email": "anna@example.com", "role": "owner", "created_at": t0},
		},
		{
			name: "members invite", root: membersCmd, args: []string{"invite", "carl@example.com", "--role", "admin"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("POST /api/v1/invitations", map[string]any{"id": "inv-1", "token": secretInvite, "email": "carl@example.com", "org_role": "admin",
					"expires_at": t1, "email_sent": true})
			},
			keys: ks("invitation_id", "token", "email", "org_role", "expires_at", "email_sent"),
			fields: map[string]any{"invitation_id": "inv-1", "token": secretInvite, "email": "carl@example.com", "org_role": "admin",
				"expires_at": t1, "email_sent": true},
			changes: []string{"POST /api/v1/invitations"},
		},
		{
			name: "members invitations list", root: membersCmd, args: []string{"invitations", "list"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET /api/v1/invitations", []map[string]any{{"id": "inv-1", "email": "carl@example.com", "org_role": "member", "invited_by": "user-1",
					"expires_at": t1, "created_at": t0}})
			},
			array: true, items: 1, keys: ks("invitation_id", "email", "org_role", "invited_by", "expires_at", "created_at"),
			fields: map[string]any{"invitation_id": "inv-1", "email": "carl@example.com", "org_role": "member", "invited_by": "user-1", "expires_at": t1, "created_at": t0},
		},
		{
			name: "members invitations revoke", root: membersCmd, args: []string{"invitations", "revoke", "inv-1", "--yes"},
			setup:   func(t *testing.T, a *appAPI) { a.on("DELETE /api/v1/invitations/inv-1", nil) },
			keys:    ks("invitation_id", "revoked"),
			fields:  map[string]any{"invitation_id": "inv-1", "revoked": true},
			changes: []string{"DELETE /api/v1/invitations/inv-1"},
		},
		{
			name: "members remove", root: membersCmd, args: []string{"remove", "user-2", "--yes"},
			setup:   func(t *testing.T, a *appAPI) { a.on("DELETE /api/v1/members/user-2", nil) },
			keys:    ks("principal_id", "removed"),
			fields:  map[string]any{"principal_id": "user-2", "removed": true},
			changes: []string{"DELETE /api/v1/members/user-2"},
		},
		{
			name: "members set-role", root: membersCmd, args: []string{"set-role", "user-2", "admin"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("POST /api/v1/members/user-2/role", map[string]any{"principal_id": "user-2", "role": "admin"})
			},
			keys:    ks("principal_id", "role"),
			fields:  map[string]any{"principal_id": "user-2", "role": "admin"},
			changes: []string{"POST /api/v1/members/user-2/role"},
		},
		{
			name: "members transfer-owner", root: membersCmd, args: []string{"transfer-owner", "bob@example.com", "--yes"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET /api/v1/members", orgMembers).on("POST /api/v1/orgs/me/owner",
					map[string]any{"owner": "user-2", "owner_email": "bob@example.com", "previous_owner": "user-1"})
			},
			keys:    ks("principal_id", "email", "role"),
			fields:  map[string]any{"principal_id": "user-2", "email": "bob@example.com", "role": "owner"},
			changes: []string{"POST /api/v1/orgs/me/owner"},
		},
		{
			name: "accept-invite", root: acceptInviteCmd, args: []string{secretAccept},
			setup: func(t *testing.T, a *appAPI) {
				a.on("POST /api/v1/invitations/"+secretAccept+"/accept", map[string]any{"org_id": "org-9", "org_role": "member", "email": "carl@example.com"})
			},
			keys:    ks("org_id", "org_role", "email"),
			fields:  map[string]any{"org_id": "org-9", "org_role": "member", "email": "carl@example.com"},
			changes: []string{"POST /api/v1/invitations/" + secretAccept + "/accept"},
		},
	}
}

func notificationCases() []jsonCase {
	const ch = "/api/v1/orgs/me/channels"
	return []jsonCase{
		{
			name: "notifications list", root: notificationsCmd, args: []string{"list"},
			setup: func(t *testing.T, a *appAPI) { a.on("GET "+ch, orgChannels) },
			array: true, items: 2, keys: ks("channel_id", "name", "kind", "enabled", "last_sent_at", "last_error"),
			fields: map[string]any{"channel_id": "ch-1", "name": "ops", "kind": "slack", "enabled": true, "last_sent_at": t1, "last_error": nil},
		},
		{
			name: "notifications add", root: notificationsCmd, args: []string{"add", "hook", "--kind", "webhook", "--url", secretChannelURL},
			setup: func(t *testing.T, a *appAPI) {
				a.on("POST "+ch, map[string]any{"id": "ch-3", "name": "hook", "kind": "webhook", "enabled": true, "signing_key": secretSigningKey})
			},
			keys:    ks("channel_id", "name", "kind", "enabled", "signing_key"),
			fields:  map[string]any{"channel_id": "ch-3", "name": "hook", "kind": "webhook", "enabled": true, "signing_key": secretSigningKey},
			changes: []string{"POST " + ch},
		},
		{
			name: "notifications add slack", root: notificationsCmd, args: []string{"add", "ops", "--kind", "slack", "--url", secretChannelURL},
			setup: func(t *testing.T, a *appAPI) {
				a.on("POST "+ch, map[string]any{"id": "ch-4", "name": "ops", "kind": "slack", "enabled": true})
			},
			keys:    ks("channel_id", "name", "kind", "enabled", "signing_key"),
			fields:  map[string]any{"channel_id": "ch-4", "name": "ops", "kind": "slack", "enabled": true, "signing_key": nil},
			changes: []string{"POST " + ch},
		},
		{
			name: "notifications test", root: notificationsCmd, args: []string{"test", "ops"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+ch, orgChannels).on("POST "+ch+"/ch-1/test", map[string]any{"status": "delivered"})
			},
			keys:    ks("channel_id", "name", "delivered"),
			fields:  map[string]any{"channel_id": "ch-1", "name": "ops", "delivered": true},
			changes: []string{"POST " + ch + "/ch-1/test"},
		},
		{
			name: "notifications delete", root: notificationsCmd, args: []string{"delete", "ops", "--yes"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+ch, orgChannels).on("DELETE "+ch+"/ch-1", nil)
			},
			keys:    ks("channel_id", "name", "deleted"),
			fields:  map[string]any{"channel_id": "ch-1", "name": "ops", "deleted": true},
			changes: []string{"DELETE " + ch + "/ch-1"},
		},
	}
}

func projectCases() []jsonCase {
	withProjects := func(t *testing.T, a *appAPI) { a.on("GET /api/v1/projects", orgProjects) }
	list := func(name string, args ...string) jsonCase {
		return jsonCase{
			name: name, root: projectsCmd, args: args, setup: withProjects,
			array: true, items: 1, keys: projectKeys,
			fields: map[string]any{"project_id": "proj-1", "name": "app", "created_at": t0},
		}
	}
	return []jsonCase{
		list("projects"),
		list("projects list", "list"),
		{
			name: "projects create", root: projectsCmd, args: []string{"create", "shop"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("POST /api/v1/projects", map[string]any{"id": "proj-2", "org_id": "org-1", "name": "shop", "vni": 100, "created_at": t1})
			},
			keys:    projectKeys,
			fields:  map[string]any{"project_id": "proj-2", "name": "shop", "created_at": t1},
			changes: []string{"POST /api/v1/projects"},
		},
		{
			name: "projects get", root: projectsCmd, args: []string{"get", "app"}, setup: withProjects,
			keys:   projectKeys,
			fields: map[string]any{"project_id": "proj-1", "name": "app", "created_at": t0},
		},
		{
			name: "projects delete", root: projectsCmd, args: []string{"delete", "app", "--yes"},
			setup: func(t *testing.T, a *appAPI) {
				withProjects(t, a)
				a.on("GET "+projPath+"/volumes", []any{}).on("DELETE "+projPath, nil)
			},
			keys:    ks("project_id", "name", "deleted"),
			fields:  map[string]any{"project_id": "proj-1", "name": "app", "deleted": true},
			changes: []string{"DELETE " + projPath},
		},
		{
			name: "projects members list", root: projectsCmd, args: []string{"members", "list", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+projPath+"/members", []map[string]any{{"id": "pm-1", "principal_id": "user-2", "principal_type": "user", "role": "editor", "created_at": t0}})
			},
			array: true, items: 1, keys: ks("principal_id", "principal_type", "role", "created_at"),
			fields: map[string]any{"principal_id": "user-2", "principal_type": "user", "role": "editor", "created_at": t0},
		},
		{
			name: "projects members add", root: projectsCmd, args: []string{"members", "add", "app", "user-2", "--role", "editor"},
			setup:   func(t *testing.T, a *appAPI) { a.on("PUT "+projPath+"/members/user-2", nil) },
			keys:    ks("project_id", "project", "principal_id", "role"),
			fields:  map[string]any{"project_id": "proj-1", "project": "app", "principal_id": "user-2", "role": "editor"},
			changes: []string{"PUT " + projPath + "/members/user-2"},
		},
		{
			name: "projects members remove", root: projectsCmd, args: []string{"members", "remove", "app", "user-2"},
			setup:   func(t *testing.T, a *appAPI) { a.on("DELETE "+projPath+"/members/user-2", nil) },
			keys:    ks("project_id", "project", "principal_id", "removed"),
			fields:  map[string]any{"project_id": "proj-1", "project": "app", "principal_id": "user-2", "removed": true},
			changes: []string{"DELETE " + projPath + "/members/user-2"},
		},
	}
}

func teamCases() []jsonCase {
	withTeams := func(t *testing.T, a *appAPI) {
		a.on("GET /api/v1/teams", orgTeams).on("GET /api/v1/members", orgMembers)
	}
	member := func(name, verb, method string) jsonCase {
		return jsonCase{
			name: name, root: teamsCmd, args: []string{verb, "backend", "bob@example.com"},
			setup: func(t *testing.T, a *appAPI) {
				withTeams(t, a)
				a.on(method+" /api/v1/teams/team-1/members/user-2", nil)
			},
			keys:    ks("team_id", "team", "principal_id", "email", "member"),
			fields:  map[string]any{"team_id": "team-1", "team": "backend", "principal_id": "user-2", "email": "bob@example.com", "member": verb == "add"},
			changes: []string{method + " /api/v1/teams/team-1/members/user-2"},
		}
	}
	return []jsonCase{
		{
			name: "teams list", root: teamsCmd, args: []string{"list"}, setup: withTeams,
			array: true, items: 2, keys: ks("team_id", "name", "members", "projects"),
			fields: map[string]any{"team_id": "team-1", "name": "backend",
				"members":  []any{map[string]any{"principal_id": "user-1", "email": "anna@example.com"}},
				"projects": []any{map[string]any{"project_id": "proj-1", "project": "app", "role": "editor"}}},
		},
		{
			name: "teams create", root: teamsCmd, args: []string{"create", "qa"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("POST /api/v1/teams", map[string]any{"id": "team-9", "name": "qa"})
			},
			keys:    ks("team_id", "name"),
			fields:  map[string]any{"team_id": "team-9", "name": "qa"},
			changes: []string{"POST /api/v1/teams"},
		},
		{
			name: "teams delete", root: teamsCmd, args: []string{"delete", "backend", "--yes"},
			setup:   func(t *testing.T, a *appAPI) { withTeams(t, a); a.on("DELETE /api/v1/teams/team-1", nil) },
			keys:    ks("team_id", "name", "deleted"),
			fields:  map[string]any{"team_id": "team-1", "name": "backend", "deleted": true},
			changes: []string{"DELETE /api/v1/teams/team-1"},
		},
		member("teams add", "add", "PUT"),
		member("teams remove", "remove", "DELETE"),
		{
			name: "teams grant", root: teamsCmd, args: []string{"grant", "backend", "app", "--role", "editor"},
			setup:   func(t *testing.T, a *appAPI) { withTeams(t, a); a.on("PUT "+projPath+"/teams/team-1", nil) },
			keys:    ks("team_id", "team", "project_id", "project", "role"),
			fields:  map[string]any{"team_id": "team-1", "team": "backend", "project_id": "proj-1", "project": "app", "role": "editor"},
			changes: []string{"PUT " + projPath + "/teams/team-1"},
		},
		{
			name: "teams revoke", root: teamsCmd, args: []string{"revoke", "backend", "app"},
			setup:   func(t *testing.T, a *appAPI) { withTeams(t, a); a.on("DELETE "+projPath+"/teams/team-1", nil) },
			keys:    ks("team_id", "team", "project_id", "project", "role"),
			fields:  map[string]any{"team_id": "team-1", "team": "backend", "project_id": "proj-1", "project": "app", "role": nil},
			changes: []string{"DELETE " + projPath + "/teams/team-1"},
		},
	}
}

func tokenCases() []jsonCase {
	return []jsonCase{
		{
			name: "tokens create", root: tokensCmd, args: []string{"create", "--name", "ci", "--scope", "deploy", "--project", "app", "--expires", "30"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("POST /api/v1/tokens", map[string]any{"id": "tok-1", "name": "ci", "scope": "deploy", "token": secretPAT, "created_at": t0,
					"expires_at": "2027-01-14T10:00:00Z", "project_id": "proj-1", "agent": nil})
			},
			keys: ks("token_id", "name", "scope", "token", "created_at", "expires_at", "project_id", "project", "agent"),
			fields: map[string]any{"token_id": "tok-1", "name": "ci", "scope": "deploy", "token": secretPAT, "created_at": t0,
				"expires_at": "2027-01-14T10:00:00Z", "project_id": "proj-1", "project": "app", "agent": nil},
			changes: []string{"POST /api/v1/tokens"},
		},
		{
			name: "tokens list", root: tokensCmd, args: []string{"list"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET /api/v1/tokens", []map[string]any{
					{"id": "tok-1", "name": "ci", "scope": "deploy", "created_at": t0, "last_used_at": t1, "expires_at": "2027-01-01T00:00:00Z",
						"expired": false, "project_id": "proj-1", "agent": nil},
					{"id": "tok-2", "name": "claude", "scope": "read", "created_at": t0, "expires_at": nil, "expired": false, "project_id": nil, "agent": "claude-code"},
				})
			},
			array: true, items: 2, keys: tokenListKeys,
			fields: map[string]any{"token_id": "tok-1", "name": "ci", "scope": "deploy", "agent": nil, "project_id": "proj-1", "project": "app",
				"created_at": t0, "last_used_at": t1, "expires_at": "2027-01-01T00:00:00Z", "expired": false},
		},
		{
			name: "tokens delete", root: tokensCmd, args: []string{"delete", "tok-1", "--yes"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("DELETE /api/v1/tokens/tok-1", map[string]any{"status": "deleted"})
			},
			keys:    ks("token_id", "deleted"),
			fields:  map[string]any{"token_id": "tok-1", "deleted": true},
			changes: []string{"DELETE /api/v1/tokens/tok-1"},
		},
		{
			name: "tokens revoke-agent", root: tokensCmd, args: []string{"revoke-agent", "claude-code", "--yes"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("DELETE /api/v1/tokens/agents/claude-code", map[string]any{"agent": "claude-code", "revoked": 3})
			},
			keys:    ks("agent", "revoked"),
			fields:  map[string]any{"agent": "claude-code", "revoked": 3.0},
			changes: []string{"DELETE /api/v1/tokens/agents/claude-code"},
		},
	}
}

// writeHeroToml puts a hero.toml in the scratch folder and works there.
func scratchWithToml(body string) func(*testing.T, *appAPI) {
	return func(t *testing.T, a *appAPI) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(a.dir, "hero.toml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Chdir(a.dir)
	}
}

// githubSecrets is what the stub of "gh secret set" was given.
type githubSecrets struct {
	name, value string
	calls       int
	fail        error
}

// stubGitHubSecret replaces setGitHubSecret for the test.
func stubGitHubSecret(t *testing.T, fail error) *githubSecrets {
	t.Helper()
	g := &githubSecrets{fail: fail}
	old := setGitHubSecret
	setGitHubSecret = func(_ context.Context, name, value string) error {
		g.calls++
		g.name, g.value = name, value
		return g.fail
	}
	t.Cleanup(func() { setGitHubSecret = old })
	return g
}

func localCases() []jsonCase {
	return []jsonCase{
		{
			name: "validate", root: noDeps(validateCmd), setup: scratchWithToml(webToml), noFail: true,
			keys:   ks("file", "valid", "app_name", "errors"),
			fields: map[string]any{"file": "hero.toml", "valid": true, "app_name": "web", "errors": []any{}},
		},
		{
			name: "version", root: noDeps(versionCmd), noFail: true,
			keys: ks("version"), fields: map[string]any{"version": "dev"},
		},
		{
			name: "init", root: noDeps(initCmd), noFail: true,
			args:   []string{"--lang", "go", "--project", "app", "--name", "shop", "--no-git"},
			setup:  inScratch,
			keys:   ks("name", "lang", "directory", "project", "files", "git_initialized"),
			fields: map[string]any{"name": "shop", "lang": "go", "directory": "{tmp}", "project": "app", "git_initialized": false},
		},
		{
			name: "ci github", root: ciCmd, args: []string{"github", "--project", "app"}, noFail: true,
			setup: scratchWithToml(shopTOML),
			keys:  ks("project", "branch", "image", "preview", "files", "secret_set", "secret_name", "token_id", "token_name", "token_project_id"),
			fields: map[string]any{"project": "app", "branch": "main", "image": nil, "preview": false,
				"files": []any{".github/workflows/deploy.yml"}, "secret_set": false, "secret_name": nil, "token_id": nil, "token_name": nil, "token_project_id": nil},
		},
		{
			name: "ci github set-secret", root: ciCmd,
			args: []string{"github", "--project", "app", "--branch", "release", "--preview", "--image", "nginx:1.31", "--set-secret"},
			setup: func(t *testing.T, a *appAPI) {
				scratchWithToml(shopTOML)(t, a)
				stubGitHubSecret(t, nil)
				a.on("POST /api/v1/tokens", map[string]any{"id": "tok-1", "name": "github-x", "scope": "deploy", "token": secretPAT, "project_id": "proj-1"})
			},
			keys: ks("project", "branch", "image", "preview", "files", "secret_set", "secret_name", "token_id", "token_name", "token_project_id"),
			fields: map[string]any{"project": "app", "branch": "release", "image": "nginx:1.31", "preview": true,
				"files":      []any{".github/workflows/deploy.yml", ".github/workflows/preview.yml"},
				"secret_set": true, "secret_name": "HERO_TOKEN", "token_id": "tok-1", "token_name": "github-x", "token_project_id": "proj-1"},
			changes: []string{"POST /api/v1/tokens"},
		},
	}
}

func workspaceCases() []jsonCase {
	acme := map[string]any{"name": "acme", "active": true, "project": "shop", "server": "https://api.acme.test", "login": true}
	return []jsonCase{
		{
			name: "workspace list", root: noDeps(workspaceCmd), args: []string{"list"}, setup: withWorkspaces, noFail: true,
			array: true, items: 2, keys: workspaceKeys, fields: acme,
		},
		{
			name: "workspace current", root: noDeps(workspaceCmd), args: []string{"current"}, setup: withWorkspaces, noFail: true,
			keys: workspaceKeys, fields: acme,
		},
		{
			name: "workspace create", root: noDeps(workspaceCmd), args: []string{"create", "beta", "--project", "p", "--use"}, setup: withWorkspaces, noFail: true,
			keys:   workspaceKeys,
			fields: map[string]any{"name": "beta", "active": true, "project": "p", "server": nil, "login": false},
		},
		{
			name: "workspace use", root: noDeps(workspaceCmd), args: []string{"use", "default"}, setup: withWorkspaces, noFail: true,
			keys:   workspaceKeys,
			fields: map[string]any{"name": "default", "active": true, "project": nil, "server": nil, "login": false},
		},
		{
			name: "workspace set", root: noDeps(workspaceCmd), args: []string{"set", "acme", "--project", "other"}, setup: withWorkspaces, noFail: true,
			keys:   workspaceKeys,
			fields: map[string]any{"name": "acme", "active": true, "project": "other", "server": "https://api.acme.test", "login": true},
		},
		{
			name: "workspace delete", root: noDeps(workspaceCmd), args: []string{"delete", "acme"}, setup: withWorkspaces, noFail: true,
			keys: ks("name", "deleted"), fields: map[string]any{"name": "acme", "deleted": true},
		},
	}
}
