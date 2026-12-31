package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
)

// DeploymentAttempt is the short form of one deployment row, used where an app
// shows more than one: a newer attempt that has not taken over.
type DeploymentAttempt struct {
	ID        string `json:"id"`
	Status    string `json:"status"`
	Image     string `json:"image"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// AppSummary is one app of `deployments list`: the deployment that stands for
// it - the serving one, else its latest attempt - and what else the app has.
type AppSummary struct {
	Deployment
	// IsServing says whether the row serves production (status pending or running).
	IsServing bool `json:"is_serving"`
	// AttemptCount is how many deployment rows the app has; --history lists them.
	AttemptCount int `json:"attempt_count"`
	// LatestAttempt is a newer deploy than the row shown that has not taken over
	// (still rolling out, or failed and reverted). Nil when the row shown is the newest.
	LatestAttempt *DeploymentAttempt `json:"latest_attempt,omitempty"`
}

// ListApps returns one row per app of the project: the serving deployment if
// there is one, otherwise the latest attempt.
//
// An API that predates the per-app view ignores the parameter and answers with
// every deployment row, which ListApps recognises by the missing is_serving flag
// and reduces itself, with the same rule. The result is the same either way.
func (c *Client) ListApps(ctx context.Context, projectID string) ([]AppSummary, error) {
	var raw []json.RawMessage
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+projectID+"/deployments?per_app=true", nil, &raw); err != nil {
		return nil, err
	}
	apps := make([]AppSummary, 0, len(raw))
	viewed := true
	for _, r := range raw {
		var probe struct {
			IsServing *bool `json:"is_serving"`
		}
		var a AppSummary
		if err := json.Unmarshal(r, &probe); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(r, &a); err != nil {
			return nil, err
		}
		viewed = viewed && probe.IsServing != nil
		apps = append(apps, a)
	}
	if viewed {
		return apps, nil
	}
	return groupApps(apps), nil
}

// isAttempt: a deploy that was meant for production. Old rows can still have the
// status staged or discarded, from when a version could wait beside production;
// they never served.
func isAttempt(status string) bool { return status != "staged" && status != "discarded" }

// groupApps is the server's per-app reduction, for rows from an API that cannot
// do it. Rows come oldest first; the result is ordered by app name.
func groupApps(rows []AppSummary) []AppSummary {
	type group struct {
		shown, latest *Deployment
		serving       bool
		n             int
	}
	byApp := map[string]*group{}
	var order []string
	for i := range rows {
		d := &rows[i].Deployment
		g := byApp[d.AppName]
		if g == nil {
			g = &group{}
			byApp[d.AppName] = g
			order = append(order, d.AppName)
		}
		g.n++
		switch {
		case d.Status == "pending" || d.Status == "running":
			g.shown, g.serving, g.latest = d, true, d
		case isAttempt(d.Status):
			g.latest = d
		}
	}
	sort.Strings(order)
	out := make([]AppSummary, 0, len(order))
	for _, name := range order {
		g := byApp[name]
		shown := g.shown
		if !g.serving {
			shown = g.latest
		}
		if shown == nil {
			// Nothing but staged or discarded rows: show the newest row of the app.
			for i := range rows {
				if rows[i].AppName == name {
					shown = &rows[i].Deployment
				}
			}
		}
		a := AppSummary{Deployment: *shown, IsServing: g.serving, AttemptCount: g.n}
		if g.latest != nil && g.latest.ID != shown.ID {
			a.LatestAttempt = attemptOf(g.latest)
		}
		out = append(out, a)
	}
	return out
}

func attemptOf(d *Deployment) *DeploymentAttempt {
	return &DeploymentAttempt{ID: d.ID, Status: d.Status, Image: d.Image, CreatedAt: d.CreatedAt}
}

// ServingDeployment is the deployment that serves production, with the revision
// that is live on it.
type ServingDeployment struct {
	DeploymentAttempt
	CPU             int32  `json:"cpu"`
	MemoryMB        int32  `json:"memory_mb"`
	Replicas        int32  `json:"replicas"`
	Port            int32  `json:"port"`
	HealthPath      string `json:"health_path"`
	HealthCheckType string `json:"health_check_type"`
	// The fields up to ScaleToZero are missing from an older API; ScaleToZero is
	// nil then.
	MinReplicas  int32             `json:"min_replicas"`
	MaxReplicas  int32             `json:"max_replicas"`
	ServiceScope string            `json:"service_scope"`
	Labels       map[string]string `json:"labels"`
	Env          map[string]string `json:"env"`
	ScaleToZero  *bool             `json:"scale_to_zero"`
	// LiveRevisionID is nil when it cannot be told, and LiveRevisionReason says why.
	LiveRevisionID     *string `json:"live_revision_id"`
	LiveRevisionReason string  `json:"live_revision_reason"`
}

// ServingField is the "serving" member of the deployment detail. Present tells
// "nothing serves" (the key is there, null) from an API that does not say.
type ServingField struct {
	Present    bool
	Deployment *ServingDeployment
}

// UnmarshalJSON runs only when the key is present, null included.
func (s *ServingField) UnmarshalJSON(b []byte) error {
	s.Present = true
	if string(b) == "null" {
		return nil
	}
	return json.Unmarshal(b, &s.Deployment)
}

// DeploymentDetail is what `deployments get` reads: the newest row of the app
// (the embedded Deployment, as GetDeployment returns it) and what actually
// serves, which is not always that row.
type DeploymentDetail struct {
	Deployment
	Serving ServingField `json:"serving"`
	// ScaleToZero says whether the app may sleep; nil from an older API.
	ScaleToZero *bool `json:"scale_to_zero,omitempty"`
	// LatestAttempt is the newest real attempt when it is not the serving one.
	LatestAttempt *DeploymentAttempt `json:"latest_attempt,omitempty"`
}

// Running is the app with the settings of the deployment that serves, or of the
// newest one when nothing does. An older API does not say all of them: then mixed is
// true, and replica limits, scope, labels and scale to zero are those of the newest
// deployment, which is another one.
func (d *DeploymentDetail) Running() (app Deployment, scaleToZero *bool, mixed bool) {
	app, scaleToZero = d.Deployment, d.ScaleToZero
	s := d.Serving.Deployment
	if s == nil {
		return app, scaleToZero, false
	}
	app.ID, app.Status, app.Image, app.CreatedAt = s.ID, s.Status, s.Image, s.CreatedAt
	app.CPU, app.MemoryMB, app.Replicas, app.Port = s.CPU, s.MemoryMB, s.Replicas, s.Port
	app.HealthPath, app.HealthCheckType = s.HealthPath, s.HealthCheckType
	if s.ScaleToZero == nil {
		return app, scaleToZero, s.ID != d.ID
	}
	app.MinReplicas, app.MaxReplicas, app.ServiceScope = s.MinReplicas, s.MaxReplicas, s.ServiceScope
	app.Labels, app.Env = s.Labels, s.Env
	return app, s.ScaleToZero, false
}

// GetDeploymentDetail fetches the app, with the serving deployment and what
// came after it. Against an older API only the embedded Deployment is filled in
// and Serving.Present is false.
func (c *Client) GetDeploymentDetail(ctx context.Context, projectID, appName string) (*DeploymentDetail, error) {
	var out DeploymentDetail
	return &out, c.do(ctx, http.MethodGet,
		"/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(appName), nil, &out)
}
