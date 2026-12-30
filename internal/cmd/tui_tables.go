package cmd

import (
	"context"
	"fmt"
	"maps"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/tui"
)

// tuiTables builds the TUI's tables from the API's own data rather than from
// what the commands print, so a change of a command's text output cannot
// break them. The first column of a row is what its actions act on, the
// second the "{row2}" of actions that need two (volume and snapshot).
func tuiTables(c *client.Client) map[string]tui.TableFunc {
	tables := map[string]tui.TableFunc{}
	for _, part := range []map[string]tui.TableFunc{orgTables(c), projectTables(c), appTables(c)} {
		maps.Copy(tables, part)
	}
	return tables
}

// orgTables are the tables of the org's tabs.
func orgTables(c *client.Client) map[string]tui.TableFunc {
	return map[string]tui.TableFunc{
		"Ledger": func(ctx context.Context, _ client.Project, _ string) (tui.Table, error) {
			l, err := c.GetLedger(ctx, 200, 0)
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"DATE", "CHANGE (EUR)", "REASON"}}
			for _, e := range l.Entries {
				t.Rows = append(t.Rows, []string{when(e.CreatedAt), fmt.Sprintf("%+.4f", e.DeltaEUR), e.Reason})
			}
			return t, nil
		},
		"Payments": func(ctx context.Context, _ client.Project, _ string) (tui.Table, error) {
			ps, err := c.ListPayments(ctx)
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"PAYMENT", "DATE", "STATUS", "EUR", "INVOICE"}}
			for _, p := range ps {
				t.Rows = append(t.Rows, []string{p.MollieID, when(p.CreatedAt), p.Status, p.AmountEUR, dash(p.InvoiceNumber)})
			}
			return t, nil
		},
		"Members": func(ctx context.Context, _ client.Project, _ string) (tui.Table, error) {
			ms, err := c.ListOrgMembers(ctx)
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"PRINCIPAL", "EMAIL", "ROLE", "TYPE"}}
			for _, m := range ms {
				t.Rows = append(t.Rows, []string{m.PrincipalID, dash(m.Email), m.Role, m.PrincipalType})
			}
			return t, nil
		},
		"Invites": func(ctx context.Context, _ client.Project, _ string) (tui.Table, error) {
			is, err := c.ListInvitations(ctx)
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"ID", "EMAIL", "ROLE", "EXPIRES"}}
			for _, i := range is {
				t.Rows = append(t.Rows, []string{i.ID, i.Email, i.OrgRole, when(i.ExpiresAt)})
			}
			return t, nil
		},
		"Teams": func(ctx context.Context, _ client.Project, _ string) (tui.Table, error) {
			ts, err := c.ListTeams(ctx)
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"TEAM", "MEMBERS", "PROJECTS"}}
			for _, tm := range ts {
				var ps []string
				for _, p := range tm.Projects {
					ps = append(ps, p.ProjectName+" ("+p.Role+")")
				}
				t.Rows = append(t.Rows, []string{tm.Name, strconv.Itoa(len(tm.Members)), dash(strings.Join(ps, ", "))})
			}
			return t, nil
		},
		"Tokens": func(ctx context.Context, _ client.Project, _ string) (tui.Table, error) {
			ps, err := c.ListPATs(ctx)
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"ID", "NAME", "SCOPE", "AGENT", "EXPIRES", "LAST USED"}}
			for _, p := range ps {
				exp := "never"
				if p.ExpiresAt != nil {
					exp = when(*p.ExpiresAt)
				}
				if p.Expired {
					exp += " (expired)"
				}
				t.Rows = append(t.Rows, []string{p.ID, p.Name, p.Scope, deref(p.Agent), exp, when(p.LastUsedAt)})
			}
			return t, nil
		},
		"Approvals": func(ctx context.Context, _ client.Project, _ string) (tui.Table, error) {
			as, err := c.ListApprovals(ctx, "pending")
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"ID", "AGENT", "ACTION", "REQUEST", "EXPIRES"}}
			if len(as) >= client.ApprovalsMax {
				t.Header[3] = fmt.Sprintf("REQUEST (newest %d, there may be more)", client.ApprovalsMax)
			}
			for _, a := range as {
				t.Rows = append(t.Rows, []string{a.ID, a.Agent, a.Action, a.Method + " " + a.Path, a.ExpiresAt.Local().Format("2006-01-02 15:04")})
			}
			return t, nil
		},
		"Audit": func(ctx context.Context, _ client.Project, _ string) (tui.Table, error) {
			l, err := c.ListAudit(ctx, 200, 0)
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"WHEN", "ACTION", "BY", "TARGET", "DETAIL"}}
			for _, e := range l.Entries {
				by := actorName(e.Actor, e.ActorEmail)
				if e.Agent != "" {
					by += " (agent " + e.Agent + ")"
				}
				t.Rows = append(t.Rows, []string{when(e.CreatedAt), e.Action, by, dash(e.Target), dash(e.Detail)})
			}
			return t, nil
		},
		"Channels": func(ctx context.Context, _ client.Project, _ string) (tui.Table, error) {
			cs, err := c.ListNotificationChannels(ctx)
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"NAME", "KIND", "ENABLED", "LAST SENT", "LAST ERROR"}}
			for _, ch := range cs {
				t.Rows = append(t.Rows, []string{ch.Name, ch.Kind, strconv.FormatBool(ch.Enabled), when(ch.LastSentAt), dash(ch.LastError)})
			}
			return t, nil
		},
	}
}

// projectTables are the tables of a project's tabs.
func projectTables(c *client.Client) map[string]tui.TableFunc {
	return map[string]tui.TableFunc{
		"Sandboxes": func(ctx context.Context, p client.Project, _ string) (tui.Table, error) {
			ds, err := c.ListDeployments(ctx, p.ID)
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"NAME", "STATUS", "CPU", "MEM (MB)", "CREATED"}}
			for _, d := range latestDeployments(ds) {
				if d.Kind == "sandbox" {
					t.Rows = append(t.Rows, []string{d.AppName, d.Status, strconv.Itoa(int(d.CPU)), strconv.Itoa(int(d.MemoryMB)), when(d.CreatedAt)})
				}
			}
			return t, nil
		},
		"Secrets": func(ctx context.Context, p client.Project, _ string) (tui.Table, error) {
			ss, err := c.ListSecrets(ctx, p.ID)
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"KEY", "CREATED"}}
			for _, s := range ss {
				t.Rows = append(t.Rows, []string{s.Key, when(s.CreatedAt)})
			}
			return t, nil
		},
		"Volumes": func(ctx context.Context, p client.Project, _ string) (tui.Table, error) {
			vs, err := c.ListVolumes(ctx, p.ID)
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"NAME", "SIZE (GB)", "STATUS", "MOUNT"}}
			for _, v := range vs {
				t.Rows = append(t.Rows, []string{v.Name, strconv.Itoa(v.SizeGB), v.Status, deref(v.MountPath)})
			}
			return t, nil
		},
		"Snapshots": func(ctx context.Context, p client.Project, _ string) (tui.Table, error) {
			vs, err := c.ListVolumes(ctx, p.ID)
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"VOLUME", "SNAPSHOT", "SIZE"}}
			for _, v := range vs {
				ss, err := c.ListSnapshots(ctx, p.ID, v.ID)
				if err != nil {
					return tui.Table{}, fmt.Errorf("%s: %w", v.Name, err)
				}
				for _, s := range ss {
					t.Rows = append(t.Rows, []string{v.Name, s.Name, humanBytes(float64(s.SizeBytes))})
				}
			}
			return t, nil
		},
		"Domains": func(ctx context.Context, p client.Project, _ string) (tui.Table, error) {
			ds, err := c.ListDeployments(ctx, p.ID)
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"DOMAIN", "APP", "KIND"}}
			for _, r := range projectDomains(ds) {
				t.Rows = append(t.Rows, []string{r.Domain, r.App, r.Kind})
			}
			return t, nil
		},
	}
}

// appTables are the tables of an app's tabs.
func appTables(c *client.Client) map[string]tui.TableFunc {
	return map[string]tui.TableFunc{
		"Revisions": func(ctx context.Context, p client.Project, app string) (tui.Table, error) {
			r, err := c.ListDeploymentRevisions(ctx, p.ID, app, 50)
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"REVISION", "IMAGE", "CPU", "MEM (MB)", "REPLICAS", "WHEN", ""}}
			for _, v := range r.Revisions {
				cur := ""
				if v.Current {
					cur = "current"
				}
				t.Rows = append(t.Rows, []string{shortID(v.ID), shortImage(v.Image), strconv.Itoa(int(v.CPU)), strconv.Itoa(int(v.MemoryMB)), strconv.Itoa(int(v.Replicas)), when(v.CreatedAt), cur})
			}
			return t, nil
		},
		"Env": func(ctx context.Context, p client.Project, app string) (tui.Table, error) {
			d, err := c.GetDeployment(ctx, p.ID, app)
			if err != nil {
				return tui.Table{}, err
			}
			keys := make([]string, 0, len(d.Env))
			for k := range d.Env {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			t := tui.Table{Header: []string{"KEY", "VALUE"}}
			for _, k := range keys {
				t.Rows = append(t.Rows, []string{k, d.Env[k]})
			}
			return t, nil
		},
		"Alerts": func(ctx context.Context, p client.Project, app string) (tui.Table, error) {
			as, err := c.ListDeploymentAlerts(ctx, p.ID, app)
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"ID", "METRIC", "THRESHOLD", "FOR", "STATE", "ENABLED"}}
			for _, a := range as {
				t.Rows = append(t.Rows, []string{a.ID, a.Metric, formatMetric(a.Threshold, a.Unit), (time.Duration(a.ForSeconds) * time.Second).String(), a.State, strconv.FormatBool(a.Enabled)})
			}
			return t, nil
		},
		"Runs": func(ctx context.Context, p client.Project, app string) (tui.Table, error) {
			rs, err := c.ListJobRuns(ctx, p.ID, app, 50)
			if err != nil {
				return tui.Table{}, err
			}
			t := tui.Table{Header: []string{"RUN", "STARTED", "SECONDS", "EXIT"}}
			for _, r := range rs {
				secs, exit := "-", "running"
				if r.Seconds != nil {
					secs = strconv.FormatInt(*r.Seconds, 10)
				}
				if r.ExitCode != nil {
					exit = strconv.Itoa(*r.ExitCode)
				}
				t.Rows = append(t.Rows, []string{r.Run, r.Started.Local().Format("2006-01-02 15:04:05"), secs, exit})
			}
			return t, nil
		},
	}
}

// latestDeployments keeps the newest deployment of each app.
func latestDeployments(ds []client.Deployment) []client.Deployment {
	idx := map[string]int{}
	var out []client.Deployment
	for _, d := range ds {
		i, seen := idx[d.AppName]
		switch {
		case !seen:
			idx[d.AppName] = len(out)
			out = append(out, d)
		case d.CreatedAt > out[i].CreatedAt:
			out[i] = d
		}
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return "-"
	}
	return dash(*s)
}
