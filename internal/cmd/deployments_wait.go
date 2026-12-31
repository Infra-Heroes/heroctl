package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// deploymentsWaitCmd resumes the wait of `heroctl deploy`, from any shell, with
// only the deployment ID that deploy printed.
func deploymentsWaitCmd(deps *Deps) *cobra.Command {
	var projectName string
	timeout := defaultWaitTimeout
	cmd := &cobra.Command{
		Use:   "wait <app|deployment-id>",
		Short: "Wait until a deployment is ready (resume the wait of a deploy)",
		Long: `wait polls one deployment, by its app name or the ID heroctl deploy printed, until it is ready,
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
  unhealthy  goes on, except when the image does not exist, may not be read, is
          for other processors or has no shell: then waiting is over at once.
  Every one of these, and a timeout, exits non-zero.

A name stands for the newest deploy of that app, also when it failed and an earlier
one still serves. To wait for one particular deploy, give its ID: a newer deploy does
not take its place.

The ID is looked up in the given project only. One from another project, or one
that does not exist, is reported as not found.

With --json the result is one object, written when the wait ran (ready or not):

  deployment_id, app_name, project, project_id
  status           the deployment's recorded status, last known
  readiness        the platform's word (starting, ready, unhealthy, failed,
                   superseded, stopped, staged, discarded); null if never read
  ready, terminal  booleans from the last status read
  vm, reason, check, failure, superseded_by   as the platform reported them, else null
  outcome          ready (exit 0), not_ready, timeout, interrupted (exit 1);
                   unknown if the platform stopped reporting the deployment
  resume_command   this command again
  error            only on failure

A deployment that is not found, or that may not be read, is an error without a result.

` + jsonFailureHelp + `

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
			id := deploymentIDOf(cmd.Context(), deps, project.ID, args[0])
			return runWait(cmd.Context(), deps, cmd, waitTarget{ID: id, ProjectID: project.ID, Project: projectName}, timeout)
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	cmd.Flags().DurationVar(&timeout, "timeout", defaultWaitTimeout, "How long to wait, e.g. 10m; the deployment continues on the platform after that")
	_ = cmd.MarkFlagRequired("project")
	return markJSON(cmd)
}

// deploymentIDOf turns the name of an app into the ID of its newest deploy. Old staged
// and discarded versions never served and are passed over.
// Whatever is no app of the project is left as it is: the platform then says that
// there is no such deployment, or why it cannot be asked.
func deploymentIDOf(ctx context.Context, deps *Deps, projectID, nameOrID string) string {
	if deploymentID.MatchString(nameOrID) {
		return nameOrID
	}
	all, err := deps.Client.ListDeployments(ctx, projectID)
	if err != nil {
		return nameOrID
	}
	// The platform lists every version of an app, the oldest first.
	for _, d := range latestDeployments(slices.DeleteFunc(all, func(d client.Deployment) bool {
		return d.Status == "staged" || d.Status == "discarded"
	})) {
		if d.AppName == nameOrID {
			return d.ID
		}
	}
	return nameOrID
}

var deploymentID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

func runWait(ctx context.Context, deps *Deps, cmd *cobra.Command, t waitTarget, timeout time.Duration) error {
	// Ctrl-C ends the wait only; the deployment is not ours to stop.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	out := progressOut(cmd)
	_, _ = fmt.Fprintf(out, "Waiting for deployment %s in project %q (up to %s).\n", t.ID, t.Project, timeout)
	end, err := waitForReady(ctx, deps, out, t, timeout)
	if err != nil {
		// A deployment that cannot be found or read has no result to report; the
		// end of a wait that ran has.
		if jsonMode(cmd) && (end.Outcome != "" || end.Last != nil) {
			if werr := writeJSON(cmd, waitResultOf(t, end, err)); werr != nil {
				return werr
			}
		}
		return err
	}
	_, _ = fmt.Fprintf(out, "Deployment %s is ready.\n", t.ID)
	if jsonMode(cmd) {
		return writeJSON(cmd, waitResultOf(t, end, nil))
	}
	return nil
}

// waitResultOf is the JSON result of `deployments wait`: the common wait fields.
func waitResultOf(t waitTarget, end waitEnd, err error) waitFields {
	return newWaitFields(t, "", "", end, err)
}
