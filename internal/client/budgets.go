package client

import (
	"context"
	"net/http"
	"net/url"
)

// OrgBudget is the monthly budget the organisation set for itself and what it
// spent this month. A limit of 0 is no budget. It warns and stops nothing.
type OrgBudget struct {
	LimitMicroEUR int64 `json:"monthly_budget_micro_eur"`
	SpentMicroEUR int64 `json:"spent_micro_eur"`
	Percent       int   `json:"percent"`
	// NoticeAt are the percentages at which a mail is sent.
	NoticeAt []int `json:"notice_at"`
}

// GetOrgBudget returns the organisation's monthly budget.
func (c *Client) GetOrgBudget(ctx context.Context) (*OrgBudget, error) {
	var out OrgBudget
	return &out, c.do(ctx, http.MethodGet, "/api/v1/orgs/me/budget", nil, &out)
}

// SetOrgBudget sets the organisation's monthly budget; 0 removes it.
func (c *Client) SetOrgBudget(ctx context.Context, eur float64) (*OrgBudget, error) {
	var out OrgBudget
	return &out, c.do(ctx, http.MethodPut, "/api/v1/orgs/me/budget", map[string]float64{"monthly_budget_eur": eur}, &out)
}

// ProjectBudget is a project's monthly limit and what it spent this month (UTC).
// The limit and the percentage are nil without a budget. It warns and stops nothing.
type ProjectBudget struct {
	Project       string `json:"project"`
	Period        string `json:"period"`
	LimitMicroEUR *int64 `json:"monthly_limit_micro_eur"`
	SpentMicroEUR int64  `json:"spent_micro_eur"`
	Percent       *int   `json:"percent"`
	WarnAt        []int  `json:"warn_at"`
}

func projectBudgetPath(projectID string) string {
	return "/api/v1/projects/" + url.PathEscape(projectID) + "/budget"
}

// GetProjectBudget returns a project's monthly budget.
func (c *Client) GetProjectBudget(ctx context.Context, projectID string) (*ProjectBudget, error) {
	var out ProjectBudget
	return &out, c.do(ctx, http.MethodGet, projectBudgetPath(projectID), nil, &out)
}

// SetProjectBudget sets a project's monthly limit.
func (c *Client) SetProjectBudget(ctx context.Context, projectID string, eur float64) (*ProjectBudget, error) {
	var out ProjectBudget
	return &out, c.do(ctx, http.MethodPut, projectBudgetPath(projectID), map[string]float64{"monthly_limit_eur": eur}, &out)
}

// DeleteProjectBudget removes a project's monthly limit.
func (c *Client) DeleteProjectBudget(ctx context.Context, projectID string) error {
	return c.do(ctx, http.MethodDelete, projectBudgetPath(projectID), nil, nil)
}
