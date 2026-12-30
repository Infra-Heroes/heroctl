package cmd

import (
	"cmp"
	"context"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// What list_deployments and get_deployment say: the version that serves, and a
// newer one that has not taken over. The hosted MCP server of hero-api answers
// with the same fields (internal/handler/mcp_deployments.go there).

// deploymentView is what every tool says about a deployment, also right after
// it was created.
func deploymentView(d client.Deployment) map[string]any {
	kind := cmp.Or(d.Kind, "app") // the answer to a new deployment leaves it out
	out := map[string]any{
		"app": d.AppName, "kind": kind, "image": d.Image, "status": d.Status,
		"cpu": d.CPU, "memory_mb": d.MemoryMB, "hostname": d.Hostname,
	}
	if d.ID != "" {
		out["deployment_id"] = d.ID
	}
	if d.Hostname != "" && d.ServiceScope != "internal" && kind != "sandbox" {
		out["url"] = "https://" + d.Hostname
	}
	if d.Replicas > 0 {
		out["replicas"] = d.Replicas
	}
	return out
}

// appView is deploymentView of the row that stands for an app, with what else
// the app has.
func appView(a client.AppSummary) map[string]any {
	out := deploymentView(a.Deployment)
	out["serving"] = a.IsServing
	if a.LatestAttempt != nil {
		out["latest_attempt"] = attemptView(*a.LatestAttempt)
	}
	if a.Staged != nil {
		out["staged"] = attemptView(*a.Staged)
	}
	return out
}

// attemptView is a version of an app that does not serve.
func attemptView(a client.DeploymentAttempt) map[string]any {
	out := map[string]any{"deployment_id": a.ID, "image": a.Image, "status": a.Status, "created_at": a.CreatedAt}
	if a.Status == "running" || a.Status == "pending" {
		// Stored as running from its submission on; it does not serve yet.
		out["status"] = "rolling out"
	}
	if a.NextURL != "" {
		out["next_url"] = a.NextURL
	}
	return out
}

func (t *mcpTools) deployments(ctx context.Context, args map[string]any) (any, error) {
	p, err := t.project(ctx, args)
	if err != nil {
		return nil, err
	}
	apps, err := t.deps.Client.ListApps(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(apps))
	for _, a := range apps {
		out = append(out, appView(a))
	}
	return map[string]any{"deployments": out}, nil
}

func (t *mcpTools) deployment(ctx context.Context, args map[string]any) (any, error) {
	p, app, err := t.target(ctx, args)
	if err != nil {
		return nil, err
	}
	a, err := t.app(ctx, p.ID, app)
	if err != nil {
		return nil, err
	}
	out := appView(*a)
	if st, err := t.deps.Client.GetDeploymentStatus(ctx, p.ID, app); err == nil {
		out["healthy"] = st.Healthy
		out["scheduler_status"] = st.NomadStatus
	}
	// Without the reason an agent can only poll until it gives up. Asked also
	// when the app is healthy: its last change may have failed all the same.
	if r := t.readiness(ctx, p.ID, a.ID); r != nil {
		if r.Healthy {
			// The job's own health is about the version rolling out beside this one.
			out["healthy"] = true
		}
		addReason(out, r)
	}
	if a.LatestAttempt != nil {
		attempt := attemptView(*a.LatestAttempt)
		if r := t.readiness(ctx, p.ID, a.LatestAttempt.ID); r != nil {
			addReason(attempt, r)
		}
		out["latest_attempt"] = attempt
	}
	return out, nil
}

// app is the project's row for one app, the same one list_deployments shows.
func (t *mcpTools) app(ctx context.Context, projectID, name string) (*client.AppSummary, error) {
	apps, err := t.deps.Client.ListApps(ctx, projectID)
	if err != nil {
		return nil, err
	}
	for i := range apps {
		if apps[i].AppName == name {
			return &apps[i], nil
		}
	}
	// Not in the project: the API's own answer says so.
	d, err := t.deps.Client.GetDeploymentDetail(ctx, projectID, name)
	if err != nil {
		return nil, err
	}
	subject, label := subjectOf(d)
	a := &client.AppSummary{Deployment: subject, IsServing: label == "serving", Staged: d.Staged}
	if a.IsServing {
		a.LatestAttempt = d.LatestAttempt
	}
	return a, nil
}

// readiness is nil when the platform cannot tell.
func (t *mcpTools) readiness(ctx context.Context, projectID, id string) *client.DeploymentReadiness {
	if id == "" {
		return nil
	}
	r, err := t.deps.Client.GetDeploymentReadiness(ctx, projectID, id)
	if err != nil {
		return nil
	}
	return r
}

// addReason adds why a deployment is not ready; a ready one needs none.
func addReason(out map[string]any, r *client.DeploymentReadiness) {
	if r.Ready {
		return
	}
	out["readiness"], out["reason"] = r.Readiness, r.Reason
	if r.Failure != "" {
		out["failure"] = r.Failure
	}
}
