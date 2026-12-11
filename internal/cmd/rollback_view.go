package cmd

import (
	"fmt"
	"io"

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

// printRollbackSubmitted reports what the platform accepted. It says "submitted"
// and nothing stronger: the new version has to start and pass its health check
// before it serves, and this command does not know that. The wait command is the
// way to find out, and is given exactly.
func printRollbackSubmitted(w io.Writer, res *client.RollbackResult, rev *client.DeploymentRevision, app, project string) {
	requested := res.RequestedRevisionID
	if requested == "" {
		requested = orDefault(res.RolledTo, rev.ID)
	}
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
	if res.ID != "" {
		_, _ = fmt.Fprintf(w, "Wait until it serves: heroctl deployments wait %s --project %s\n", res.ID, project)
	}
	_, _ = fmt.Fprintf(w, "Check it:             heroctl deployments get %s --project %s\n", app, project)
}
