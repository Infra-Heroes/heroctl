package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// ApprovalHeader carries an approval id on a request that an organisation
// requires a person to approve for the calling agent.
const ApprovalHeader = "X-Hero-Approval"

// ApprovalRequiredError is hero-api's 428: the agent's request waits for an
// owner or admin. Once approved, the same request is sent again with the id.
type ApprovalRequiredError struct {
	ID        string
	Action    string
	ExpiresAt time.Time
}

func (e *ApprovalRequiredError) Error() string {
	return fmt.Sprintf("a person has to approve this first (approval %s, action %s). "+
		"Ask an owner or admin to approve it in the platform under Organisation, Agents "+
		"(or with 'heroctl approvals approve %s'), then send the same request again with this approval: "+
		"heroctl --approval %s, or the MCP tool's approval_id",
		e.ID, e.Action, e.ID, e.ID)
}

type approvalKey struct{}

// WithApproval sends id as the approval on every request made with ctx.
func WithApproval(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, approvalKey{}, id)
}

// SetApproval sends id as the approval on every request of the client that
// does not name one in its context (the --approval flag).
func (c *Client) SetApproval(id string) { c.approval = id }

func (c *Client) approvalFor(ctx context.Context) string {
	if id, ok := ctx.Value(approvalKey{}).(string); ok && id != "" {
		return id
	}
	return c.approval
}

// Approval is one request of an agent that needs, or needed, a person.
type Approval struct {
	ID          string     `json:"id"`
	Agent       string     `json:"agent"`
	Action      string     `json:"action"`
	Method      string     `json:"method"`
	Path        string     `json:"path"`
	Status      string     `json:"status"`
	RequestedBy string     `json:"requested_by"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	DecidedBy   *string    `json:"decided_by"`
	DecidedAt   *time.Time `json:"decided_at"`
	UsedAt      *time.Time `json:"used_at"`
}

// ApprovalsMax is the most approvals hero-api lists; it has no further pages.
const ApprovalsMax = 100

// ListApprovals returns the organisation's newest ApprovalsMax approvals, newest first;
// status narrows them ("" for all). Owners and admins.
func (c *Client) ListApprovals(ctx context.Context, status string) ([]Approval, error) {
	path := "/api/v1/approvals?limit=" + strconv.Itoa(ApprovalsMax)
	if status != "" {
		path += "&status=" + url.QueryEscape(status)
	}
	var out struct {
		Approvals []Approval `json:"approvals"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Approvals, nil
}

// GetApproval returns one approval: an owner or admin, or the agent that asked.
func (c *Client) GetApproval(ctx context.Context, id string) (*Approval, error) {
	var out Approval
	if err := c.do(ctx, http.MethodGet, "/api/v1/approvals/"+url.PathEscape(id), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DecideApproval approves (approve) or denies (deny) a request.
func (c *Client) DecideApproval(ctx context.Context, id, decision string) (*Approval, error) {
	var out Approval
	if err := c.do(ctx, http.MethodPost, "/api/v1/approvals/"+url.PathEscape(id)+"/"+decision, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetAgentApproval sets whether an agent's risky actions wait for a person.
func (c *Client) SetAgentApproval(ctx context.Context, agent string, require bool) error {
	return c.do(ctx, http.MethodPut, "/api/v1/agent-policies/"+url.PathEscape(agent),
		map[string]bool{"require_approval": require}, nil)
}
