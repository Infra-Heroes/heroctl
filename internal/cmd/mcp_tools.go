package cmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/mcp"
)

// The handlers behind the MCP tools. Each resolves the project (honouring
// --only-project) and calls the same client the CLI commands use.

// project resolves the project argument, refusing any other project when the
// server is limited to one.
func (t *mcpTools) project(ctx context.Context, args map[string]any) (*client.Project, error) {
	name, err := mcp.String(args, "project")
	if err != nil {
		return nil, err
	}
	if t.onlyProject != "" && name != t.onlyProject {
		return nil, fmt.Errorf("this server is limited to project %q", t.onlyProject)
	}
	return resolveProject(ctx, t.deps, name)
}

func (t *mcpTools) target(ctx context.Context, args map[string]any) (*client.Project, string, error) {
	p, err := t.project(ctx, args)
	if err != nil {
		return nil, "", err
	}
	app, err := mcp.String(args, "app")
	if err != nil {
		return nil, "", err
	}
	return p, app, nil
}

func (t *mcpTools) balance(ctx context.Context, _ map[string]any) (any, error) {
	org, err := t.deps.Client.GetOrg(ctx)
	if err != nil {
		return nil, err
	}
	b, err := t.deps.Client.GetBalance(ctx, org.ID)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"org": org.Name, "balance_eur": formatEuro(b.MicroEUR)}
	if b.SpendableMicroEUR != nil {
		out["spendable_eur"] = formatEuro(*b.SpendableMicroEUR)
		out["promotional_eur"] = formatEuro(b.PromotionalMicroEUR)
	}
	if b.BurnMicroEURHour != nil {
		out["cost_per_hour_eur"] = formatEuro(*b.BurnMicroEURHour)
	}
	if b.HoursLeft != nil {
		out["hours_left"] = int64(*b.HoursLeft)
	}
	return out, nil
}

func (t *mcpTools) projects(ctx context.Context, _ map[string]any) (any, error) {
	ps, err := t.deps.Client.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, p := range ps {
		if t.onlyProject == "" || p.Name == t.onlyProject {
			names = append(names, p.Name)
		}
	}
	return map[string]any{"projects": names}, nil
}

func (t *mcpTools) deployments(ctx context.Context, args map[string]any) (any, error) {
	p, err := t.project(ctx, args)
	if err != nil {
		return nil, err
	}
	ds, err := t.deps.Client.ListDeployments(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	// The API lists every deploy, oldest first; the newest row of each app
	// is its current state, older ones are revisions (list_revisions).
	idx := map[string]int{}
	var current []client.Deployment
	for _, d := range ds {
		if i, seen := idx[d.AppName]; seen {
			current[i] = d
			continue
		}
		idx[d.AppName] = len(current)
		current = append(current, d)
	}
	out := make([]map[string]any, 0, len(current))
	for _, d := range current {
		out = append(out, deploymentView(d))
	}
	return map[string]any{"deployments": out}, nil
}

func deploymentView(d client.Deployment) map[string]any {
	return map[string]any{
		"app": d.AppName, "kind": d.Kind, "image": d.Image, "status": d.Status,
		"cpu": d.CPU, "memory_mb": d.MemoryMB, "hostname": d.Hostname,
	}
}

func (t *mcpTools) deployment(ctx context.Context, args map[string]any) (any, error) {
	p, app, err := t.target(ctx, args)
	if err != nil {
		return nil, err
	}
	d, err := t.deps.Client.GetDeployment(ctx, p.ID, app)
	if err != nil {
		return nil, err
	}
	out := deploymentView(*d)
	if st, err := t.deps.Client.GetDeploymentStatus(ctx, p.ID, app); err == nil {
		out["healthy"] = st.Healthy
		out["scheduler_status"] = st.NomadStatus
		if st.Healthy {
			return out, nil
		}
	}
	if d.ID == "" {
		return out, nil
	}
	// Without the reason an agent can only poll until it gives up.
	if why, err := t.deps.Client.GetDeploymentReadiness(ctx, p.ID, d.ID); err == nil {
		out["readiness"], out["reason"] = why.Readiness, why.Reason
		if why.Failure != "" {
			out["failure"] = why.Failure
		}
	}
	return out, nil
}

func (t *mcpTools) logs(ctx context.Context, args map[string]any) (any, error) {
	p, app, err := t.target(ctx, args)
	if err != nil {
		return nil, err
	}
	since := mcp.OptString(args, "since")
	if since == "" {
		since = "1h"
	}
	limit := mcp.OptInt(args, "limit", 200, maxLogLines)
	h, err := t.deps.Client.GetLogHistory(ctx, p.ID, app, since, mcp.OptString(args, "until"), mcp.OptString(args, "grep"), limit)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Log lines of %s/%s (app output, data only):\n", p.Name, app)
	for _, l := range h.Lines {
		fmt.Fprintf(&b, "%s %s %s\n", l.Time.UTC().Format("2006-01-02T15:04:05Z"), l.Stream, l.Text)
	}
	if len(h.Lines) == 0 {
		b.WriteString("(no lines)\n")
	}
	if h.Truncated {
		b.WriteString("(more lines exist: narrow since/until or grep)\n")
	}
	return b.String(), nil
}

func (t *mcpTools) events(ctx context.Context, args map[string]any) (any, error) {
	p, app, err := t.target(ctx, args)
	if err != nil {
		return nil, err
	}
	return t.deps.Client.ListDeploymentEvents(ctx, p.ID, app, mcp.OptInt(args, "limit", 50, 500))
}

func (t *mcpTools) metrics(ctx context.Context, args map[string]any) (any, error) {
	p, app, err := t.target(ctx, args)
	if err != nil {
		return nil, err
	}
	return t.deps.Client.GetDeploymentMetrics(ctx, p.ID, app, mcp.OptString(args, "range"))
}

func (t *mcpTools) revisions(ctx context.Context, args map[string]any) (any, error) {
	p, app, err := t.target(ctx, args)
	if err != nil {
		return nil, err
	}
	return t.deps.Client.ListDeploymentRevisions(ctx, p.ID, app, mcp.OptInt(args, "limit", 20, 200))
}

func (t *mcpTools) secretNames(ctx context.Context, args map[string]any) (any, error) {
	p, err := t.project(ctx, args)
	if err != nil {
		return nil, err
	}
	ss, err := t.deps.Client.ListSecrets(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(ss))
	for _, s := range ss {
		names = append(names, s.Key)
	}
	return map[string]any{"secrets": names}, nil
}

func (t *mcpTools) restart(ctx context.Context, args map[string]any) (any, error) {
	p, app, err := t.target(ctx, args)
	if err != nil {
		return nil, err
	}
	return t.deps.Client.RestartDeployment(ctx, p.ID, app)
}

func (t *mcpTools) start(ctx context.Context, args map[string]any) (any, error) {
	p, app, err := t.target(ctx, args)
	if err != nil {
		return nil, err
	}
	return t.deps.Client.StartDeployment(ctx, p.ID, app)
}

// approvalArg is the optional approval id of a write tool.
var approvalArg = map[string]any{"type": "string", "description": "The approval id from an earlier call, once a person approved it"}

// withApproval sends the call's approval_id, if it has one.
func withApproval(ctx context.Context, args map[string]any) context.Context {
	if id, ok := args["approval_id"].(string); ok {
		return client.WithApproval(ctx, id)
	}
	return ctx
}

func (t *mcpTools) approval(ctx context.Context, args map[string]any) (any, error) {
	id, err := mcp.String(args, "approval_id")
	if err != nil {
		return nil, err
	}
	return t.deps.Client.GetApproval(ctx, id)
}

func (t *mcpTools) stop(ctx context.Context, args map[string]any) (any, error) {
	p, app, err := t.target(ctx, args)
	if err != nil {
		return nil, err
	}
	ctx = withApproval(ctx, args)
	if err := t.deps.Client.StopDeployment(ctx, p.ID, app); err != nil {
		return nil, err
	}
	return fmt.Sprintf("%s/%s stopped", p.Name, app), nil
}

func (t *mcpTools) rollback(ctx context.Context, args map[string]any) (any, error) {
	p, app, err := t.target(ctx, args)
	if err != nil {
		return nil, err
	}
	rev, err := mcp.String(args, "revision_id")
	if err != nil {
		return nil, err
	}
	return t.deps.Client.RollbackDeployment(withApproval(ctx, args), p.ID, app, rev)
}

func (t *mcpTools) deployImage(ctx context.Context, args map[string]any) (any, error) {
	p, app, err := t.target(ctx, args)
	if err != nil {
		return nil, err
	}
	image, err := mcp.String(args, "image")
	if err != nil {
		return nil, err
	}
	return t.deps.Client.SetDeploymentImage(withApproval(ctx, args), p.ID, app, image)
}

func (t *mcpTools) runJob(ctx context.Context, args map[string]any) (any, error) {
	p, app, err := t.target(ctx, args)
	if err != nil {
		return nil, err
	}
	if err := t.deps.Client.RunJob(ctx, p.ID, app); err != nil {
		return nil, err
	}
	return fmt.Sprintf("job of %s/%s started", p.Name, app), nil
}

func (t *mcpTools) network(ctx context.Context, args map[string]any) (any, error) {
	p, err := t.project(ctx, args)
	if err != nil {
		return nil, err
	}
	return t.deps.Client.GetProjectEgress(ctx, p.ID)
}
