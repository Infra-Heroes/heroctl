package client

import (
	"context"
	"net/http"
)

// EgressRule is one outbound destination: an IP address, a network or a
// hostname, and optionally a protocol ("tcp", "udp", "" for both) and a port
// (0 for every port). Addresses is what a hostname resolved to.
type EgressRule struct {
	Target    string   `json:"target"`
	Proto     string   `json:"proto,omitempty"`
	Port      int      `json:"port,omitempty"`
	Addresses []string `json:"addresses,omitempty"`
	Stale     bool     `json:"stale,omitempty"`
}

// ProjectEgress is a project's list. Mode "allow" lets only the listed
// destinations through, "deny" everything but them, "off" ignores the list.
type ProjectEgress struct {
	Project           string       `json:"project"`
	Mode              string       `json:"mode"`
	Rules             []EgressRule `json:"rules"`
	BlockedByOperator bool         `json:"blocked_by_operator"`
}

// GetProjectEgress reads a project's outbound list.
func (c *Client) GetProjectEgress(ctx context.Context, projectID string) (*ProjectEgress, error) {
	var out ProjectEgress
	return &out, c.do(ctx, http.MethodGet, "/api/v1/projects/"+projectID+"/egress", nil, &out)
}

// SetProjectEgress replaces a project's outbound list.
func (c *Client) SetProjectEgress(ctx context.Context, projectID, mode string, rules []EgressRule) (*ProjectEgress, error) {
	send := make([]map[string]any, 0, len(rules))
	for _, r := range rules {
		m := map[string]any{"target": r.Target}
		if r.Proto != "" {
			m["proto"] = r.Proto
		}
		if r.Port != 0 {
			m["port"] = r.Port
		}
		send = append(send, m)
	}
	var out ProjectEgress
	return &out, c.do(ctx, http.MethodPut, "/api/v1/projects/"+projectID+"/egress",
		map[string]any{"mode": mode, "rules": send}, &out)
}
