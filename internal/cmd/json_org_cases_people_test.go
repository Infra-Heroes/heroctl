package cmd

import (
	"testing"
)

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
			keys:    ks("project_id", "name", "deleted", "trash_until"),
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
