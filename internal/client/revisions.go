package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// DeploymentRevision is one entry of a deployment's history: what a deploy put
// into service.
type DeploymentRevision struct {
	ID        string `json:"id"`
	Image     string `json:"image"`
	CPU       int32  `json:"cpu"`
	MemoryMB  int32  `json:"memory_mb"`
	Replicas  int32  `json:"replicas"`
	Current   bool   `json:"current"`
	CreatedBy string `json:"created_by"`
	CreatedAt string `json:"created_at"`
}

// DeploymentRevisions is one page of a deployment's history, newest first.
type DeploymentRevisions struct {
	Revisions []DeploymentRevision `json:"revisions"`
	Total     int64                `json:"total"`
}

// RollbackResult is what the server answers to a rollback.
type RollbackResult struct {
	AppName  string `json:"app_name"`
	Image    string `json:"image"`
	Status   string `json:"status"`
	RolledTo string `json:"rolled_to"`
}

func revisionsPath(projectID, app string) string {
	return "/api/v1/projects/" + projectID + "/deployments/" + app + "/revisions"
}

// ListDeploymentRevisions reads up to limit revisions of a deployment, newest first.
func (c *Client) ListDeploymentRevisions(ctx context.Context, projectID, app string, limit int) (*DeploymentRevisions, error) {
	var out DeploymentRevisions
	path := revisionsPath(projectID, app)
	if limit > 0 {
		path += "?limit=" + strconv.Itoa(limit)
	}
	return &out, c.do(ctx, http.MethodGet, path, nil, &out)
}

// RollbackDeployment puts a revision back into service.
func (c *Client) RollbackDeployment(ctx context.Context, projectID, app, revisionID string) (*RollbackResult, error) {
	var out RollbackResult
	return &out, c.do(ctx, http.MethodPost, revisionsPath(projectID, app)+"/"+revisionID+"/rollback", nil, &out)
}

// ImageChange is what POST .../deployments/{app}/image answers.
type ImageChange struct {
	ID            string `json:"id"`
	AppName       string `json:"app_name"`
	PreviousImage string `json:"previous_image"`
	Image         string `json:"image"`
}

// SetDeploymentImage redeploys the running app with another image and keeps
// everything else (resources, environment, volumes, domains).
func (c *Client) SetDeploymentImage(ctx context.Context, projectID, app, image string) (*ImageChange, error) {
	var out ImageChange
	return &out, c.do(ctx, http.MethodPost, "/api/v1/projects/"+projectID+"/deployments/"+app+"/image",
		map[string]string{"image": image}, &out)
}

// JobRun is one run of a scheduled job.
type JobRun struct {
	Run      string     `json:"run"`
	Started  time.Time  `json:"started"`
	Ended    *time.Time `json:"ended,omitempty"`
	Seconds  *int64     `json:"seconds,omitempty"`
	ExitCode *int       `json:"exit_code,omitempty"`
}

// RunJob starts a run of a scheduled job now, outside its schedule.
func (c *Client) RunJob(ctx context.Context, projectID, app string) error {
	return c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(app)+"/run", nil, nil)
}

// ListJobRuns returns the newest runs of a scheduled job, newest first.
func (c *Client) ListJobRuns(ctx context.Context, projectID, app string, limit int) ([]JobRun, error) {
	var out struct {
		Runs []JobRun `json:"runs"`
	}
	path := fmt.Sprintf("/api/v1/projects/%s/deployments/%s/runs?limit=%d", projectID, url.PathEscape(app), limit)
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Runs, nil
}
