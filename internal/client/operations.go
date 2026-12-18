package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// RequestDay is one UTC day of the HTTP requests that reached an app, by status class.
type RequestDay struct {
	Day         string  `json:"day"`
	Total       float64 `json:"total"`
	Success     float64 `json:"success"`
	ClientError float64 `json:"client_error"`
	ServerError float64 `json:"server_error"`
}

// GetDeploymentRequests returns the requests per day of the last days, oldest first.
func (c *Client) GetDeploymentRequests(ctx context.Context, projectID, app string, days int) ([]RequestDay, error) {
	var out struct {
		Days []RequestDay `json:"days"`
	}
	path := "/api/v1/projects/" + projectID + "/deployments/" + url.PathEscape(app) + "/requests?days=" + strconv.Itoa(days)
	return out.Days, c.do(ctx, http.MethodGet, path, nil, &out)
}

// Autoscale is the CPU target of an app; both nil means the platform's thresholds.
type Autoscale struct {
	TargetCPUPercent *int `json:"target_cpu_percent"`
	ScaleDownPercent *int `json:"scale_down_percent"`
}

// SetAutoscale sets the CPU target of an app without redeploying it; nil goes back to
// the platform's thresholds.
func (c *Client) SetAutoscale(ctx context.Context, projectID, app string, targetCPU *int) (*Autoscale, error) {
	var out Autoscale
	return &out, c.do(ctx, http.MethodPut, "/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(app)+"/autoscale",
		map[string]*int{"target_cpu_percent": targetCPU}, &out)
}
