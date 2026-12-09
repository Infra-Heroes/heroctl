package client

import (
	"context"
	"net/http"
	"net/url"
)

// AgentBudget is what one AI agent of the organisation may spend in a day
// (UTC) and how many VMs it may run, with what it spent today and runs now.
// A nil limit means no limit of that kind.
type AgentBudget struct {
	Agent         string   `json:"agent"`
	DailyLimitEUR *float64 `json:"daily_limit_eur"`
	MaxVMs        *int     `json:"max_vms"`
	SpentTodayEUR float64  `json:"spent_today_eur"`
	RunningVMs    int      `json:"running_vms"`
	UpdatedBy     string   `json:"updated_by"`
	UpdatedAt     string   `json:"updated_at"`
}

// ListAgentBudgets returns every agent budget of the organisation.
func (c *Client) ListAgentBudgets(ctx context.Context) ([]AgentBudget, error) {
	var out struct {
		Budgets []AgentBudget `json:"budgets"`
	}
	err := c.do(ctx, http.MethodGet, "/api/v1/agent-budgets", nil, &out)
	return out.Budgets, err
}

// SetAgentBudget sets an agent's limits; a nil one is no limit of that kind.
func (c *Client) SetAgentBudget(ctx context.Context, agent string, dailyLimitEUR *float64, maxVMs *int) (AgentBudget, error) {
	var out AgentBudget
	body := map[string]any{"daily_limit_eur": dailyLimitEUR, "max_vms": maxVMs}
	err := c.do(ctx, http.MethodPut, "/api/v1/agent-budgets/"+url.PathEscape(agent), body, &out)
	return out, err
}

// DeleteAgentBudget removes an agent's limits.
func (c *Client) DeleteAgentBudget(ctx context.Context, agent string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/agent-budgets/"+url.PathEscape(agent), nil, nil)
}

// AgentKill is what the kill switch did: tokens revoked, VMs stopped.
type AgentKill struct {
	Agent         string `json:"agent"`
	RevokedTokens int    `json:"revoked_tokens"`
	StoppedVMs    int    `json:"stopped_vms"`
	// Blocked is set for an agent that signs in through a connector (the
	// Claude login): it has no token to revoke, so its logins are refused
	// until UnblockAgent.
	Blocked bool `json:"blocked"`
}

// AgentUnblock is the answer to lifting an agent's emergency stop.
type AgentUnblock struct {
	Agent     string `json:"agent"`
	Unblocked bool   `json:"unblocked"`
}

// UnblockAgent lifts the emergency stop of a connector agent. The VMs the
// stop stopped stay stopped.
func (c *Client) UnblockAgent(ctx context.Context, agent string) (AgentUnblock, error) {
	var out AgentUnblock
	err := c.do(ctx, http.MethodPost, "/api/v1/agents/"+url.PathEscape(agent)+"/unblock", nil, &out)
	return out, err
}

// KillAgent revokes every token of the agent in the organisation and stops
// every VM it created.
func (c *Client) KillAgent(ctx context.Context, agent string) (AgentKill, error) {
	var out AgentKill
	err := c.do(ctx, http.MethodPost, "/api/v1/agents/"+url.PathEscape(agent)+"/kill", nil, &out)
	return out, err
}
