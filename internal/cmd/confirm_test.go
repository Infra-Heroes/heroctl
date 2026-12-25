package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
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
		case "GET /api/v1/projects/proj-1/images":
			_ = enc.Encode([]map[string]any{{"tag": "9a21be8", "size_bytes": 12 << 20, "rollback_for": []string{"api", "web"}}})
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
			prompt:     `Delete database "shop-db" with all its data? What is deleted stays in the trash for 7 days (heroctl trash restore brings it back).`,
			noTerminal: `deleting database "shop-db" in project "app" needs confirmation and there is no terminal to ask on; to delete it, run: heroctl db destroy shop-db --project app --yes`,
			retry:      "heroctl db destroy shop-db --project app --yes",
			success:    "Database shop-db deleted.\n",
			changes: []string{"DELETE " + p + "/deployments/shop-db", "DELETE " + p + "/volumes/vol-9",
				"DELETE " + p + "/secrets/SHOP_DB_PASSWORD", "DELETE " + p + "/secrets/SHOP_DB_URL"},
		},
		{
			name: "volumes destroy", root: volumesCmd, force: true,
			args:       []string{"destroy", "data", "--project", "app"},
			prompt:     `Delete volume "data" (2 GB)? What is deleted stays in the trash for 7 days (heroctl trash restore brings it back).`,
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
			prompt:     `Delete project "app" with everything in it? This stops all of its apps and removes them with their volumes, history and secrets. What is deleted stays in the trash for 7 days (heroctl trash restore brings it back).`,
			noTerminal: `deleting project "app" needs confirmation and there is no terminal to ask on; to delete it, run: heroctl projects delete app --yes`,
			retry:      "heroctl projects delete app --yes",
			success:    "Project \"app\" deleted.\n",
			changes:    []string{"DELETE " + p},
		},
		{
			name: "secrets delete", root: secretsCmd,
			args:       []string{"delete", "DB_URL", "--project", "app"},
			prompt:     `Delete secret "DB_URL" in project "app"? What is deleted stays in the trash for 7 days (heroctl trash restore brings it back).`,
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
			name: "images delete", root: imagesCmd,
			args:       []string{"delete", "9a21be8", "--project", "app"},
			prompt:     `Permanently delete image "9a21be8" (12.0 MiB) from project "app"? No rollback to it any more: api, web.`,
			noTerminal: `deleting image "9a21be8" in project "app" needs confirmation and there is no terminal to ask on; to delete it, run: heroctl images delete 9a21be8 --project app --yes`,
			retry:      "heroctl images delete 9a21be8 --project app --yes",
			success:    "Image \"9a21be8\" deleted.\n",
			changes:    []string{"DELETE " + p + "/images/9a21be8"},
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
			prompt:     `Delete sandbox "dev" and everything on its disk? What is deleted stays in the trash for 3 days (heroctl trash restore brings it back).`,
			noTerminal: `delete needs confirmation and there is no terminal to ask on; run again with --yes`,
			retry:      "heroctl sandbox delete dev --project app --yes",
			success:    "Sandbox \"dev\" deleted.\n",
			changes:    []string{"DELETE " + p + "/deployments/dev"},
		},
		{
			name: "sandbox reset", root: sandboxCmd,
			args:       []string{"reset", "dev", "--project", "app"},
			prompt:     `Reset sandbox "dev"? Everything on its disk is replaced by a fresh base image. What is deleted stays in the trash for 3 days (heroctl trash restore brings it back).`,
			noTerminal: `reset needs confirmation and there is no terminal to ask on; run again with --yes`,
			retry:      "heroctl sandbox reset dev --project app --yes",
			success:    "Sandbox \"dev\" reset. Start it with: heroctl sandbox start dev --project app\n",
			changes:    []string{"POST " + p + "/deployments/dev/reset"},
		},
		{
			name: "deployments delete", root: deploymentsCmd,
			args:       []string{"delete", "web", "--project", "app"},
			prompt:     `Delete app "web" in project "app"? This stops it and removes the app with all its deployments. What is deleted stays in the trash for 7 days (heroctl trash restore brings it back). Its volumes are kept and still billed (remove them with heroctl volumes destroy).`,
			noTerminal: `deleting app "web" in project "app" needs confirmation and there is no terminal to ask on; to delete it, run: heroctl deployments delete web --project app --yes`,
			retry:      "heroctl deployments delete web --project app --yes",
			success:    "Deployment web deleted.\n",
			changes:    []string{"DELETE " + p + "/deployments/web"},
		},
	}
}
