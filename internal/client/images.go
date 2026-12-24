package client

import (
	"context"
	"net/http"
	"net/url"
)

// Image is one image pushed for a project.
type Image struct {
	Tag       string  `json:"tag"`
	Digest    string  `json:"digest"`
	SizeBytes int64   `json:"size_bytes"`
	CreatedAt *string `json:"created_at"`
	// UsedBy are the apps that need it, RollbackFor those that have it in their history.
	UsedBy      []string `json:"used_by"`
	RollbackFor []string `json:"rollback_for"`
}

// ListImages returns the images pushed for a project, newest first.
func (c *Client) ListImages(ctx context.Context, projectID string) ([]Image, error) {
	var out []Image
	err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+projectID+"/images", nil, &out)
	return out, err
}

// DeleteImage deletes one image, named by its tag, from the registry.
func (c *Client) DeleteImage(ctx context.Context, projectID, tag string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/projects/"+projectID+"/images/"+url.PathEscape(tag), nil, nil)
}
