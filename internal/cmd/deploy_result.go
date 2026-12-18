package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/toml"
)

// deployResult is the JSON result of `heroctl deploy`: the common wait fields and
// what was deployed.
type deployResult struct {
	waitFields
	// Image is the full image reference that was deployed.
	Image string `json:"image"`
	// URL is https://<hostname>; null when the app has no hostname (a private app).
	URL       *string `json:"url"`
	Submitted bool    `json:"submitted"`
	Staged    bool    `json:"staged"`
	// NextURL is where a staged version answers (--stage only).
	NextURL *string `json:"next_url"`
	Worker  bool    `json:"worker"`
}

func newDeployResult(t waitTarget, deployment *client.DeploymentCreated, heroCfg *toml.HeroConfig, image string, o deployOptions,
	outcome string, end waitEnd, err error) deployResult {
	fields := newWaitFields(t, deployment.Status, outcome, end, err)
	if fields.Outcome == outcomeReady {
		// Also when only the fallback status of an older API said so.
		fields.Ready = true
	}
	res := deployResult{
		waitFields: fields,
		Image:      image,
		Submitted:  true,
		Staged:     o.stage,
		NextURL:    strOrNil(deployment.NextURL),
		Worker:     heroCfg.Deploy.Worker,
	}
	if deployment.Hostname != "" {
		url := "https://" + deployment.Hostname
		res.URL = &url
	}
	return res
}

// waitHealthy prints the deployment's ID and waits until that deployment is
// ready, then goes on with the app's jobs.
//
// The ID is the handle on this deployment: with it the wait can be taken up again
// from another shell (heroctl deployments wait) without submitting anything, and
// it names this attempt even if the app is deployed again in the meantime.
//
// With --json it writes the result once the command is over, with an "error" field
// when it failed: from the submission on there is always a result to report.
func waitHealthy(cmd *cobra.Command, deps *Deps, project *client.Project, heroCfg *toml.HeroConfig, deployment *client.DeploymentCreated, image string, o deployOptions) error {
	ctx := cmd.Context()
	out := progressOut(cmd)
	target := waitTarget{
		ID: deployment.ID, ProjectID: project.ID, Project: o.projectName,
		App: heroCfg.App.Name, Worker: heroCfg.Deploy.Worker,
	}
	if !heroCfg.Deploy.Worker && heroCfg.Deploy.HealthCheckType != "tcp" && heroCfg.Deploy.HealthCheckType != "none" {
		target.Hint = fmt.Sprintf("Usually the app listens on another port than %d ([deploy] port) or does not answer %s with a 2xx ([deploy] health_path)",
			heroCfg.Deploy.Port, heroCfg.Deploy.HealthPath)
	}
	// finish writes the result in JSON mode and passes the error on.
	finish := func(end waitEnd, err error) error {
		if jsonMode(cmd) {
			if werr := writeJSON(cmd, newDeployResult(target, deployment, heroCfg, image, o, "", end, err)); werr != nil && err == nil {
				return werr
			}
		}
		return err
	}

	if deployment.ID == "" {
		return finish(waitEnd{}, fmt.Errorf("deployment %q was submitted, but the API returned no deployment ID to wait for; look at it with: heroctl deployments get %s --project %s",
			heroCfg.App.Name, heroCfg.App.Name, o.projectName))
	}
	if jsonMode(cmd) {
		// As soon as the ID is known, so that a caller that is cut off still has it.
		_, _ = fmt.Fprintf(out, "Deployment ID: %s. Resume the wait with: %s\n", deployment.ID, target.resumeCommand())
	}
	if heroCfg.Deploy.Worker {
		_, _ = fmt.Fprintf(out, "Worker %q submitted (deployment ID: %s). Waiting for it to start.\n", heroCfg.App.Name, deployment.ID)
	} else {
		_, _ = fmt.Fprintf(out, "Deployment %q submitted (deployment ID: %s). Waiting for the VM to start and the app to become healthy.\n", heroCfg.App.Name, deployment.ID)
	}

	// Ctrl-C ends the wait, not the deployment: it is on the platform now.
	// Only from here on, so the build and the push stop the way they always did.
	waitCtx, stopWaiting := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stopWaiting()

	end, err := waitForReady(waitCtx, deps, out, target, o.timeout)
	if errors.Is(err, errNoStatusRoute) {
		// A hero-api from before the status by ID. Here the app name is known and
		// the deployment was just submitted, so the app-name status can stand in.
		_, _ = fmt.Fprintln(out, "This hero-api cannot report a deployment by ID yet; waiting on the app's status instead.")
		var outcome string
		outcome, err = waitByAppName(waitCtx, out, deps, target, deployment.ID, o.timeout)
		end = waitEnd{Outcome: outcome}
	}
	if err != nil {
		return finish(end, err)
	}
	if deployment.Hostname != "" {
		_, _ = fmt.Fprintf(out, "URL: https://%s\n", deployment.Hostname)
	}
	return finish(end, deployJobs(ctx, out, deps, project, heroCfg, image))
}

// waitByAppName is the wait for a hero-api that cannot answer by deployment ID: it
// polls the status of the app and reads it with RolloutOutcome, which tells the
// new version from the previous one the platform may have gone back to. Besides the
// error it reports how the wait ended (an outcome constant).
func waitByAppName(ctx context.Context, out io.Writer, deps *Deps, t waitTarget, deploymentID string, timeout time.Duration) (string, error) {
	// The resume command needs the route this server lacks, so say so next to it.
	noResume := func(err error) error {
		return fmt.Errorf("%w. (Resuming with heroctl deployments wait needs a hero-api that reports a deployment by ID.)", err)
	}
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var lastErr error
	for {
		status, err := deps.Client.GetDeploymentStatus(wctx, t.ProjectID, t.App)
		switch {
		case err != nil:
			// Transient error, keep trying.
			lastErr = err
		case status.NomadStatus == "dead":
			return outcomeNotReady, fmt.Errorf("deployment failed: app crashed on startup; check logs with: %s", t.logsCommand())
		default:
			switch status.RolloutOutcome(deploymentID) {
			case "ready":
				_, _ = fmt.Fprintln(out, "ready")
				return outcomeReady, nil
			case "reverted":
				return outcomeNotReady, fmt.Errorf("deployment %s failed: the new version never became healthy, so the platform went back to the previous one, which still serves. "+
					"Look at the new version's output with: %s, and its history with: heroctl deployments events %s --project %s",
					deploymentID, t.logsCommand(), t.App, t.Project)
			}
		}
		select {
		case <-wctx.Done():
			return stoppedOutcome(ctx), noResume(t.stopped(ctx, timeout, nil, lastErr))
		case <-time.After(waitPollInterval):
		}
	}
}
