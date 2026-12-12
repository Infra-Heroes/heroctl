package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// MaintenanceWindow is one entry of GET /api/v1/maintenance: an announced
// time span during which the platform takes no new deployments.
type MaintenanceWindow struct {
	ID       string    `json:"id"`
	StartsAt time.Time `json:"starts_at"`
	EndsAt   time.Time `json:"ends_at"`
	Message  string    `json:"message"`
	Active   bool      `json:"active"`
}

// FetchMaintenance asks the public maintenance endpoint. It needs no login and
// gives up quickly: the answer is a courtesy shown before a command runs.
func FetchMaintenance(ctx context.Context, serverURL string, timeout time.Duration) ([]MaintenanceWindow, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(serverURL, "/")+"/api/v1/maintenance", nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req) // #nosec G704 -- the configured API address
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("maintenance: HTTP %d", resp.StatusCode)
	}
	var out struct {
		Windows []MaintenanceWindow `json:"windows"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out.Windows, nil
}
