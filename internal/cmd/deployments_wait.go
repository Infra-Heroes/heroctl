package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
)

// deploymentsWaitCmd resumes the wait of `heroctl deploy`, from any shell, with
// only the deployment ID that deploy printed.
func deploymentsWaitCmd(deps *Deps) *cobra.Command {
	var projectName string
	timeout := defaultWaitTimeout
	cmd := &cobra.Command{
		Use:   "wait <deployment-id>",
		Short: "Wait until a deployment is ready (resume the wait of a deploy)",
		Long: `wait polls one deployment, by the ID heroctl deploy printed, until it is ready,
over, or --timeout (default 5m) has run out. It only reads: nothing is submitted,
restarted or changed, so it is safe to run again and again, from another shell or
after the first wait was interrupted.

  ready   the new version passes its health check and receives traffic. For a
          worker: it has started. For a private app: it is healthy inside the
          project. For a scale-to-zero app that went idle: it starts on the next
          request. Exit status 0.
  failed  the rollout failed (and was rolled back if there was an earlier
          version), the app crashed for good, or the submission was refused.
  superseded  a newer deploy of the same app replaced this deployment, so what it
          becomes says nothing about this one; the message names the newer ID.
  stopped, staged, discarded  it will not become ready on its own.
  Every one of these, and a timeout, exits non-zero.

The ID is looked up in the given project only. One from another project, or one
that does not exist, is reported as not found.

  heroctl deployments wait 0196c3e2-7b1f-7d3a-9c1e-2f4a5b6c7d8e --project p --timeout 10m`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := parseWaitTimeout(timeout); err != nil {
				return err
			}
			project, err := resolveProject(cmd.Context(), deps, projectName)
			if err != nil {
				return err
			}
			return runWait(cmd.Context(), deps, cmd, waitTarget{ID: args[0], ProjectID: project.ID, Project: projectName}, timeout)
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	cmd.Flags().DurationVar(&timeout, "timeout", defaultWaitTimeout, "How long to wait, e.g. 10m; the deployment continues on the platform after that")
	_ = cmd.MarkFlagRequired("project")
	return cmd
}

func runWait(ctx context.Context, deps *Deps, cmd *cobra.Command, t waitTarget, timeout time.Duration) error {
	// Ctrl-C ends the wait only; the deployment is not ours to stop.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	out := cmd.OutOrStdout()
	_, _ = fmt.Fprintf(out, "Waiting for deployment %s in project %q (up to %s).\n", t.ID, t.Project, timeout)
	if err := waitForReady(ctx, deps, out, t, timeout); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "Deployment %s is ready.\n", t.ID)
	return nil
}
