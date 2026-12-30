package cmd

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// printApps is `deployments list`: one row per app.
func printApps(w io.Writer, apps []client.AppSummary, project string) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "APP\tSTATUS\tSERVING\tREPLICAS\tSCOPE\tHOSTNAME\tIMAGE\tCPU\tMEM(MB)\tPORT\tCREATED\tNOTES")
	hidden := 0
	for _, a := range apps {
		serving := "no"
		if a.IsServing {
			serving = "yes"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\t%d\t%d\t%s\t%s\n",
			a.AppName, a.Status, serving, replicasText(a.Deployment), scopeOf(a.Deployment), a.Hostname, a.Image,
			a.CPU, a.MemoryMB, a.Port, a.CreatedAt, dash(appNotes(a)))
		if a.AttemptCount > 1 {
			hidden += a.AttemptCount - 1
		}
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if hidden > 0 {
		_, _ = fmt.Fprintf(w, "\nOne row per app; %d earlier deployment attempt(s) are not shown. All of them: heroctl deployments list --project %s --history\n", hidden, project)
	}
	return nil
}

// appNotes is the short remark of an app's row: what is not visible from the
// row itself.
func appNotes(a client.AppSummary) string {
	var notes []string
	if !a.IsServing {
		notes = append(notes, "nothing serves; latest attempt shown")
	}
	if n := a.LatestAttempt; n != nil {
		note := fmt.Sprintf("newer attempt %s %s", shortID(n.ID), n.Status)
		if a.IsServing {
			note += ", this one still serves"
		}
		notes = append(notes, note)
	}
	if s := a.Staged; s != nil {
		notes = append(notes, fmt.Sprintf("staged %s waits", shortID(s.ID)))
	}
	return strings.Join(notes, "; ")
}

func deploymentsGetCmd(deps *Deps) *cobra.Command {
	var getProject string
	get := &cobra.Command{
		Use:   "get <app>",
		Short: "Show what serves an app, and what came after it",
		Long: `Shows the deployment that serves production, the revision that is live on it,
and whether it can serve traffic: the VM state and the readiness (starting, ready,
unhealthy, ...) of that deployment, with the configured health check and its latest
failure when the platform has it.

When something differs from what serves, it is shown separately and labelled:

  Newer attempt   a deploy that came after the serving one and has not taken over: it is
                  still rolling out, or it failed and the platform went back; the
                  serving deployment above is still the one answering requests
  Staged version  a version waiting beside production for promote or discard

When nothing serves, the latest attempt is shown instead, as such.

The live revision is the newest revision recorded for the serving deployment. If
the platform has none (the record is missing), it says "unknown" and why; rollback
to a named revision still works.

With --json the result is one object about that deployment:

  app_name, project, deployment_id, status
  serving          true, false (nothing serves; the latest attempt is described) or
                   null (the API does not say)
  live_revision_id, live_revision_reason   null when not known
  vm, readiness, ready, terminal, reason, check, failure
                   what the platform reports for the deployment by its ID; null when
                   it cannot be read, then readiness_error says why and healthy is
                   the app's health flag (or null)
  url, hostname, service_scope, image, cpu, memory_mb, port, replicas, min_replicas,
  max_replicas, health_path, health_check_type, labels ({} when none), created_at
  logs_command     the command that shows the app's output
  latest_attempt   {deployment_id, status, image, created_at, readiness} or null
  staged           {deployment_id, status, image, created_at, next_url} or null

` + jsonFailureHelp + `

  heroctl deployments get my-app --project my-project`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			project, err := resolveProject(cmd.Context(), deps, getProject)
			if err != nil {
				return err
			}
			d, err := deps.Client.GetDeploymentDetail(cmd.Context(), project.ID, args[0])
			if err != nil {
				return fmt.Errorf("get deployment: %w", err)
			}
			v := gatherDeploymentDetail(cmd.Context(), deps, project.ID, getProject, d)
			if jsonMode(cmd) {
				return writeJSON(cmd, newGetResult(v, getProject))
			}
			printDeploymentDetail(cmd.OutOrStdout(), getProject, v)
			return nil
		},
	}
	get.Flags().StringVar(&getProject, "project", "", "Project name (required)")
	_ = get.MarkFlagRequired("project")
	return markJSON(get)
}

// subjectOf is the deployment `get` describes: the one that serves; when nothing
// does, the latest attempt; and for an API that does not say, the newest row, as
// before. The settings come from the serving summary where it has them and from
// the newest row (same app, so same hostname, scope and labels) otherwise.
func subjectOf(d *client.DeploymentDetail) (subject client.Deployment, label string) {
	subject = d.Deployment
	switch {
	case !d.Serving.Present:
		return subject, ""
	case d.Serving.Deployment != nil:
		s := d.Serving.Deployment
		subject.ID, subject.Status, subject.Image = s.ID, s.Status, s.Image
		subject.CPU, subject.MemoryMB, subject.Replicas, subject.Port = s.CPU, s.MemoryMB, s.Replicas, s.Port
		subject.HealthPath, subject.HealthCheckType = s.HealthPath, s.HealthCheckType
		subject.CreatedAt = s.CreatedAt
		return subject, "serving"
	case d.LatestAttempt != nil:
		a := d.LatestAttempt
		subject.ID, subject.Status, subject.Image, subject.CreatedAt = a.ID, a.Status, a.Image, a.CreatedAt
		return subject, "latest attempt"
	}
	return subject, "latest attempt"
}

// deploymentDetailView is what `deployments get` reports, gathered once for the
// text and the JSON output.
type deploymentDetailView struct {
	detail *client.DeploymentDetail
	// subject is the deployment described (subjectOf); label says which one it is.
	subject client.Deployment
	label   string
	// readiness is the readiness of the subject.
	readiness readinessView
	// attemptReadiness is the status of the newer attempt shown next to a serving
	// deployment; nil when there is none or it could not be read.
	attemptReadiness *client.DeploymentReadiness
}

func gatherDeploymentDetail(ctx context.Context, deps *Deps, projectID, projectName string, d *client.DeploymentDetail) deploymentDetailView {
	subject, label := subjectOf(d)
	v := deploymentDetailView{detail: d, subject: subject, label: label}
	v.readiness = readinessOf(ctx, deps, projectID, projectName, &v.subject)
	// A newer attempt only matters next to a serving deployment; without one it
	// is the deployment described.
	if a := d.LatestAttempt; a != nil && label == "serving" {
		if st, err := deps.Client.GetDeploymentReadiness(ctx, projectID, a.ID); err == nil {
			v.attemptReadiness = st
		}
	}
	return v
}

func printDeploymentDetail(out io.Writer, projectName string, v deploymentDetailView) {
	d, subject, label := v.detail, v.subject, v.label
	scope := scopeOf(subject)

	_, _ = fmt.Fprintf(out, "App:       %s\n", subject.AppName)
	switch label {
	case "serving":
		_, _ = fmt.Fprintf(out, "Serving:   yes, deployment %s\n", subject.ID)
		s := d.Serving.Deployment
		if s.LiveRevisionID != nil {
			_, _ = fmt.Fprintf(out, "Revision:  %s (live)\n", *s.LiveRevisionID)
		} else {
			_, _ = fmt.Fprintf(out, "Revision:  unknown (%s)\n", orDefault(s.LiveRevisionReason, "the platform cannot identify it"))
		}
	case "latest attempt":
		_, _ = fmt.Fprintf(out, "Serving:   no, nothing serves this app. Showing its latest attempt, deployment %s\n", subject.ID)
	}
	_, _ = fmt.Fprintf(out, "ID:        %s\n", subject.ID)
	_, _ = fmt.Fprintf(out, "Status:    %s\n", subject.Status)
	printReadiness(out, v.readiness)
	_, _ = fmt.Fprintf(out, "Replicas:  %d (min: %d, max: %d)\n", subject.Replicas, subject.MinReplicas, subject.MaxReplicas)
	_, _ = fmt.Fprintf(out, "Scope:     %s\n", scope)
	_, _ = fmt.Fprintf(out, "Hostname:  %s\n", subject.Hostname)
	_, _ = fmt.Fprintf(out, "Image:     %s\n", subject.Image)
	_, _ = fmt.Fprintf(out, "CPU:       %d\n", subject.CPU)
	_, _ = fmt.Fprintf(out, "Memory MB: %d\n", subject.MemoryMB)
	_, _ = fmt.Fprintf(out, "Port:      %d\n", subject.Port)
	if len(subject.Labels) > 0 {
		var labelPairs []string
		for k, v := range subject.Labels {
			labelPairs = append(labelPairs, fmt.Sprintf("%s=%s", k, v))
		}
		_, _ = fmt.Fprintf(out, "Labels:    %s\n", strings.Join(labelPairs, ", "))
	}
	_, _ = fmt.Fprintf(out, "Created:   %s\n", subject.CreatedAt)

	// A newer attempt only matters next to a serving deployment; without one it
	// is the deployment described above.
	if a := d.LatestAttempt; a != nil && label == "serving" {
		_, _ = fmt.Fprintf(out, "\nNewer attempt (not serving): deployment %s, status %s\n", a.ID, a.Status)
		_, _ = fmt.Fprintf(out, "  Image:     %s\n", a.Image)
		_, _ = fmt.Fprintf(out, "  Created:   %s\n", a.CreatedAt)
		if st := v.attemptReadiness; st != nil {
			line := "  Readiness: " + st.Readiness
			if detail := readinessDetail(st); detail != "" {
				line += " (" + detail + ")"
			}
			_, _ = fmt.Fprintln(out, line)
		}
		_, _ = fmt.Fprintf(out, "  The serving deployment above keeps answering requests; this attempt does not.\n")
	}
	if s := d.Staged; s != nil {
		_, _ = fmt.Fprintf(out, "\nStaged version (waiting beside production, not serving): deployment %s\n", s.ID)
		_, _ = fmt.Fprintf(out, "  Image:     %s\n", s.Image)
		if s.NextURL != "" {
			_, _ = fmt.Fprintf(out, "  Preview:   %s\n", s.NextURL)
		}
		_, _ = fmt.Fprintf(out, "  Decide:    heroctl deployments promote %s --project %s   |   heroctl deployments discard %s --project %s\n",
			subject.AppName, projectName, subject.AppName, projectName)
	}
}
