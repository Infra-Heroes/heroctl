package client

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// TrashUntilHeader says on the answer to a delete until when it can be undone.
const TrashUntilHeader = "X-Trash-Until"

// TrashEntry is something deleted that can still be restored.
type TrashEntry struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"`
	Name        string    `json:"name"`
	ProjectID   string    `json:"project_id"`
	ProjectName string    `json:"project_name"`
	SizeGB      int       `json:"size_gb"`
	Contains    []Trashed `json:"contains"`
	DeletedBy   string    `json:"deleted_by"`
	// DeletedByEmail is empty when the person is not known by an address.
	DeletedByEmail string    `json:"deleted_by_email"`
	DeletedAt      time.Time `json:"deleted_at"`
	PurgeAfter     time.Time `json:"purge_after"`
}

// Trashed is a part of an entry: a project's app, a sandbox's disk.
type Trashed struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// Restored is what came back.
type Restored struct {
	Kind      string   `json:"kind"`
	Name      string   `json:"name"`
	ProjectID string   `json:"project_id"`
	Started   bool     `json:"started"`
	Warnings  []string `json:"warnings"`
}

// ListTrash returns what was deleted, newest first; of one project if projectID is set.
func (c *Client) ListTrash(ctx context.Context, projectID string) ([]TrashEntry, error) {
	path := "/api/v1/trash"
	if projectID != "" {
		path += "?project_id=" + url.QueryEscape(projectID)
	}
	out := []TrashEntry{}
	return out, c.do(ctx, http.MethodGet, path, nil, &out)
}

// RestoreTrash undoes a delete. name renames a volume on the way; empty keeps it.
func (c *Client) RestoreTrash(ctx context.Context, id, name string) (*Restored, error) {
	var body any
	if name != "" {
		body = map[string]string{"name": name}
	}
	var out Restored
	return &out, c.do(ctx, http.MethodPost, "/api/v1/trash/"+url.PathEscape(id)+"/restore", body, &out)
}

// PurgeTrash removes an entry for good.
func (c *Client) PurgeTrash(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/trash/"+url.PathEscape(id), nil, nil)
}

// remove deletes what is at path: into the trash, or for good if permanent. It
// returns until when it can be restored, the zero time if it cannot.
func (c *Client) remove(ctx context.Context, method, path string, permanent bool) (time.Time, error) {
	if permanent {
		path += "?permanent=true"
	}
	resp, err := c.request(ctx, method, path, nil)
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	until, err := time.Parse(time.RFC3339, resp.Header.Get(TrashUntilHeader))
	if err != nil {
		return time.Time{}, nil // no header: deleted for good
	}
	return until, nil
}

// RemoveProject deletes a project with everything in it.
func (c *Client) RemoveProject(ctx context.Context, projectID string, permanent bool) (time.Time, error) {
	return c.remove(ctx, http.MethodDelete, "/api/v1/projects/"+projectID, permanent)
}

// RemoveDeployment deletes an app, a database or a sandbox.
func (c *Client) RemoveDeployment(ctx context.Context, projectID, appName string, permanent bool) (time.Time, error) {
	return c.remove(ctx, http.MethodDelete, "/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(appName), permanent)
}

// RemoveVolume deletes a volume by its UUID.
func (c *Client) RemoveVolume(ctx context.Context, projectID, volumeID string, permanent bool) (time.Time, error) {
	return c.remove(ctx, http.MethodDelete, "/api/v1/projects/"+projectID+"/volumes/"+volumeID, permanent)
}

// RemoveSecret deletes a secret by its key.
func (c *Client) RemoveSecret(ctx context.Context, projectID, key string, permanent bool) (time.Time, error) {
	return c.remove(ctx, http.MethodDelete, "/api/v1/projects/"+projectID+"/secrets/"+url.PathEscape(key), permanent)
}

// ResetSandbox gives a stopped sandbox a fresh disk. The old one is what goes.
func (c *Client) ResetSandbox(ctx context.Context, projectID, appName string, permanent bool) (time.Time, error) {
	return c.remove(ctx, http.MethodPost, "/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(appName)+"/reset", permanent)
}
