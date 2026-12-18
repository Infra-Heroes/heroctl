package cmd

import (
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
	for _, g := range [][]jsonCase{balanceCases(), costCases(), orgsCases(), agentCases(), approvalCases(), memberCases(), notificationCases(),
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
