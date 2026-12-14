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

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// What a rollback shows before it is sent and after it was accepted.

// printRollbackTarget names what is about to be put back, so that the question
// "redeploy it?" is about something visible: the revision, what it runs, and what
// is live now.
func printRollbackTarget(w io.Writer, app string, rev *client.DeploymentRevision, history *client.DeploymentRevisions) {
	_, _ = fmt.Fprintf(w, "Roll %q back to revision %s\n", app, rev.ID)
	_, _ = fmt.Fprintf(w, "  Image:       %s\n", rev.Image)
	_, _ = fmt.Fprintf(w, "  Resources:   %d CPU, %d MB, %d replica(s)\n", rev.CPU, rev.MemoryMB, rev.Replicas)
	if rev.RuntimeCaptured && rev.Port != nil {
		_, _ = fmt.Fprintf(w, "  Port/check:  %s\n", runtimeText(*rev))
	} else {
		_, _ = fmt.Fprintln(w, "  Port/check:  not captured by this revision; the deployment keeps its current port and health check")
	}
	switch {
	case !history.KnowsLiveRevision:
	case history.LiveRevisionID == nil:
		_, _ = fmt.Fprintf(w, "  Live now:    unavailable (%s)\n", orDefault(history.LiveRevisionReason, "the platform cannot identify it"))
	case *history.LiveRevisionID == rev.ID:
		_, _ = fmt.Fprintln(w, "  Live now:    this revision is already the live one; it is redeployed as it is")
	default:
		_, _ = fmt.Fprintf(w, "  Live now:    %s\n", *history.LiveRevisionID)
	}
}

// requestedRevision is the revision the rollback was asked for: the API's word
// for it, else the one it says it rolled to, else the one that was picked.
func requestedRevision(res *client.RollbackResult, rev *client.DeploymentRevision) string {
	if res.RequestedRevisionID != "" {
		return res.RequestedRevisionID
	}
	return orDefault(res.RolledTo, rev.ID)
}

// printRollbackSubmitted reports what the platform accepted. It says "submitted"
// and nothing stronger: the new version has to start and pass its health check
// before it serves, and this is printed before the wait that finds that out.
func printRollbackSubmitted(w io.Writer, res *client.RollbackResult, rev *client.DeploymentRevision, app, project string) {
	requested := requestedRevision(res, rev)
	_, _ = fmt.Fprintf(w, "Rollback of %q submitted: the platform accepted it, it is not ready yet.\n", app)
	_, _ = fmt.Fprintf(w, "  Requested revision: %s\n", requested)
	switch {
	case res.RevisionID != nil:
		_, _ = fmt.Fprintf(w, "  New revision:       %s (created by this rollback; it becomes the live one)\n", *res.RevisionID)
	case res.RequestedRevisionID != "":
		_, _ = fmt.Fprintln(w, "  New revision:       not recorded (the history could not be written; the rollback itself was submitted)")
	default:
		_, _ = fmt.Fprintln(w, "  New revision:       not reported by this platform version; see: heroctl deployments revisions "+app+" --project "+project)
	}
	if res.ID != "" {
		_, _ = fmt.Fprintf(w, "  Deployment:         %s\n", res.ID)
	}
	if a := res.Applied; a != nil {
		_, _ = fmt.Fprintf(w, "  Port/check:         %s\n", checkText(a.Port, &a.HealthCheckType, &a.HealthPath, a.HealthCheckPort))
	}
	if res.Warning != "" {
		_, _ = fmt.Fprintf(w, "Warning: %s\n", res.Warning)
	} else if len(res.NotRestored) > 0 {
		_, _ = fmt.Fprintf(w, "Warning: the revision did not capture %v; the deployment keeps its current values for them.\n", res.NotRestored)
	}
	if res.ID == "" {
		_, _ = fmt.Fprintf(w, "Check it:             heroctl deployments get %s --project %s\n", app, project)
	}
}

// waitForRollback is the wait of `heroctl deploy`, for the deployment the
// rollback went into: by its ID, with the same output, timeout and errors, so a
// timeout or Ctrl-C names the command that resumes it. The deployment ID is the
// serving deployment's, which a rollback keeps, so a readiness that is read
// before the rollout of the rolled-back version exists is the platform's job to
// get right (it reports "starting" until then).
//
// The outcome of the returned end is outcomeSubmitted when there was nothing to
// wait on or no way to ask.
func waitForRollback(ctx context.Context, deps *Deps, out io.Writer, res *client.RollbackResult, rev *client.DeploymentRevision,
	target waitTarget, timeout time.Duration) (waitEnd, error) {
	if res.ID == "" {
		// An API from before the rollback answered with the deployment: there is
		// nothing to wait on by ID, and the app-name status would answer for
		// whatever the app runs.
		_, _ = fmt.Fprintln(out, "This platform version did not name the deployment, so there is nothing to wait for by ID.")
		return waitEnd{Outcome: outcomeSubmitted}, nil
	}
	// Ctrl-C ends the wait, not the rollback: it is on the platform now.
	waitCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	_, _ = fmt.Fprintf(out, "Waiting for deployment %s to become ready (up to %s).\n", res.ID, timeout)
	end, err := waitForReady(waitCtx, deps, out, target, timeout)
	if errors.Is(err, errNoStatusRoute) {
		_, _ = fmt.Fprintf(out, "This hero-api cannot report a deployment by ID, so readiness is not checked. Look at it with: heroctl deployments get %s --project %s\n", target.App, target.Project)
		return waitEnd{Outcome: outcomeSubmitted}, nil
	}
	if err != nil {
		return end, err
	}
	live := "the new revision"
	if res.RevisionID != nil {
		live = "revision " + *res.RevisionID
	}
	_, _ = fmt.Fprintf(out, "Rollback complete: deployment %s is ready and serves %s (%s).\n", res.ID, live, shortImage(orDefault(res.Image, rev.Image)))
	return end, nil
}

// rollbackResult is the JSON result of `heroctl deployments rollback`: the common
// wait fields and what the platform accepted.
type rollbackResult struct {
	waitFields
	// RequestedRevisionID is the revision that was asked for.
	RequestedRevisionID string `json:"requested_revision_id"`
	// RevisionID is the new revision the rollback created; null when it was not
	// recorded or the platform does not report it.
	RevisionID *string `json:"revision_id"`
	Image      string  `json:"image"`
	// Applied is the port and health check the redeployed job was given.
	Applied     *rolledSettings `json:"applied"`
	NotRestored []string        `json:"not_restored"`
	Warning     *string         `json:"warning"`
}

type rolledSettings struct {
	Port            int32  `json:"port"`
	HealthPath      string `json:"health_path"`
	HealthCheckType string `json:"health_check_type"`
	HealthCheckPort *int32 `json:"health_check_port"`
}

func newRollbackResult(target waitTarget, res *client.RollbackResult, rev *client.DeploymentRevision, end waitEnd, err error) rollbackResult {
	r := rollbackResult{
		waitFields:          newWaitFields(target, res.Status, "", end, err),
		RequestedRevisionID: requestedRevision(res, rev),
		RevisionID:          res.RevisionID,
		Image:               orDefault(res.Image, rev.Image),
		NotRestored:         res.NotRestored,
		Warning:             strOrNil(res.Warning),
	}
	if r.Outcome == outcomeReady {
		r.Ready = true
	}
	if r.NotRestored == nil {
		r.NotRestored = []string{}
	}
	if a := res.Applied; a != nil {
		r.Applied = &rolledSettings{Port: a.Port, HealthPath: a.HealthPath, HealthCheckType: a.HealthCheckType, HealthCheckPort: a.HealthCheckPort}
	}
	return r
}
