package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// DeploymentRevision is one entry of a deployment's history: what a deploy put
// into service.
type DeploymentRevision struct {
	ID       string `json:"id"`
	Image    string `json:"image"`
	CPU      int32  `json:"cpu"`
	MemoryMB int32  `json:"memory_mb"`
	Replicas int32  `json:"replicas"`
	// Current is the API's mark for the live revision, by identity.
	Current   bool   `json:"current"`
	CreatedBy string `json:"created_by"`
	// CreatedByEmail names the person behind CreatedBy; empty for a token of
	// somebody who left, and from an API that does not send it.
	CreatedByEmail string `json:"created_by_email"`
	CreatedAt      string `json:"created_at"`
	// DeploymentID is the deployment row the revision was written for.
	DeploymentID *string `json:"deployment_id,omitempty"`
	// RuntimeCaptured says whether Port and the health check were recorded.
	// Revisions from before that have none of them; they are never guessed.
	RuntimeCaptured bool    `json:"runtime_captured"`
	Port            *int32  `json:"port,omitempty"`
	HealthPath      *string `json:"health_path,omitempty"`
	HealthCheckType *string `json:"health_check_type,omitempty"`
	// HealthCheckPort is nil for "no override" when RuntimeCaptured is set.
	HealthCheckPort *int32 `json:"health_check_port,omitempty"`
}

// DeploymentRevisions is one page of a deployment's history, newest first.
type DeploymentRevisions struct {
	Revisions []DeploymentRevision `json:"revisions"`
	Total     int64                `json:"total"`

	// KnowsLiveRevision is true when the API says which revision is live (or that
	// it cannot tell). An older API does not; Current is then the image
	// comparison it always made, which several revisions can satisfy.
	KnowsLiveRevision bool
	// LiveRevisionID is the revision that is live, nil when unknown.
	LiveRevisionID     *string `json:"live_revision_id"`
	LiveRevisionReason string  `json:"live_revision_reason"`
	// PreviousLiveRevisionID is the newest revision before the live one that
	// served production, nil when the API cannot tell reliably.
	PreviousLiveRevisionID     *string `json:"previous_live_revision_id"`
	PreviousLiveRevisionReason string  `json:"previous_live_revision_reason"`
	ServingDeploymentID        string  `json:"serving_deployment_id"`
}

// UnmarshalJSON notes whether the API reported the live revision at all.
func (r *DeploymentRevisions) UnmarshalJSON(b []byte) error {
	type plain DeploymentRevisions
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	var probe struct {
		Live json.RawMessage `json:"live_revision_id"`
	}
	if err := json.Unmarshal(b, &probe); err != nil {
		return err
	}
	*r = DeploymentRevisions(p)
	r.KnowsLiveRevision = probe.Live != nil
	return nil
}

// RollbackResult is what the server answers to a rollback: the job was
// submitted, which says nothing yet about whether it serves.
type RollbackResult struct {
	// ID is the deployment the rollback went into, the one to wait on.
	ID       string `json:"id"`
	AppName  string `json:"app_name"`
	Image    string `json:"image"`
	Status   string `json:"status"`
	RolledTo string `json:"rolled_to"`
	// RequestedRevisionID and RevisionID are the revision asked for and the new
	// one the rollback created; RevisionID is nil when it could not be recorded.
	// An older API sends neither.
	RequestedRevisionID string  `json:"requested_revision_id"`
	RevisionID          *string `json:"revision_id"`
	// NotRestored lists the settings the old revision did not capture, which kept
	// the deployment's current values; Warning says so in words.
	NotRestored []string `json:"not_restored"`
	Warning     string   `json:"warning"`
	// Applied is the port and health check the redeployed job was given.
	Applied *RolledSettings `json:"applied"`
}

// RolledSettings is the port and health check of a rolled-back deployment.
type RolledSettings struct {
	Port            int32  `json:"port"`
	HealthPath      string `json:"health_path"`
	HealthCheckType string `json:"health_check_type"`
	HealthCheckPort *int32 `json:"health_check_port"`
}

func revisionsPath(projectID, app string) string {
	return "/api/v1/projects/" + projectID + "/deployments/" + url.PathEscape(app) + "/revisions"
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
	return &out, c.do(ctx, http.MethodPost, "/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(app)+"/image",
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
