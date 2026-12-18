package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

// The tests that run every command of the org and account groups the same way.

// orgPaths are the commands this package converted: every one has a case.
var orgPaths = []string{
	"heroctl accept-invite", "heroctl agents approval", "heroctl agents budget list", "heroctl agents budget rm",
	"heroctl agents budget set", "heroctl agents kill", "heroctl agents unblock", "heroctl approvals approve",
	"heroctl approvals deny", "heroctl approvals get", "heroctl approvals list", "heroctl audit", "heroctl balance",
	"heroctl balance auto-topup", "heroctl balance auto-topup off", "heroctl balance auto-topup remove", "heroctl balance auto-topup set",
	"heroctl balance auto-topup setup", "heroctl billing invoices", "heroctl billing invoices download", "heroctl billing usage",
	"heroctl budget rm", "heroctl budget set", "heroctl budget show", "heroctl estimate",
	"heroctl balance ledger", "heroctl balance payments", "heroctl balance topup", "heroctl billing", "heroctl billing set",
	"heroctl ci github", "heroctl init", "heroctl members invitations list", "heroctl members invitations revoke",
	"heroctl members invite", "heroctl members list", "heroctl members remove", "heroctl members set-role",
	"heroctl members transfer-owner", "heroctl notifications add", "heroctl notifications delete", "heroctl notifications list",
	"heroctl notifications test", "heroctl orgs", "heroctl orgs list", "heroctl orgs set-limits", "heroctl orgs switch",
	"heroctl pricing", "heroctl projects", "heroctl projects create", "heroctl projects delete", "heroctl projects get",
	"heroctl projects list", "heroctl projects members add", "heroctl projects members list", "heroctl projects members remove",
	"heroctl teams add", "heroctl teams create", "heroctl teams delete", "heroctl teams grant", "heroctl teams list",
	"heroctl teams remove", "heroctl teams revoke", "heroctl tokens create", "heroctl tokens delete", "heroctl tokens list",
	"heroctl tokens revoke-agent", "heroctl validate", "heroctl version", "heroctl workspace create", "heroctl workspace current",
	"heroctl workspace delete", "heroctl workspace list", "heroctl workspace set", "heroctl workspace use",
}

// partialCases make a change before they can fail, so a failure keeps their result.
var partialCases = map[string]bool{"ci github set-secret": true}

// onlyProjects are the commands whose one request is the project list.
var onlyProjects = map[string]bool{"projects": true, "projects list": true, "projects get": true}

func TestOrgJSON_EveryCommandHasACaseIsMarkedAndDocumentsItsFields(t *testing.T) {
	root := newRootCmd()
	covered := map[string]bool{}
	for _, c := range orgCases() {
		cmd := commandOfCase(root, c)
		if cmd == nil {
			t.Errorf("%s: command not found", c.name)
			continue
		}
		covered[cmd.CommandPath()] = true
	}
	for _, p := range orgPaths {
		cmd := commandByPath(root, p)
		if cmd == nil {
			t.Errorf("%s: no such command", p)
			continue
		}
		if !covered[p] {
			t.Errorf("%s has no case", p)
		}
		if !supportsJSON(cmd) {
			t.Errorf("%s does not declare --json", p)
		}
		mustContain(t, p+" help", cmd.Long, "With --json it prints", jsonFailureHelp)
	}
	if len(orgPaths) != 75 {
		t.Errorf("%d commands, the scope is 75", len(orgPaths))
	}
}

func TestOrgJSON_EveryCommandPrintsOneValueWithTheDocumentedKeys(t *testing.T) {
	for _, c := range orgCases() {
		t.Run(c.name, func(t *testing.T) {
			setTTY(t, false)
			api := c.prepare(t)
			r := api.run(t, c.root, c.stdin, append(append([]string{}, c.args...), "--json")...)
			if r.err != nil {
				t.Fatalf("%v\nstderr: %s", r.err, r.stderr)
			}
			c.checkResult(t, api, r.stdout)
			sameRequests(t, "changes", api.changes(), c.changes)
			mustNotContain(t, "stderr", r.stderr, "[y/N]", "Aborted")
			for _, s := range orgSecrets {
				if !contains(orgAllowed[c.name], s) {
					mustNotContain(t, "output", r.stdout+r.stderr, s)
				}
			}
		})
	}
}

func TestOrgJSON_AFailingCallBeforeAnythingChangedHasNoOutput(t *testing.T) {
	for _, c := range orgCases() {
		if c.noFail || partialCases[c.name] {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			setTTY(t, false)
			api := c.prepare(t)
			api.failAfterProject = true
			if onlyProjects[c.name] {
				// These ask for nothing but the project list.
				api.routes["GET /api/v1/projects"] = appRoute{status: 500, body: map[string]any{"error": "the API is down"}}
			}
			r := api.run(t, c.root, c.stdin, append(append([]string{}, c.args...), "--json")...)
			if r.err == nil {
				t.Fatalf("exit 0; stdout %q", r.stdout)
			}
			if r.stdout != "" {
				t.Errorf("stdout = %q, want nothing", r.stdout)
			}
		})
	}
}

func TestOrgJSON_AChangeThatFailsHasNoResult(t *testing.T) {
	for _, c := range orgCases() {
		if len(c.changes) == 0 || partialCases[c.name] {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			setTTY(t, false)
			api := c.prepare(t)
			api.failChanges = true
			r := api.run(t, c.root, c.stdin, append(append([]string{}, c.args...), "--json")...)
			if r.err == nil {
				t.Fatalf("exit 0; stdout %q", r.stdout)
			}
			if r.stdout != "" {
				t.Errorf("stdout = %q, want nothing", r.stdout)
			}
		})
	}
}

// The commands that ask first, with --json and without --yes.
func TestOrgJSON_ConfirmingCommandsRefuseWithoutYesEvenOnATerminal(t *testing.T) {
	names := []string{"agents kill", "balance auto-topup remove", "members invitations revoke", "members remove", "members transfer-owner", "notifications delete",
		"projects delete", "teams delete", "tokens delete", "tokens revoke-agent"}
	for _, name := range names {
		c := caseNamed(t, orgCases(), name)
		for _, tty := range []bool{true, false} {
			t.Run(name, func(t *testing.T) {
				setTTY(t, tty)
				api := c.prepare(t)
				var args []string
				for _, a := range c.args {
					if a != "--yes" {
						args = append(args, a)
					}
				}
				r := api.run(t, c.root, "y\n", append(args, "--json")...)
				if r.err == nil || !strings.Contains(r.err.Error(), "with --json nothing is asked, so --yes is required; to go ahead, run: ") ||
					!strings.HasSuffix(r.err.Error(), "--yes --json") {
					t.Fatalf("tty=%v: err = %v", tty, r.err)
				}
				if r.stdout != "" {
					t.Errorf("stdout = %q", r.stdout)
				}
				mustNotContain(t, "stderr", r.stderr, "[y/N]")
				if got := api.changes(); len(got) != 0 {
					t.Errorf("changes = %v, want none", got)
				}
			})
		}
	}
}

// ── what the commands print without --json ───────────────────────────────────

func TestOrgText_DefaultOutputIsUnchanged(t *testing.T) {
	old := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = old })
	for _, c := range orgCases() {
		t.Run(c.name, func(t *testing.T) {
			setTTY(t, false)
			api := c.prepare(t)
			r := runCaptured(t, func() cmdRun { return api.run(t, c.root, c.stdin, c.args...) })
			if r.err != nil {
				t.Fatalf("%v\nstderr: %s", r.err, r.stderr)
			}
			got := r.stdout + r.procStdout
			want, ok := orgTexts[c.name]
			if !ok {
				t.Fatalf("GOLDEN %q: %q,", c.name, got)
			}
			if want = api.fill(want); got != want {
				t.Errorf("stdout differs\n got: %q\nwant: %q", got, want)
			}
			if r.procStdout != "" {
				t.Errorf("wrote to the process's stdout: %q", r.procStdout)
			}
			sameRequests(t, "changes", api.changes(), c.changes)
		})
	}
}

// Every list with nothing in it is an empty array, not null and not text.
func TestOrgJSON_EmptyListsAreEmptyArrays(t *testing.T) {
	for _, tc := range []struct {
		name   string
		root   func(*Deps) *cobra.Command
		args   []string
		routes map[string]any
	}{
		{"agents budget list", agentsCmd, []string{"budget", "list"}, map[string]any{"GET /api/v1/agent-budgets": map[string]any{"budgets": []any{}}}},
		{"approvals list", approvalsCmd, []string{"list"}, map[string]any{"GET /api/v1/approvals": map[string]any{"approvals": []any{}}}},
		{"audit", auditCmd, nil, map[string]any{"GET /api/v1/audit": map[string]any{"entries": []any{}, "total": 0}}},
		{"balance payments", balanceCmd, []string{"payments"}, map[string]any{"GET /api/v1/payments": map[string]any{"payments": []any{}}}},
		{"members list", membersCmd, []string{"list"}, map[string]any{"GET /api/v1/members": []any{}}},
		{"members invitations list", membersCmd, []string{"invitations", "list"}, map[string]any{"GET /api/v1/invitations": []any{}}},
		{"notifications list", notificationsCmd, []string{"list"}, map[string]any{"GET /api/v1/orgs/me/channels": map[string]any{"channels": []any{}}}},
		{"orgs list", orgsCmd, []string{"list"}, map[string]any{"GET /api/v1/orgs/mine": map[string]any{"orgs": []any{}}}},
		{"projects", projectsCmd, nil, map[string]any{"GET /api/v1/projects": []any{}}},
		{"projects list", projectsCmd, []string{"list"}, map[string]any{"GET /api/v1/projects": []any{}}},
		{"projects members list", projectsCmd, []string{"members", "list", "app"}, map[string]any{"GET " + projPath + "/members": []any{}}},
		{"teams list", teamsCmd, []string{"list"}, map[string]any{"GET /api/v1/teams": map[string]any{"teams": []any{}}}},
		{"tokens list", tokensCmd, []string{"list"}, map[string]any{"GET /api/v1/tokens": []any{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newAppAPI(t)
			for k, v := range tc.routes {
				api.on(k, v)
			}
			r := api.run(t, tc.root, "", append(append([]string{}, tc.args...), "--json")...)
			if r.err != nil {
				t.Fatal(r.err)
			}
			if got := jsonArray(t, r.stdout); len(got) != 0 {
				t.Errorf("items = %v", got)
			}
			if strings.TrimSpace(r.stdout) != "[]" {
				t.Errorf("stdout = %q, want []", r.stdout)
			}
			mustNotContain(t, "output", r.stdout+r.stderr, "No ", "Nothing ")
		})
	}
}
