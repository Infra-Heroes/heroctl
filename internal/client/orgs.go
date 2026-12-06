package client

import (
	"context"
	"net/http"
	"net/url"
)

// OrgHeader picks the organisation of a request for a caller who belongs to
// several. hero-api honours it for sign-in tokens only; an access token is
// bound to one organisation.
const OrgHeader = "X-Hero-Org"

// MyOrg is one organisation the caller belongs to.
type MyOrg struct {
	ID        string `json:"id"`
	ZitadelID string `json:"zitadel_id"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	Current   bool   `json:"current"`
}

// SetOrg sends every following request for the organisation with this
// Zitadel id; empty means the token's own.
func (c *Client) SetOrg(zitadelID string) { c.org = zitadelID }

// Org is the organisation set with SetOrg.
func (c *Client) Org() string { return c.org }

// ListMyOrgs lists the organisations the caller belongs to.
func (c *Client) ListMyOrgs(ctx context.Context) ([]MyOrg, error) {
	var out struct {
		Orgs []MyOrg `json:"orgs"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/orgs/mine", nil, &out); err != nil {
		return nil, err
	}
	return out.Orgs, nil
}

// SetExecEnabled turns console and exec access to an app on or off.
func (c *Client) SetExecEnabled(ctx context.Context, projectID, appName string, enabled bool) error {
	path := "/api/v1/projects/" + url.PathEscape(projectID) + "/deployments/" + url.PathEscape(appName) + "/exec"
	return c.do(ctx, http.MethodPatch, path, map[string]bool{"enabled": enabled}, nil)
}
