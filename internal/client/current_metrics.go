package client

import (
	"context"
	"net/http"
	"sort"
)

// AppUsage is what an app uses right now, next to what it was given. CPUPercent and
// MemoryBytes are summed over its running instances and nil without a measurement.
type AppUsage struct {
	AppName     string   `json:"app_name"`
	CPUPercent  *float64 `json:"cpu_percent"`
	MemoryBytes *float64 `json:"memory_bytes"`
	VCPU        int32    `json:"vcpu"`
	MemoryMB    int32    `json:"memory_mb"`
	// Allocations is how many instances are running.
	Allocations int `json:"allocations"`
}

// ListCurrentUsage reads the current usage of every app of a project, one row per app,
// ordered by name.
//
// The API answers with a row per deployment, so an app that was deployed more than once
// comes several times; the row with running instances is the one that counts.
func (c *Client) ListCurrentUsage(ctx context.Context, projectID string) ([]AppUsage, error) {
	var out struct {
		Deployments []AppUsage `json:"deployments"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+projectID+"/deployments/metrics/current", nil, &out); err != nil {
		return nil, err
	}
	byApp := map[string]AppUsage{}
	for _, u := range out.Deployments {
		if have, ok := byApp[u.AppName]; !ok || u.Allocations >= have.Allocations {
			byApp[u.AppName] = u
		}
	}
	rows := make([]AppUsage, 0, len(byApp))
	for _, u := range byApp {
		rows = append(rows, u)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].AppName < rows[j].AppName })
	return rows, nil
}
