package cmd

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/workspace"
)

// The cases of --json on the org and account commands that the table of
// json_org_cases_test.go does not reach: nested items, nulls, partial results.

func runOrg(t *testing.T, api *appAPI, name string, extra ...string) cmdRun {
	t.Helper()
	c := caseNamed(t, orgCases(), name)
	return api.run(t, c.root, "", append(append([]string{}, c.args...), extra...)...)
}

func TestOrgJSON_NestedItemsHaveTheirKeys(t *testing.T) {
	t.Run("ledger entries", func(t *testing.T) {
		c := caseNamed(t, orgCases(), "balance ledger")
		api := c.prepare(t)
		r := runOrg(t, api, "balance ledger", "--json")
		m := jsonObject(t, r.stdout)
		entries := m["entries"].([]any)
		if len(entries) != 2 {
			t.Fatalf("entries = %v", entries)
		}
		first := entries[0].(map[string]any)
		hasKeys(t, first, "entry_id", "delta_micro_eur", "reason", "created_at")
		hasFields(t, first, map[string]any{"entry_id": "le-1", "delta_micro_eur": 25000000.0, "reason": "top-up", "created_at": t1})
		hasFields(t, entries[1].(map[string]any), map[string]any{"delta_micro_eur": -1500.0})
	})
	t.Run("teams", func(t *testing.T) {
		c := caseNamed(t, orgCases(), "teams list")
		api := c.prepare(t)
		r := runOrg(t, api, "teams list", "--json")
		teams := jsonArray(t, r.stdout)
		first := teams[0].(map[string]any)
		hasKeys(t, first["members"].([]any)[0].(map[string]any), "principal_id", "email")
		hasKeys(t, first["projects"].([]any)[0].(map[string]any), "project_id", "project", "role")
		empty := teams[1].(map[string]any)
		if m, p := empty["members"].([]any), empty["projects"].([]any); m == nil || p == nil || len(m) != 0 || len(p) != 0 {
			t.Errorf("an empty team has members %v and projects %v, want two empty arrays", empty["members"], empty["projects"])
		}
	})
	t.Run("a team the API sent without lists", func(t *testing.T) {
		api := newAppAPI(t)
		api.on("GET /api/v1/teams", map[string]any{"teams": []map[string]any{{"id": "team-3", "name": "bare"}}})
		r := runOrg(t, api, "teams list", "--json")
		if err := r.err; err != nil {
			t.Fatal(err)
		}
		mustContain(t, "stdout", r.stdout, `"members": []`, `"projects": []`)
	})
}

func TestOrgJSON_UnknownValuesAreNull(t *testing.T) {
	t.Run("an API that reports no credit breakdown", func(t *testing.T) {
		api := newAppAPI(t)
		api.on("GET /api/v1/orgs/me", orgMe).on("GET /api/v1/orgs/org-1/balance", map[string]any{"balance_micro_eur": 5000000})
		m := jsonObject(t, runOrg(t, api, "balance", "--json").stdout)
		hasKeys(t, m, balanceKeys...)
		hasFields(t, m, map[string]any{"billing_mode": nil, "balance_micro_eur": 5000000.0, "promotional_credit_micro_eur": 0.0,
			"spendable_credit_micro_eur": nil, "burn_micro_eur_hour": nil, "hours_left": nil, "grace_until": nil})
		m = jsonObject(t, runOrg(t, api, "orgs", "--json").stdout)
		hasFields(t, m, map[string]any{"billing_mode": nil, "spendable_credit_micro_eur": nil})
	})
	t.Run("an org in its grace window", func(t *testing.T) {
		api := newAppAPI(t)
		api.on("GET /api/v1/orgs/me", orgMe).on("GET /api/v1/orgs/org-1/balance", map[string]any{
			"balance_micro_eur": 0, "billing_mode": "prepaid", "promotional_credit_micro_eur": 0, "spendable_credit_micro_eur": 0,
			"burn_micro_eur_hour": 250000, "grace_until": "2026-12-16T10:00:00Z"})
		hasFields(t, jsonObject(t, runOrg(t, api, "balance", "--json").stdout), map[string]any{
			"grace_until": "2026-12-16T10:00:00Z", "hours_left": nil, "spendable_credit_micro_eur": 0.0})
	})
	t.Run("a payment that is not invoiced and has no amount", func(t *testing.T) {
		c := caseNamed(t, orgCases(), "balance payments")
		api := c.prepare(t)
		second := jsonArray(t, runOrg(t, api, "balance payments", "--json").stdout)[1].(map[string]any)
		hasFields(t, second, map[string]any{"payment_id": "tr_def", "amount_eur": nil, "invoice_number": nil, "status": "open"})
	})
	t.Run("approvals not decided", func(t *testing.T) {
		c := caseNamed(t, orgCases(), "approvals get")
		api := c.prepare(t)
		api.on("GET /api/v1/approvals/ap-1", approvalPending)
		hasFields(t, jsonObject(t, runOrg(t, api, "approvals get", "--json").stdout), map[string]any{"decided_by": nil, "decided_at": nil, "used_at": nil, "status": "pending"})
	})
	t.Run("a budget without limits", func(t *testing.T) {
		api := newAppAPI(t)
		api.on("PUT /api/v1/agent-budgets/cursor", map[string]any{"agent": "cursor", "daily_limit_eur": nil, "max_vms": 1, "updated_by": "user-1", "updated_at": t0})
		r := api.run(t, agentsCmd, "", "budget", "set", "cursor", "--max-vms", "1", "--json")
		hasFields(t, jsonObject(t, r.stdout), map[string]any{"daily_limit_eur": nil, "max_vms": 1.0})
	})
	t.Run("the second budget and channel", func(t *testing.T) {
		c := caseNamed(t, orgCases(), "agents budget list")
		second := jsonArray(t, runOrg(t, c.prepare(t), "agents budget list", "--json").stdout)[1].(map[string]any)
		hasFields(t, second, map[string]any{"agent": "cursor", "daily_limit_eur": nil, "max_vms": nil, "spent_today_eur": 0.0})
		c = caseNamed(t, orgCases(), "notifications list")
		second = jsonArray(t, runOrg(t, c.prepare(t), "notifications list", "--json").stdout)[1].(map[string]any)
		hasFields(t, second, map[string]any{"channel_id": "ch-2", "last_sent_at": nil, "last_error": "timeout"})
	})
	t.Run("tokens of the whole org, of a deleted project, with an expiry", func(t *testing.T) {
		c := caseNamed(t, orgCases(), "tokens list")
		api := c.prepare(t)
		api.on("GET /api/v1/tokens", []map[string]any{
			{"id": "tok-2", "name": "claude", "scope": "read", "created_at": t0, "expires_at": nil, "expired": false, "project_id": nil, "agent": "claude-code"},
			{"id": "tok-3", "name": "gone", "scope": "deploy", "created_at": t0, "expires_at": "2020-01-01T00:00:00Z", "expired": true, "project_id": "proj-gone", "agent": nil},
		})
		items := jsonArray(t, runOrg(t, api, "tokens list", "--json").stdout)
		hasFields(t, items[0].(map[string]any), map[string]any{"project_id": nil, "project": nil, "agent": "claude-code", "expires_at": nil, "last_used_at": nil, "expired": false})
		hasFields(t, items[1].(map[string]any), map[string]any{"project_id": "proj-gone", "project": nil, "expired": true})
	})
	t.Run("a token that reaches the whole org", func(t *testing.T) {
		api := newAppAPI(t)
		api.on("POST /api/v1/tokens", map[string]any{"id": "tok-5", "name": "all", "scope": "all", "token": secretPAT, "created_at": t0})
		r := api.run(t, tokensCmd, "", "create", "--name", "all", "--scope", "all", "--json")
		m := jsonObject(t, r.stdout)
		hasKeys(t, m, "token_id", "name", "scope", "token", "created_at", "expires_at", "project_id", "project", "agent")
		hasFields(t, m, map[string]any{"expires_at": nil, "project_id": nil, "project": nil, "agent": nil})
	})
	t.Run("an agent token", func(t *testing.T) {
		api := newAppAPI(t)
		api.on("POST /api/v1/tokens", map[string]any{"id": "tok-6", "name": "c", "scope": "read", "token": secretPAT, "created_at": t0,
			"expires_at": t1, "project_id": nil, "agent": "claude-code"})
		r := api.run(t, tokensCmd, "", "create", "--name", "c", "--scope", "read", "--agent", "claude-code", "--json")
		hasFields(t, jsonObject(t, r.stdout), map[string]any{"agent": "claude-code", "expires_at": t1})
	})
	t.Run("a member without an e-mail address", func(t *testing.T) {
		api := newAppAPI(t)
		api.on("GET /api/v1/members", []map[string]any{{"id": "m9", "principal_id": "svc-1", "principal_type": "service", "email": "", "role": "member", "created_at": t0}})
		hasFields(t, jsonArray(t, runOrg(t, api, "members list", "--json").stdout)[0].(map[string]any), map[string]any{"email": nil, "principal_type": "service"})
	})
}

func TestBillingJSON_NoBillingDetailsIsNotAnError(t *testing.T) {
	api := newAppAPI(t)
	api.routes["GET /api/v1/billing/profile"] = appRoute{status: 404, body: map[string]any{"error": "no billing profile"}}
	r := runOrg(t, api, "billing", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, profileKeys...)
	hasFields(t, m, map[string]any{"set": false, "recipient_type": nil, "name": nil, "email": nil, "street": nil, "postal_code": nil, "city": nil,
		"country": nil, "vat_number": nil, "organization_number": nil, "vat_rate": nil, "vat_reverse_charge": false})
	mustNotContain(t, "output", r.stdout+r.stderr, "No billing details")

	// Any other failure still is one, and has no result.
	api2 := newAppAPI(t)
	api2.routes["GET /api/v1/billing/profile"] = appRoute{status: 500, body: map[string]any{"error": "the API is down"}}
	r = runOrg(t, api2, "billing", "--json")
	if r.err == nil || r.stdout != "" {
		t.Errorf("err = %v, stdout = %q", r.err, r.stdout)
	}
}

func TestOrgJSON_OrgsSwitchWritesTheWorkspaceAndSaysWhere(t *testing.T) {
	c := caseNamed(t, orgCases(), "orgs switch")
	api := c.prepare(t)
	if r := runOrg(t, api, "orgs switch", "--json"); r.err != nil {
		t.Fatal(r.err)
	}
	data, err := os.ReadFile(filepath.Join(workspaceDirForTest(t), "workspaces.json"))
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "workspaces.json", string(data), `"org": "zit-2"`, `"org_name": "Beta"`)
}

// workspaceDirForTest is the folder seedWorkspaces gave the workspaces file.
func workspaceDirForTest(t *testing.T) string {
	t.Helper()
	d, err := workspace.Dir()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// ── validate ─────────────────────────────────────────────────────────────────

func TestValidateJSON_AFileWithProblemsIsTheResultAndStillFails(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	body := "[app]\nname = \"web\"\nmemroy_mb = 3\n\n[deploy]\nport = 70000\n"
	if err := os.WriteFile("hero.toml", []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runUnder(t, t.Context(), validateCmd(), "", "validate", "--json")
	if r.err == nil {
		t.Fatal("a file with problems must exit non-zero")
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, "file", "valid", "app_name", "errors")
	hasFields(t, m, map[string]any{"file": "hero.toml", "valid": false, "app_name": "web"})
	errs, _ := m["errors"].([]any)
	if len(errs) < 2 {
		t.Fatalf("errors = %v, want one text per problem", m["errors"])
	}
	var joined []string
	for _, e := range errs {
		line, _ := e.(string)
		if strings.Contains(line, "\n") || !strings.HasPrefix(line, "hero.toml: ") {
			t.Errorf("error %q is not one problem line of hero.toml", line)
		}
		joined = append(joined, line)
	}
	// The same problems are on stderr, in the error the command returns.
	if r.err.Error() != strings.Join(joined, "\n") {
		t.Errorf("err = %q\nerrors = %q", r.err, joined)
	}
	mustContain(t, "errors", strings.Join(joined, "\n"), "app.memroy_mb", "port must be between 1 and 65535")
}

func TestValidateJSON_AFileThatCannotBeParsedHasNoName(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("hero.toml", []byte("[app\nname = "), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runUnder(t, t.Context(), validateCmd(), "", "validate", "--json")
	if r.err == nil {
		t.Fatal("exit 0")
	}
	m := jsonObject(t, r.stdout)
	hasFields(t, m, map[string]any{"valid": false, "app_name": nil})
	if errs, _ := m["errors"].([]any); len(errs) != 1 {
		t.Errorf("errors = %v", m["errors"])
	}
}

func TestValidateJSON_AFileThatCannotBeReadHasNoResult(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, tc := range []struct{ name, arg string }{{"missing", "nothing.toml"}, {"a directory", "."}} {
		t.Run(tc.name, func(t *testing.T) {
			r := runUnder(t, t.Context(), validateCmd(), "", "validate", tc.arg, "--json")
			if r.err == nil || r.stdout != "" {
				t.Fatalf("err = %v, stdout = %q", r.err, r.stdout)
			}
		})
	}
}

func TestValidateJSON_TheTextOfTheErrorsIsUnchanged(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("hero.toml", []byte("[app]\nname = \"web\"\nmemroy_mb = 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := runUnder(t, t.Context(), validateCmd(), "", "validate")
	asJSON := runUnder(t, t.Context(), validateCmd(), "", "validate", "--json")
	if text.err == nil || asJSON.err == nil || text.err.Error() != asJSON.err.Error() {
		t.Errorf("text: %v\njson: %v", text.err, asJSON.err)
	}
	if text.stdout != "" {
		t.Errorf("stdout = %q", text.stdout)
	}
}

// ── init ─────────────────────────────────────────────────────────────────────

func TestInitJSON_ProgressGoesToStderrAndTheFilesAreListed(t *testing.T) {
	c := caseNamed(t, orgCases(), "init")
	api := c.prepare(t)
	r := runOrg(t, api, "init", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	m := jsonObject(t, r.stdout)
	files, _ := m["files"].([]any)
	want := []string{".dockerignore", ".github/workflows/deploy.yml", ".github/workflows/preview.yml", ".gitignore", ".pre-commit-config.yaml",
		"Dockerfile", "README.md", "go.mod", "hero.toml", "main.go"}
	if len(files) != len(want) {
		t.Fatalf("files = %v", files)
	}
	for i, w := range want {
		if files[i] != w {
			t.Errorf("files[%d] = %v, want %s", i, files[i], w)
		}
		if _, err := os.Stat(filepath.Join(api.dir, w)); err != nil {
			t.Errorf("%s was not written: %v", w, err)
		}
	}
	mustContain(t, "stderr", r.stderr, "Wrote hero.toml", "Next:", "heroctl deploy --project app")
	mustNotContain(t, "stdout", r.stdout, "Wrote", "Next:")
}

func TestInitJSON_WithoutAProjectItIsNull(t *testing.T) {
	api := newAppAPI(t)
	t.Chdir(api.dir)
	r := api.run(t, noDeps(initCmd), "", "--name", "shop", "--no-git", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	m := jsonObject(t, r.stdout)
	hasFields(t, m, map[string]any{"project": nil, "lang": "static", "name": "shop"})
	files, _ := m["files"].([]any)
	for _, f := range files {
		if strings.HasPrefix(f.(string), ".github") {
			t.Errorf("a workflow was written without a project: %v", f)
		}
	}
}

func TestInitJSON_ReportsTheGitRepositoryItMade(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	api := newAppAPI(t)
	t.Chdir(api.dir)
	r := api.run(t, noDeps(initCmd), "", "--name", "shop", "--json")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.stderr)
	}
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"git_initialized": true})
	if _, err := os.Stat(filepath.Join(api.dir, ".git")); err != nil {
		t.Errorf("no repository: %v", err)
	}
	mustContain(t, "stderr", r.stderr, "Ran git init")
	// A second run finds the repository and does not make one.
	r = api.run(t, noDeps(initCmd), "", "--name", "shop", "--force", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"git_initialized": false})
}

func TestInitJSON_AFailureAfterSomeFilesKeepsTheResult(t *testing.T) {
	api := newAppAPI(t)
	t.Chdir(api.dir)
	// Dockerfile is a folder, so writing it fails, after the files that sort before it.
	if err := os.Mkdir(filepath.Join(api.dir, "Dockerfile"), 0o750); err != nil {
		t.Fatal(err)
	}
	r := api.run(t, noDeps(initCmd), "", "--name", "shop", "--lang", "go", "--project", "app", "--no-git", "--force", "--json")
	if r.err == nil {
		t.Fatal("exit 0")
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, "name", "lang", "directory", "project", "files", "git_initialized", "error")
	hasFields(t, m, map[string]any{"git_initialized": false, "project": "app"})
	files, _ := m["files"].([]any)
	want := []any{".dockerignore", ".github/workflows/deploy.yml", ".github/workflows/preview.yml", ".gitignore", ".pre-commit-config.yaml"}
	if len(files) != len(want) {
		t.Fatalf("files = %v, want %v", files, want)
	}
	for i := range want {
		if files[i] != want[i] {
			t.Errorf("files[%d] = %v, want %v", i, files[i], want[i])
		}
	}
	if e, _ := m["error"].(string); e != r.err.Error() {
		t.Errorf("error = %q, want %q", e, r.err)
	}
}

func TestInitJSON_RefusedBeforeWritingHasNoResult(t *testing.T) {
	api := newAppAPI(t)
	t.Chdir(api.dir)
	if err := os.WriteFile(filepath.Join(api.dir, "hero.toml"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--no-git"}, {"--lang", "cobol"}, {"--name", "Bad Name!"}} {
		r := api.run(t, noDeps(initCmd), "", append(args, "--json")...)
		if r.err == nil || r.stdout != "" {
			t.Errorf("%v: err = %v, stdout = %q", args, r.err, r.stdout)
		}
	}
}

// ── ci github ────────────────────────────────────────────────────────────────

func TestCIGitHubJSON_TheTokenGoesToGitHubAndNowhereElse(t *testing.T) {
	c := caseNamed(t, orgCases(), "ci github set-secret")
	api := c.prepare(t)
	gh := stubGitHubSecret(t, nil)
	r := runOrg(t, api, "ci github set-secret", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if gh.calls != 1 || gh.name != "HERO_TOKEN" || gh.value != secretPAT {
		t.Errorf("gh got %+v", gh)
	}
	mustNotContain(t, "output", r.stdout+r.stderr, secretPAT)
	mustContain(t, "stderr", r.stderr, "Wrote .github/workflows/deploy.yml", "set the repository secret HERO_TOKEN")
	if _, err := os.Stat(filepath.Join(api.dir, ".github", "workflows", "preview.yml")); err != nil {
		t.Error(err)
	}
}

func TestCIGitHubJSON_AFailureAfterTheTokenWasMadeKeepsItsID(t *testing.T) {
	c := caseNamed(t, orgCases(), "ci github set-secret")
	api := c.prepare(t)
	stubGitHubSecret(t, errors.New("gh is not installed"))
	r := runOrg(t, api, "ci github set-secret", "--json")
	if r.err == nil || !strings.Contains(r.err.Error(), "the secret was not set") {
		t.Fatalf("err = %v", r.err)
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, "project", "branch", "image", "preview", "files", "secret_set", "secret_name", "token_id", "token_name", "token_project_id", "error")
	hasFields(t, m, map[string]any{"secret_set": false, "secret_name": nil, "token_id": "tok-1", "token_name": "github-x", "token_project_id": "proj-1",
		"files": []any{".github/workflows/deploy.yml", ".github/workflows/preview.yml"}})
	if e, _ := m["error"].(string); e != r.err.Error() || !strings.Contains(e, "heroctl tokens delete tok-1") {
		t.Errorf("error = %q", e)
	}
	mustNotContain(t, "output", r.stdout+r.stderr, secretPAT)
}

func TestCIGitHubJSON_AFailureToMakeTheTokenKeepsTheFiles(t *testing.T) {
	c := caseNamed(t, orgCases(), "ci github set-secret")
	api := c.prepare(t)
	api.failChanges = true
	r := runOrg(t, api, "ci github set-secret", "--json")
	if r.err == nil {
		t.Fatal("exit 0")
	}
	m := jsonObject(t, r.stdout)
	hasFields(t, m, map[string]any{"secret_set": false, "token_id": nil, "files": []any{".github/workflows/deploy.yml", ".github/workflows/preview.yml"}})
	if m["error"] == nil {
		t.Error("no error field")
	}
}

func TestCIGitHubJSON_RefusedBeforeWritingHasNoResult(t *testing.T) {
	t.Run("no hero.toml", func(t *testing.T) {
		api := newAppAPI(t)
		t.Chdir(api.dir)
		r := api.run(t, ciCmd, "", "github", "--project", "app", "--json")
		if r.err == nil || r.stdout != "" {
			t.Fatalf("err = %v, stdout = %q", r.err, r.stdout)
		}
	})
	t.Run("a workflow is there", func(t *testing.T) {
		c := caseNamed(t, orgCases(), "ci github")
		api := c.prepare(t)
		if err := os.MkdirAll(filepath.Join(api.dir, ".github", "workflows"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(api.dir, ".github", "workflows", "deploy.yml"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		r := runOrg(t, api, "ci github", "--json")
		if r.err == nil || r.stdout != "" {
			t.Fatalf("err = %v, stdout = %q", r.err, r.stdout)
		}
	})
}

// ── workspace ────────────────────────────────────────────────────────────────

func TestWorkspaceJSON_TheActiveOneFollowsTheEnvironment(t *testing.T) {
	c := caseNamed(t, orgCases(), "workspace list")
	api := c.prepare(t)
	t.Setenv("HERO_WORKSPACE", "default")
	items := jsonArray(t, runOrg(t, api, "workspace list", "--json").stdout)
	if items[0].(map[string]any)["active"] != false || items[1].(map[string]any)["active"] != true {
		t.Errorf("items = %v", items)
	}
	if got := jsonObject(t, runOrg(t, api, "workspace current", "--json").stdout); got["name"] != "default" {
		t.Errorf("current = %v", got)
	}
}

func TestWorkspaceJSON_ACommandThatFailsHasNoResult(t *testing.T) {
	c := caseNamed(t, orgCases(), "workspace use")
	api := c.prepare(t)
	for _, args := range [][]string{{"use", "ghost"}, {"set", "ghost", "--project", "x"}, {"delete", "ghost"}, {"delete", "default"}, {"create", "Bad Name"}, {"create", "acme"}} {
		r := api.run(t, noDeps(workspaceCmd), "", append(args, "--json")...)
		if r.err == nil || r.stdout != "" {
			t.Errorf("%v: err = %v, stdout = %q", args, r.err, r.stdout)
		}
	}
}

// ── help ─────────────────────────────────────────────────────────────────────

func TestTheRootHelpSaysEveryCommandHasJSONExceptTheListedOnes(t *testing.T) {
	root := newRootCmd()
	help := root.Long
	mustContain(t, "root help", help, "Every command supports it except these")
	mustNotContain(t, "root help", help, "yet", "refuse the flag")
	if f := root.PersistentFlags().Lookup("json"); f == nil || strings.Contains(f.Usage, "supported commands only") ||
		!strings.Contains(f.Usage, "not on the commands listed in heroctl --help") {
		t.Errorf("--json usage = %+v", f)
	}
}

func TestWorkspaceHasLoginIgnoresANameThatIsNotAWorkspaceName(t *testing.T) {
	seedWorkspaces(t)
	dir, err := workspace.Dir()
	if err != nil {
		t.Fatal(err)
	}
	// A file that "../tokens/acme" would reach from the tokens folder, and one the name
	// could point to by a path.
	outside := filepath.Join(dir, "outside.json")
	if err := os.WriteFile(outside, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !workspaceHasLogin("acme") {
		t.Fatal("the seeded login of acme is not seen")
	}
	for _, name := range []string{"../outside", "../tokens/acme", "acme/../acme", "/etc/passwd", "Acme", ""} {
		if workspaceHasLogin(name) {
			t.Errorf("workspaceHasLogin(%q) = true", name)
		}
	}
}
