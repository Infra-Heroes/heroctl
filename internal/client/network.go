package client

import (
	"context"
	"net/http"
)

// ProjectNetwork is the outbound network of a project. Egress is the owner's
// own switch ("open" or "blocked"); EgressEffective is what the gateway does,
// which is "blocked" as well while the operator blocks the project.
type ProjectNetwork struct {
	Project           string `json:"project"`
	Egress            string `json:"egress"`
	EgressEffective   string `json:"egress_effective"`
	BlockedByOperator bool   `json:"blocked_by_operator"`
}

// GetProjectNetwork reads a project's outbound network state.
func (c *Client) GetProjectNetwork(ctx context.Context, projectID string) (*ProjectNetwork, error) {
	var out ProjectNetwork
	return &out, c.do(ctx, http.MethodGet, "/api/v1/projects/"+projectID+"/network", nil, &out)
}

// SetProjectEgress opens or blocks all outbound traffic of a project.
func (c *Client) SetProjectEgress(ctx context.Context, projectID, egress string) (*ProjectNetwork, error) {
	var out ProjectNetwork
	return &out, c.do(ctx, http.MethodPut, "/api/v1/projects/"+projectID+"/network",
		map[string]string{"egress": egress}, &out)
}
