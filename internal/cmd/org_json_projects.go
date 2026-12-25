package cmd

import (
	"github.com/Infra-Heroes/heroctl/internal/client"
)

// ── projects, teams ──────────────────────────────────────────────────────────

type projectJSON struct {
	ProjectID string  `json:"project_id"`
	Name      string  `json:"name"`
	CreatedAt *string `json:"created_at"`
}

func newProjectJSON(p client.Project) projectJSON {
	return projectJSON{ProjectID: p.ID, Name: p.Name, CreatedAt: strOrNil(p.CreatedAt)}
}

type projectDeletedJSON struct {
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	Deleted   bool   `json:"deleted"`
	// TrashUntil is until when it can be restored; null when it was final.
	TrashUntil *string `json:"trash_until"`
}

type projectMemberJSON struct {
	PrincipalID   string  `json:"principal_id"`
	PrincipalType string  `json:"principal_type"`
	Role          string  `json:"role"`
	CreatedAt     *string `json:"created_at"`
}

type projectMemberSetJSON struct {
	ProjectID   string `json:"project_id"`
	Project     string `json:"project"`
	PrincipalID string `json:"principal_id"`
	Role        string `json:"role"`
}

type projectMemberRemovedJSON struct {
	ProjectID   string `json:"project_id"`
	Project     string `json:"project"`
	PrincipalID string `json:"principal_id"`
	Removed     bool   `json:"removed"`
}

type teamMemberJSON struct {
	PrincipalID string `json:"principal_id"`
	Email       string `json:"email"`
}

type teamProjectJSON struct {
	ProjectID string `json:"project_id"`
	Project   string `json:"project"`
	Role      string `json:"role"`
}

// teamJSON is one team of teams list.
type teamJSON struct {
	TeamID   string            `json:"team_id"`
	Name     string            `json:"name"`
	Members  []teamMemberJSON  `json:"members"`
	Projects []teamProjectJSON `json:"projects"`
}

func newTeamJSON(t client.Team) teamJSON {
	out := teamJSON{TeamID: t.ID, Name: t.Name, Members: make([]teamMemberJSON, 0, len(t.Members)), Projects: make([]teamProjectJSON, 0, len(t.Projects))}
	for _, m := range t.Members {
		out.Members = append(out.Members, teamMemberJSON{PrincipalID: m.PrincipalID, Email: m.Email})
	}
	for _, p := range t.Projects {
		out.Projects = append(out.Projects, teamProjectJSON{ProjectID: p.ProjectID, Project: p.ProjectName, Role: p.Role})
	}
	return out
}

type teamCreatedJSON struct {
	TeamID string `json:"team_id"`
	Name   string `json:"name"`
}

type teamDeletedJSON struct {
	TeamID  string `json:"team_id"`
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
}

// teamMemberSetJSON is the result of teams add and remove: Member says whether the
// person is in the team now.
type teamMemberSetJSON struct {
	TeamID      string `json:"team_id"`
	Team        string `json:"team"`
	PrincipalID string `json:"principal_id"`
	Email       string `json:"email"`
	Member      bool   `json:"member"`
}

// teamProjectSetJSON is the result of teams grant and revoke: Role is the team's role on
// the project now, null after a revoke.
type teamProjectSetJSON struct {
	TeamID    string  `json:"team_id"`
	Team      string  `json:"team"`
	ProjectID string  `json:"project_id"`
	Project   string  `json:"project"`
	Role      *string `json:"role"`
}

// ── tokens ───────────────────────────────────────────────────────────────────

// tokenCreatedJSON is the result of tokens create. Token is the secret itself, shown
// only now.
type tokenCreatedJSON struct {
	TokenID   string  `json:"token_id"`
	Name      string  `json:"name"`
	Scope     string  `json:"scope"`
	Token     string  `json:"token"`
	CreatedAt *string `json:"created_at"`
	ExpiresAt *string `json:"expires_at"`
	ProjectID *string `json:"project_id"`
	Project   *string `json:"project"`
	Agent     *string `json:"agent"`
}

// tokenJSON is one token of tokens list. ProjectID is null for a token that reaches the
// whole org; Project is null then too, and also for a project that is gone or whose
// name could not be looked up.
type tokenJSON struct {
	TokenID    string  `json:"token_id"`
	Name       string  `json:"name"`
	Scope      string  `json:"scope"`
	Agent      *string `json:"agent"`
	ProjectID  *string `json:"project_id"`
	Project    *string `json:"project"`
	CreatedAt  *string `json:"created_at"`
	LastUsedAt *string `json:"last_used_at"`
	ExpiresAt  *string `json:"expires_at"`
	Expired    bool    `json:"expired"`
}

type tokenDeletedJSON struct {
	TokenID string `json:"token_id"`
	Deleted bool   `json:"deleted"`
}

type agentTokensRevokedJSON struct {
	Agent   string `json:"agent"`
	Revoked int    `json:"revoked"`
}
