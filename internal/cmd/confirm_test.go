package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"
)

// The one confirmation convention: every command that deletes or hands over
// something asks first, on stderr, and refuses without --yes when nobody can be asked.

// recorder is a fake API that records every request, and the volume scripts a
// command would have run in an app, which are changes too.
type recorder struct {
	mu    sync.Mutex
	calls []string // "METHOD /path", and "SCRIPT" for a script run in an app
	vols  []map[string]any
}

func (r *recorder) add(s string) {
	r.mu.Lock()
	r.calls = append(r.calls, s)
	r.mu.Unlock()
}

func (r *recorder) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

// changes are the requests that are not reads.
func (r *recorder) changes() []string {
	var out []string
	for _, c := range r.all() {
		if !strings.HasPrefix(c, "GET ") {
			out = append(out, c)
		}
	}
	return out
}

func (r *recorder) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		key := req.Method + " " + req.URL.Path
		r.add(key)
		enc := json.NewEncoder(w)
		switch key {
		case "GET /api/v1/projects":
			_ = enc.Encode([]map[string]any{{"id": "proj-1", "name": "app"}})
		case "GET /api/v1/projects/proj-1/volumes":
			_ = enc.Encode(r.vols)
		case "GET /api/v1/projects/proj-1/deployments":
			_ = enc.Encode([]map[string]any{
				{"app_name": "shop", "status": "running", "image": "api/x/app:1"},
				{"app_name": "shop-db", "status": "running", "image": "docker.io/library/postgres:17-alpine",
					"labels": map[string]string{"hero-managed-db": "postgres", "hero-db-for": "shop"}},
			})
		case "GET /api/v1/projects/proj-1/deployments/web":
			_ = enc.Encode(map[string]any{"id": "d1", "app_name": "web"})
		case "GET /api/v1/teams":
			_ = enc.Encode(map[string]any{"teams": []map[string]any{{"id": "team-1", "name": "backend"}}})
		case "GET /api/v1/members":
			_ = enc.Encode([]map[string]any{{"id": "m1", "principal_id": "pr-1", "email": "anna@example.com", "role": "member"}})
		case "GET /api/v1/orgs/me/channels":
			_ = enc.Encode(map[string]any{"channels": []map[string]any{{"id": "ch-1", "name": "ops", "kind": "slack"}}})
		case "POST /api/v1/agents/claude-code/kill":
			_ = enc.Encode(map[string]any{"agent": "claude-code", "revoked_tokens": 2, "stopped_vms": 1})
		case "DELETE /api/v1/tokens/agents/claude-code":
			_ = enc.Encode(map[string]any{"revoked": 3})
		default:
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// defaultVols has the volumes the commands look up: "data", which is free, and the
// data volume of the managed database "shop-db".
func defaultVols() []map[string]any {
	return []map[string]any{
		{"id": "vol-1", "name": "data", "size_gb": 2, "status": "available"},
		{"id": "vol-9", "name": "shop-db-data", "size_gb": 5, "status": "available"},
	}
}

// confirmCase is one command that confirms.
type confirmCase struct {
	name string
	root func(*Deps) *cobra.Command
	args []string // the command line below the root, without --yes
	// prompt is the question, without " [y/N] "; success the exact stdout of a run
	// that went ahead.
	prompt, success string
	// noTerminal is the exact refusal without a terminal; retry is inside it.
	noTerminal, retry string
	// changes are the requests a run that went ahead sends besides reads, in order.
	changes []string
	// force: the old --force still works, as a hidden alias.
	force bool
	// vols is what the project's volume list answers; nil is defaultVols.
	vols []map[string]any
	// stubScripts: the command runs a script in an app instead of calling the API.
	stubScripts bool
}

func confirmCases() []confirmCase {
	const p = "/api/v1/projects/proj-1"
	return []confirmCase{
		{
			name: "db destroy", root: dbCmd, force: true,
			args:       []string{"destroy", "shop-db", "--project", "app"},
			prompt:     `Permanently delete database "shop-db" with all its data?`,
			noTerminal: `deleting database "shop-db" in project "app" needs confirmation and there is no terminal to ask on; to delete it, run: heroctl db destroy shop-db --project app --yes`,
			retry:      "heroctl db destroy shop-db --project app --yes",
			success:    "Database shop-db deleted.\n",
			changes: []string{"DELETE " + p + "/deployments/shop-db", "DELETE " + p + "/volumes/vol-9",
				"DELETE " + p + "/secrets/SHOP_DB_PASSWORD", "DELETE " + p + "/secrets/SHOP_DB_URL"},
		},
		{
			name: "volumes destroy", root: volumesCmd, force: true,
			args:       []string{"destroy", "data", "--project", "app"},
			prompt:     `Are you sure you want to permanently destroy volume "data" (2 GB)?`,
			noTerminal: `destroying volume "data" in project "app" needs confirmation and there is no terminal to ask on; to destroy it, run: heroctl volumes destroy data --project app --yes`,
			retry:      "heroctl volumes destroy data --project app --yes",
			success:    "Volume \"data\" destroyed.\n",
			changes:    []string{"DELETE " + p + "/volumes/vol-1"},
		},
		{
			name: "volumes snapshots delete", root: volumesCmd, force: true,
			args:       []string{"snapshots", "delete", "data", "snap-1", "--project", "app"},
			prompt:     `Remove recovery point "snap-1" of volume "data"?`,
			noTerminal: `removing recovery point "snap-1" of volume "data" in project "app" needs confirmation and there is no terminal to ask on; to remove it, run: heroctl volumes snapshots delete data snap-1 --project app --yes`,
			retry:      "heroctl volumes snapshots delete data snap-1 --project app --yes",
			success:    "Recovery point \"snap-1\" removed.\n",
			changes:    []string{"DELETE " + p + "/volumes/vol-1/snapshots/snap-1"},
		},
		{
			name: "volumes snapshots restore", root: volumesCmd, force: true,
			args:       []string{"snapshots", "restore", "data", "snap-1", "--project", "app"},
			prompt:     `Roll volume "data" back to "snap-1"? Everything written since is discarded and there is no undo.`,
			noTerminal: `rolling volume "data" in project "app" back to "snap-1" needs confirmation and there is no terminal to ask on; to restore it, run: heroctl volumes snapshots restore data snap-1 --project app --yes`,
			retry:      "heroctl volumes snapshots restore data snap-1 --project app --yes",
			success:    "Volume \"data\" restored to \"snap-1\".\n",
			changes:    []string{"POST " + p + "/volumes/vol-1/snapshots/snap-1/restore"},
		},
		{
			name: "projects delete", root: projectsCmd, vols: []map[string]any{},
			args:       []string{"delete", "app"},
			prompt:     `Delete project "app" with everything in it? This stops and removes all of its apps and deletes their history, its secrets and its project tokens; it cannot be undone.`,
			noTerminal: `deleting project "app" needs confirmation and there is no terminal to ask on; to delete it, run: heroctl projects delete app --yes`,
			retry:      "heroctl projects delete app --yes",
			success:    "Project \"app\" deleted.\n",
			changes:    []string{"DELETE " + p},
		},
		{
			name: "secrets delete", root: secretsCmd,
			args:       []string{"delete", "DB_URL", "--project", "app"},
			prompt:     `Delete secret "DB_URL" in project "app"? Its value cannot be recovered.`,
			noTerminal: `deleting secret "DB_URL" in project "app" needs confirmation and there is no terminal to ask on; to delete it, run: heroctl secrets delete DB_URL --project app --yes`,
			retry:      "heroctl secrets delete DB_URL --project app --yes",
			success:    "Secret \"DB_URL\" deleted.\n",
			changes:    []string{"DELETE " + p + "/secrets/DB_URL"},
		},
		{
			name: "teams delete", root: teamsCmd,
			args:       []string{"delete", "backend"},
			prompt:     `Delete team "backend"? Its members lose the projects they had through it; it cannot be undone.`,
			noTerminal: `deleting team "backend" needs confirmation and there is no terminal to ask on; to delete it, run: heroctl teams delete backend --yes`,
			retry:      "heroctl teams delete backend --yes",
			success:    "Team backend deleted.\n",
			changes:    []string{"DELETE /api/v1/teams/team-1"},
		},
		{
			name: "tokens delete", root: tokensCmd,
			args:       []string{"delete", "tok-1"},
			prompt:     `Delete token tok-1? Whatever uses it stops working at once; it cannot be undone.`,
			noTerminal: `deleting token tok-1 needs confirmation and there is no terminal to ask on; to delete it, run: heroctl tokens delete tok-1 --yes`,
			retry:      "heroctl tokens delete tok-1 --yes",
			success:    "Token tok-1 deleted/revoked.\n",
			changes:    []string{"DELETE /api/v1/tokens/tok-1"},
		},
		{
			name: "notifications delete", root: notificationsCmd,
			args:       []string{"delete", "ops"},
			prompt:     `Delete alert channel "ops"? Alerts are no longer sent to it.`,
			noTerminal: `deleting alert channel "ops" needs confirmation and there is no terminal to ask on; to delete it, run: heroctl notifications delete ops --yes`,
			retry:      "heroctl notifications delete ops --yes",
			success:    "Channel \"ops\" removed.\n",
			changes:    []string{"DELETE /api/v1/orgs/me/channels/ch-1"},
		},
		{
			name: "volumes rm", root: volumesCmd, stubScripts: true,
			vols:       []map[string]any{{"id": "v1", "attached_deployment_id": "d1", "mount_path": "/data"}},
			args:       []string{"rm", "web:/data/old.log", "--project", "app"},
			prompt:     `Delete file "/data/old.log" on app "web" in project "app"? Only a snapshot brings it back.`,
			noTerminal: `deleting "/data/old.log" on app "web" in project "app" needs confirmation and there is no terminal to ask on; to delete it, run: heroctl volumes rm web:/data/old.log --project app --yes`,
			retry:      "heroctl volumes rm web:/data/old.log --project app --yes",
			success:    "Deleted web:/data/old.log\n",
			changes:    []string{"SCRIPT"},
		},
		{
			name: "volumes rm -r", root: volumesCmd, stubScripts: true,
			vols:       []map[string]any{{"id": "v1", "attached_deployment_id": "d1", "mount_path": "/data"}},
			args:       []string{"rm", "web:/data/cache", "-r", "--project", "app"},
			prompt:     `Delete folder "/data/cache" and everything in it on app "web" in project "app"? Only a snapshot brings it back.`,
			noTerminal: `deleting "/data/cache" on app "web" in project "app" needs confirmation and there is no terminal to ask on; to delete it, run: heroctl volumes rm web:/data/cache --project app --yes -r`,
			retry:      "heroctl volumes rm web:/data/cache --project app --yes -r",
			success:    "Deleted web:/data/cache\n",
			changes:    []string{"SCRIPT"},
		},
		{
			name: "members remove", root: membersCmd,
			args:       []string{"remove", "pr-1"},
			prompt:     `Remove member pr-1 from the organisation? They lose access to it and its projects.`,
			noTerminal: `removing member pr-1 needs confirmation and there is no terminal to ask on; to remove them, run: heroctl members remove pr-1 --yes`,
			retry:      "heroctl members remove pr-1 --yes",
			success:    "Member pr-1 removed.\n",
			changes:    []string{"DELETE /api/v1/members/pr-1"},
		},
		{
			name: "members invitations revoke", root: membersCmd,
			args:       []string{"invitations", "revoke", "inv-1"},
			prompt:     `Revoke invitation inv-1? Its token stops working.`,
			noTerminal: `revoking invitation inv-1 needs confirmation and there is no terminal to ask on; to revoke it, run: heroctl members invitations revoke inv-1 --yes`,
			retry:      "heroctl members invitations revoke inv-1 --yes",
			success:    "Invitation inv-1 revoked.\n",
			changes:    []string{"DELETE /api/v1/invitations/inv-1"},
		},
		{
			name: "tokens revoke-agent", root: tokensCmd,
			args:       []string{"revoke-agent", "claude-code"},
			prompt:     `Revoke every token you handed to agent claude-code? Anything that uses them stops working.`,
			noTerminal: `revoking the tokens of agent claude-code needs confirmation and there is no terminal to ask on; to revoke them, run: heroctl tokens revoke-agent claude-code --yes`,
			retry:      "heroctl tokens revoke-agent claude-code --yes",
			success:    "Revoked 3 tokens of agent claude-code.\n",
			changes:    []string{"DELETE /api/v1/tokens/agents/claude-code"},
		},
		{
			name: "members transfer-owner", root: membersCmd,
			args:       []string{"transfer-owner", "anna@example.com"},
			prompt:     `Hand the organisation to anna@example.com? You stay on as an admin, and only the new owner can hand it back.`,
			noTerminal: `handing the organisation to anna@example.com needs confirmation and there is no terminal to ask on; to hand it over, run: heroctl members transfer-owner anna@example.com --yes`,
			retry:      "heroctl members transfer-owner anna@example.com --yes",
			success:    "anna@example.com now owns the organisation; you are an admin.\n",
			changes:    []string{"POST /api/v1/orgs/me/owner"},
		},
		// The commands that already followed the convention before this package.
		{
			name: "agents kill", root: agentsCmd,
			args:       []string{"kill", "claude-code"},
			prompt:     `Revoke every token of agent claude-code and stop all of its VMs?`,
			noTerminal: `kill needs confirmation and there is no terminal to ask on; run again with --yes`,
			retry:      "heroctl agents kill claude-code --yes",
			success:    "Agent claude-code stopped: 2 tokens revoked, 1 VMs stopped.\n",
			changes:    []string{"POST /api/v1/agents/claude-code/kill"},
		},
		{
			name: "sandbox delete", root: sandboxCmd,
			args:       []string{"delete", "dev", "--project", "app"},
			prompt:     `Delete sandbox "dev" and everything on its disk? This cannot be undone.`,
			noTerminal: `delete needs confirmation and there is no terminal to ask on; run again with --yes`,
			retry:      "heroctl sandbox delete dev --project app --yes",
			success:    "Sandbox \"dev\" deleted.\n",
			changes:    []string{"DELETE " + p + "/deployments/dev"},
		},
		{
			name: "sandbox reset", root: sandboxCmd,
			args:       []string{"reset", "dev", "--project", "app"},
			prompt:     `Reset sandbox "dev"? Everything on its disk is replaced by a fresh base image.`,
			noTerminal: `reset needs confirmation and there is no terminal to ask on; run again with --yes`,
			retry:      "heroctl sandbox reset dev --project app --yes",
			success:    "Sandbox \"dev\" reset. Start it with: heroctl sandbox start dev --project app\n",
			changes:    []string{"POST " + p + "/deployments/dev/reset"},
		},
		{
			name: "deployments delete", root: deploymentsCmd,
			args:       []string{"delete", "web", "--project", "app"},
			prompt:     `Delete app "web" in project "app"? This stops it and removes the app with all its deployments; it cannot be undone. Its volumes are kept and still billed (remove them with heroctl volumes destroy).`,
			noTerminal: `deleting app "web" in project "app" needs confirmation and there is no terminal to ask on; to delete it, run: heroctl deployments delete web --project app --yes`,
			retry:      "heroctl deployments delete web --project app --yes",
			success:    "Deployment web deleted.\n",
			changes:    []string{"DELETE " + p + "/deployments/web"},
		},
	}
}

// confirmRun is one run of a confirming command.
type confirmRun struct {
	cmdRun
	rec *recorder
	// procStdout is what reached the process's own stdout, which is not for commands.
	procStdout string
}

func runConfirm(t *testing.T, tc confirmCase, tty bool, stdin string, extra ...string) confirmRun {
	t.Helper()
	setTTY(t, tty)
	rec := &recorder{vols: tc.vols}
	if rec.vols == nil {
		rec.vols = defaultVols()
	}
	srv := rec.server(t)
	if tc.stubScripts {
		old := runVolumeScript
		runVolumeScript = func(context.Context, *Deps, string, string, []string, io.Reader, io.Writer) (int, error) {
			rec.add("SCRIPT")
			return 0, nil
		}
		t.Cleanup(func() { runVolumeScript = old })
	}

	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldStdout := os.Stdout
	os.Stdout = pw
	done := make(chan string)
	go func() { b, _ := io.ReadAll(pr); done <- string(b) }()

	top := tc.root(newTestDeps(srv))
	args := append([]string{top.Name()}, append(append([]string(nil), tc.args...), extra...)...)
	r := runUnder(t, context.Background(), top, stdin, args...)

	os.Stdout = oldStdout
	_ = pw.Close()
	proc := <-done
	_ = pr.Close()
	return confirmRun{cmdRun: r, rec: rec, procStdout: proc}
}

func TestConfirm_NoTerminalAndNoYesRefusesBeforeAnyRequest(t *testing.T) {
	for _, tc := range confirmCases() {
		t.Run(tc.name, func(t *testing.T) {
			for _, stdin := range []string{"", "y\n"} {
				r := runConfirm(t, tc, false, stdin)
				if r.err == nil {
					t.Fatalf("stdin %q: no terminal and no --yes must fail", stdin)
				}
				if r.err.Error() != tc.noTerminal {
					t.Errorf("error = %q\nwant    %q", r.err, tc.noTerminal)
				}
				if !strings.Contains(r.err.Error(), tc.retry) && !strings.Contains(tc.noTerminal, "run again with --yes") {
					t.Errorf("error %q does not name %q", r.err, tc.retry)
				}
				if got := r.rec.all(); len(got) != 0 {
					t.Errorf("requests = %v, want none: the refusal comes first", got)
				}
				if r.stdout != "" || r.procStdout != "" {
					t.Errorf("stdout %q, process stdout %q", r.stdout, r.procStdout)
				}
				mustNotContain(t, "stderr", r.stderr, "[y/N]", "Aborted")
			}
		})
	}
}

func TestConfirm_YesSendsExactlyTheChange(t *testing.T) {
	for _, tc := range confirmCases() {
		t.Run(tc.name, func(t *testing.T) {
			flags := []string{"--yes", "-y"}
			if tc.force {
				flags = append(flags, "--force")
			}
			for _, flag := range flags {
				for _, tty := range []bool{false, true} {
					r := runConfirm(t, tc, tty, "", flag)
					if r.err != nil {
						t.Fatalf("%s tty=%v: %v", flag, tty, r.err)
					}
					if got := r.rec.changes(); !reflect.DeepEqual(got, tc.changes) {
						t.Errorf("%s tty=%v: changes = %v, want %v", flag, tty, got, tc.changes)
					}
					if r.stdout != tc.success {
						t.Errorf("%s tty=%v: stdout = %q, want %q", flag, tty, r.stdout, tc.success)
					}
					if r.stderr != "" || r.procStdout != "" {
						t.Errorf("%s tty=%v: asked or wrote anyway: stderr %q, process stdout %q", flag, tty, r.stderr, r.procStdout)
					}
				}
			}
		})
	}
}

func TestConfirm_ATerminalIsAskedOnStderr(t *testing.T) {
	for _, tc := range confirmCases() {
		t.Run(tc.name, func(t *testing.T) {
			question := tc.prompt + " [y/N] "
			for _, stdin := range []string{"n\n", "\n", "no\n", "sure\n", ""} {
				r := runConfirm(t, tc, true, stdin)
				if r.err != nil {
					t.Fatalf("stdin %q: declining is not an error: %v", stdin, r.err)
				}
				if got := r.rec.changes(); len(got) != 0 {
					t.Errorf("stdin %q: declined, yet %v", stdin, got)
				}
				if want := question + "Aborted.\n"; r.stderr != want {
					t.Errorf("stdin %q: stderr = %q, want %q", stdin, r.stderr, want)
				}
				if r.stdout != "" || r.procStdout != "" {
					t.Errorf("stdin %q: stdout %q, process stdout %q: the prompt belongs on stderr", stdin, r.stdout, r.procStdout)
				}
			}
			for _, stdin := range []string{"y\n", "yes\n", "Y\n"} {
				r := runConfirm(t, tc, true, stdin)
				if r.err != nil {
					t.Fatalf("stdin %q: %v", stdin, r.err)
				}
				if got := r.rec.changes(); !reflect.DeepEqual(got, tc.changes) {
					t.Errorf("stdin %q: changes = %v, want %v", stdin, got, tc.changes)
				}
				if r.stderr != question {
					t.Errorf("stdin %q: stderr = %q, want %q", stdin, r.stderr, question)
				}
				if n := strings.Count(r.stderr, "[y/N]"); n != 1 {
					t.Errorf("stdin %q: [y/N] shown %d times", stdin, n)
				}
				if r.stdout != tc.success || r.procStdout != "" {
					t.Errorf("stdin %q: stdout = %q (want %q), process stdout %q", stdin, r.stdout, tc.success, r.procStdout)
				}
			}
		})
	}
}

// The command with the flag the help promises: --yes/-y, documented, --force hidden
// where it existed before.
func TestConfirm_HelpDocumentsYesAndHidesForce(t *testing.T) {
	for _, tc := range confirmCases() {
		t.Run(tc.name, func(t *testing.T) {
			top := tc.root(newTestDeps(httptest.NewServer(http.NotFoundHandler())))
			c, _, err := top.Find(tc.args)
			if err != nil || c == top {
				t.Fatalf("command not found: %v", err)
			}
			yes := c.Flags().Lookup("yes")
			if yes == nil || yes.Shorthand != "y" || yes.Hidden || yes.Usage == "" {
				t.Fatalf("--yes = %+v", yes)
			}
			if tc.name != "agents kill" && tc.name != "deployments delete" && !strings.Contains(yes.Usage, "needed without a terminal") &&
				!strings.Contains(yes.Usage, "Do not ask for confirmation") {
				t.Errorf("--yes usage = %q", yes.Usage)
			}
			force := c.Flags().Lookup("force")
			switch {
			case tc.force && (force == nil || !force.Hidden):
				t.Errorf("--force must stay, hidden: %+v", force)
			case !tc.force && force != nil:
				t.Errorf("--force is new here: %+v", force)
			}
			if strings.Contains(c.UsageString(), "--force") {
				t.Errorf("--force shows in the usage:\n%s", c.UsageString())
			}
			if tc.name == "agents kill" || tc.name == "deployments delete" || strings.HasPrefix(tc.name, "sandbox") {
				return // their help predates this package and is not changed
			}
			if !strings.Contains(c.Long, "--yes") || !strings.Contains(strings.ToLower(c.Long), "without a terminal") || !strings.Contains(strings.ToLower(c.Long), "asks first") {
				t.Errorf("Long does not say that it asks, and refuses without a terminal unless --yes: %q", c.Long)
			}
			if !strings.Contains(c.Example, "--yes") {
				t.Errorf("Example lacks --yes: %q", c.Example)
			}
		})
	}
}

// --json never asks, not even on a terminal: it needs --yes, and the refusal says only
// what applies to --json.
func TestConfirm_JSONRefusalWordingOfTheNewCommandsNeverMentionsATerminal(t *testing.T) {
	// The commands of this package do not take --json yet (parts b and c convert them),
	// so the wording is checked on the helper they all share; rollback and deploy
	// check it on their own commands.
	for _, tty := range []bool{true, false} {
		setTTY(t, tty)
		c := &cobra.Command{Use: "x", RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := confirmDestructiveWith(cmd, false, "Sure?", errors.New("no terminal here"), "heroctl x --yes")
			return err
		}}
		markJSON(c)
		r := runUnder(t, context.Background(), c, "y\n", "x", "--json")
		want := "with --json nothing is asked, so --yes is required; to go ahead, run: heroctl x --yes --json"
		if r.err == nil || r.err.Error() != want {
			t.Errorf("tty=%v: error = %v, want %q", tty, r.err, want)
		}
		mustNotContain(t, "output", r.stdout+r.stderr, "[y/N]")
	}
	// Without --json the caller's error comes back unchanged.
	setTTY(t, false)
	c := &cobra.Command{Use: "x", RunE: func(cmd *cobra.Command, _ []string) error {
		_, err := confirmDestructiveWith(cmd, false, "Sure?", errors.New("no terminal here"), "heroctl x --yes")
		return err
	}}
	if r := runUnder(t, context.Background(), c, "", "x"); r.err == nil || r.err.Error() != "no terminal here" {
		t.Errorf("error = %v", r.err)
	}
}

func TestProjectsDelete_AProjectWithVolumesIsNotDeletedAndNothingIsStopped(t *testing.T) {
	tc := confirmCases()[4]
	if tc.name != "projects delete" {
		t.Fatalf("case %q", tc.name)
	}
	tc.vols = []map[string]any{{"id": "vol-1", "name": "a", "size_gb": 1}, {"id": "vol-2", "name": "b", "size_gb": 1}}
	for _, tty := range []bool{true, false} {
		for _, extra := range [][]string{nil, {"--yes"}} {
			if !tty && extra == nil {
				continue // refused for the missing terminal before it looks
			}
			r := runConfirm(t, tc, tty, "y\n", extra...)
			want := `project "app" still has 2 volume(s) (a, b); a project with volumes cannot be deleted, and the server would stop its apps before refusing. Remove them first: heroctl volumes destroy <name> --project app`
			if r.err == nil || r.err.Error() != want {
				t.Errorf("tty=%v %v: error = %v\nwant %q", tty, extra, r.err, want)
			}
			if got := r.rec.changes(); len(got) != 0 {
				t.Errorf("tty=%v %v: sent %v", tty, extra, got)
			}
			if r.stdout != "" || strings.Contains(r.stderr, "[y/N]") {
				t.Errorf("tty=%v %v: stdout %q, stderr %q: it must fail before asking", tty, extra, r.stdout, r.stderr)
			}
		}
	}
}

func TestAgentsKill_ShowsTheQuestionOnce(t *testing.T) {
	var tc confirmCase
	for _, c := range confirmCases() {
		if c.name == "agents kill" {
			tc = c
		}
	}
	r := runConfirm(t, tc, true, "n\n")
	if n := strings.Count(r.stderr, "[y/N]"); n != 1 {
		t.Errorf("[y/N] shown %d times: %q", n, r.stderr)
	}
}

// preview delete is run by CI when a pull request closes, so it never asks.
func TestConfirm_PreviewDeleteStaysWithoutAQuestion(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	c := previewDeleteCmd(newTestDeps(srv))
	if c.Flags().Lookup("yes") != nil {
		t.Error("preview delete must not take --yes: CI runs it without")
	}
	mustContain(t, "Long", c.Long, "does not ask for confirmation, because CI runs it when a pull request closes")
}
