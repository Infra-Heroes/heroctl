package client

import (
	"context"
	"net/http"
	"net/url"
)

// SetSecret creates or updates a secret for a project.
func (c *Client) SetSecret(ctx context.Context, projectID, key, value string) error {
	return c.do(ctx, http.MethodPost, "/api/v1/projects/"+projectID+"/secrets",
		map[string]string{"key": key, "value": value}, nil)
}

// ListSecrets returns all secret keys for a project (values are never returned).
func (c *Client) ListSecrets(ctx context.Context, projectID string) ([]Secret, error) {
	var out []Secret
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+projectID+"/secrets", nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Secret{}
	}
	return out, nil
}

// DeleteSecret deletes a secret into the trash (see RemoveSecret).
func (c *Client) DeleteSecret(ctx context.Context, projectID, key string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/projects/"+projectID+"/secrets/"+key, nil, nil)
}

// RegistryCredentials obtains short-lived docker registry credentials.
func (c *Client) RegistryCredentials(ctx context.Context) (*RegistryCreds, error) {
	var out RegistryCreds
	return &out, c.do(ctx, http.MethodPost, "/api/v1/registry/credentials", nil, &out)
}

// PAT represents a personal access token metadata.
type PAT struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Scope      string  `json:"scope"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt string  `json:"last_used_at,omitempty"`
	ExpiresAt  *string `json:"expires_at"`
	Expired    bool    `json:"expired"`
	ProjectID  *string `json:"project_id"`
	Agent      *string `json:"agent"`
}

// PATCreated represents a newly created PAT, containing the raw token.
type PATCreated struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Scope     string  `json:"scope"`
	Token     string  `json:"token"`
	CreatedAt string  `json:"created_at"`
	ExpiresAt *string `json:"expires_at"`
	ProjectID *string `json:"project_id"`
	Agent     *string `json:"agent"`
}

// PATOptions narrows a new token: an end date in days (0: none) and a
// project it is held to (empty: the whole organisation).
type PATOptions struct {
	ExpiresInDays int
	ProjectID     string
	// Agent makes it an agent token: short-lived, never scope all, named in
	// the audit log and revocable with RevokeAgentTokens.
	Agent string
}

// CreatePAT creates a new Personal Access Token.
func (c *Client) CreatePAT(ctx context.Context, name, scope string, opts ...PATOptions) (*PATCreated, error) {
	body := map[string]any{"name": name, "scope": scope}
	if len(opts) > 0 {
		if opts[0].ExpiresInDays > 0 {
			body["expires_in_days"] = opts[0].ExpiresInDays
		}
		if opts[0].ProjectID != "" {
			body["project_id"] = opts[0].ProjectID
		}
		if opts[0].Agent != "" {
			body["agent"] = opts[0].Agent
		}
	}
	var out PATCreated
	return &out, c.do(ctx, http.MethodPost, "/api/v1/tokens", body, &out)
}

// RevokeAgentTokens deletes every token the caller handed to one agent and
// returns how many there were.
func (c *Client) RevokeAgentTokens(ctx context.Context, agent string) (int, error) {
	var out struct {
		Revoked int `json:"revoked"`
	}
	err := c.do(ctx, http.MethodDelete, "/api/v1/tokens/agents/"+url.PathEscape(agent), nil, &out)
	return out.Revoked, err
}

// TransferOwnership hands the organisation to another member; the caller,
// its owner, stays on as an admin.
func (c *Client) TransferOwnership(ctx context.Context, principalID string) error {
	return c.do(ctx, http.MethodPost, "/api/v1/orgs/me/owner",
		map[string]string{"principal_id": principalID}, nil)
}

// ── Teams ─────────────────────────────────────────────────────────────────────

// TeamMember is someone in a team.
type TeamMember struct {
	PrincipalID string `json:"principal_id"`
	Email       string `json:"email"`
}

// TeamProject is a project a team may reach, and how.
type TeamProject struct {
	ProjectID   string `json:"project_id"`
	ProjectName string `json:"project_name"`
	Role        string `json:"role"`
}

// Team is a group of members sharing project access.
type Team struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Members  []TeamMember  `json:"members"`
	Projects []TeamProject `json:"projects"`
}

// ListTeams returns every team of the organisation.
func (c *Client) ListTeams(ctx context.Context) ([]Team, error) {
	var out struct {
		Teams []Team `json:"teams"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/teams", nil, &out); err != nil {
		return nil, err
	}
	return out.Teams, nil
}

// CreateTeam makes a team.
func (c *Client) CreateTeam(ctx context.Context, name string) (*Team, error) {
	var out Team
	return &out, c.do(ctx, http.MethodPost, "/api/v1/teams", map[string]string{"name": name}, &out)
}

// DeleteTeam deletes a team and the project access it gave.
func (c *Client) DeleteTeam(ctx context.Context, teamID string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/teams/"+url.PathEscape(teamID), nil, nil)
}

// SetTeamMember puts someone into a team (in) or takes them out.
func (c *Client) SetTeamMember(ctx context.Context, teamID, principalID string, in bool) error {
	method := http.MethodPut
	if !in {
		method = http.MethodDelete
	}
	return c.do(ctx, method, "/api/v1/teams/"+url.PathEscape(teamID)+"/members/"+url.PathEscape(principalID), nil, nil)
}

// SetTeamProject gives a team a role on a project, or (role "") takes it away.
func (c *Client) SetTeamProject(ctx context.Context, teamID, projectID, role string) error {
	path := "/api/v1/projects/" + url.PathEscape(projectID) + "/teams/" + url.PathEscape(teamID)
	if role == "" {
		return c.do(ctx, http.MethodDelete, path, nil, nil)
	}
	return c.do(ctx, http.MethodPut, path, map[string]string{"role": role}, nil)
}

// ListPATs returns all Personal Access Tokens for the user.
func (c *Client) ListPATs(ctx context.Context) ([]PAT, error) {
	var out []PAT
	if err := c.do(ctx, http.MethodGet, "/api/v1/tokens", nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []PAT{}
	}
	return out, nil
}

// DeletePAT deletes/revokes a Personal Access Token by ID.
func (c *Client) DeletePAT(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/tokens/"+id, nil, nil)
}
