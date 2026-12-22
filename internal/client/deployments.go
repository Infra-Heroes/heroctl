package client

import (
	"context"
	"net/http"
	"net/url"
)

// ListProjects returns all projects for the authenticated org.
func (c *Client) ListProjects(ctx context.Context) ([]Project, error) {
	var out []Project
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects", nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Project{}
	}
	return out, nil
}

// CreateProject creates a new project.
func (c *Client) CreateProject(ctx context.Context, name string) (*Project, error) {
	var out Project
	return &out, c.do(ctx, http.MethodPost, "/api/v1/projects", map[string]string{"name": name}, &out)
}

// DeleteProject deletes a project by its UUID.
func (c *Client) DeleteProject(ctx context.Context, projectID string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/projects/"+projectID, nil, nil)
}

// ListDeployments returns all deployments for a project.
func (c *Client) ListDeployments(ctx context.Context, projectID string) ([]Deployment, error) {
	var out []Deployment
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+projectID+"/deployments", nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Deployment{}
	}
	return out, nil
}

// GetDeployment fetches the most recent deployment for the named app within a project.
func (c *Client) GetDeployment(ctx context.Context, projectID, appName string) (*Deployment, error) {
	var out Deployment
	return &out, c.do(ctx, http.MethodGet,
		"/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(appName),
		nil, &out)
}

// GetDeploymentStatus returns the live status for the active deployment of an app.
func (c *Client) GetDeploymentStatus(ctx context.Context, projectID, appName string) (*DeploymentStatus, error) {
	var out DeploymentStatus
	if err := c.do(ctx, http.MethodGet,
		"/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(appName)+"/status",
		nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetDeploymentReadiness returns whether one deployment, named by its ID, can
// serve traffic. Unlike GetDeploymentStatus it never answers for a different
// deployment of the same app, and it only reads.
//
// An ID that is not in the project is a *StatusError with code 404 and a message;
// a server that has no such route answers 404 without one.
func (c *Client) GetDeploymentReadiness(ctx context.Context, projectID, deploymentID string) (*DeploymentReadiness, error) {
	var out DeploymentReadiness
	if err := c.do(ctx, http.MethodGet,
		"/api/v1/projects/"+projectID+"/deployment-status/"+url.PathEscape(deploymentID),
		nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateDeployment submits a new deployment.
func (c *Client) CreateDeployment(ctx context.Context, projectID string, req CreateDeploymentRequest) (*DeploymentCreated, error) {
	var out DeploymentCreated
	return &out, c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments",
		req, &out)
}

// CreateSandboxRequest is the body for creating a sandbox. Unset sizes are omitted so
// the server applies its defaults.
type CreateSandboxRequest struct {
	AppName  string            `json:"app_name"`
	CPU      int               `json:"cpu,omitempty"`
	MemoryMB int               `json:"memory_mb,omitempty"`
	DiskGB   int               `json:"disk_gb,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
}

// CreateSandbox creates a deployment of kind sandbox.
func (c *Client) CreateSandbox(ctx context.Context, projectID string, req CreateSandboxRequest) (*DeploymentCreated, error) {
	var out DeploymentCreated
	return &out, c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments",
		struct {
			Kind string `json:"kind"`
			CreateSandboxRequest
		}{"sandbox", req}, &out)
}

// ResetDeployment re-creates a stopped sandbox's root disk from the current base image.
func (c *Client) ResetDeployment(ctx context.Context, projectID, appName string) error {
	return c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(appName)+"/reset",
		nil, nil)
}

// StopDeployment stops the active deployment for the named app within a project.
func (c *Client) StopDeployment(ctx context.Context, projectID, appName string) error {
	return c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(appName)+"/stop",
		nil, nil)
}

// DeleteDeployment hard-purges a deployment (stops if running, then deletes the DB row).
func (c *Client) DeleteDeployment(ctx context.Context, projectID, appName string) error {
	return c.do(ctx, http.MethodDelete,
		"/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(appName),
		nil, nil)
}

// StartDeployment brings a stopped or failed deployment back online.
func (c *Client) StartDeployment(ctx context.Context, projectID, appName string) (*DeploymentCreated, error) {
	var out DeploymentCreated
	return &out, c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(appName)+"/start",
		nil, &out)
}

// StagedDeployment is a version waiting beside production.
type StagedDeployment struct {
	ID        string `json:"id"`
	Image     string `json:"image"`
	LiveImage string `json:"live_image"`
	NextURL   string `json:"next_url"`
	Since     string `json:"since"`
}

// GetStagedDeployment returns the version waiting beside production.
func (c *Client) GetStagedDeployment(ctx context.Context, projectID, appName string) (*StagedDeployment, error) {
	var out StagedDeployment
	return &out, c.do(ctx, http.MethodGet,
		"/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(appName)+"/staged", nil, &out)
}

// DecideStagedDeployment promotes ("promote") or discards ("discard") it.
func (c *Client) DecideStagedDeployment(ctx context.Context, projectID, appName, decision string) error {
	return c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(appName)+"/"+decision, nil, nil)
}

// RestartDeployment stops a running deployment and immediately re-submits it.
func (c *Client) RestartDeployment(ctx context.Context, projectID, appName string) (*DeploymentCreated, error) {
	var out DeploymentCreated
	return &out, c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(appName)+"/restart",
		nil, &out)
}

// UpdateDeploymentResources updates CPU and memory resource allocations for the named app's deployment.
func (c *Client) UpdateDeploymentResources(ctx context.Context, projectID, appName string, cpu, memoryMB int) (*DeploymentCreated, error) {
	var out DeploymentCreated
	req := map[string]int{
		"cpu":       cpu,
		"memory_mb": memoryMB,
	}
	return &out, c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(appName)+"/resources",
		req, &out)
}
