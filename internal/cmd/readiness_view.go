package cmd

import (
	"context"
	"fmt"
	"io"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// readinessView is what `deployments get` shows about whether the deployment can
// serve traffic: the machine and the app's readiness, kept apart because a VM
// that runs is not an app that answers.
type readinessView struct {
	VM        string
	Readiness string
	// Detail is shown in parentheses after the readiness.
	Detail string
	// Check is the configured health check, "" if not known.
	Check string
	// Failure is the latest failure of the check; empty is "not known".
	Failure string
	// FailureUnknown: the deployment is not ready and the platform could not say
	// why, which the output states instead of staying silent.
	FailureUnknown bool
	// LogsCommand is the exact command that shows the app's output, "" when ready.
	LogsCommand string

	// What the view was made from, for the JSON output, which reports the
	// platform's own answer and not these words. ByID is the status of the
	// deployment by its ID, nil when that could not be read; Err is why. Flag is
	// the app-name health flag, set only when ByID is nil and the flag was read.
	ByID *client.DeploymentReadiness
	Err  error
	Flag *client.DeploymentStatus
}

// readinessOf asks the platform about the deployment d, by its ID. When the
// platform cannot answer that - an API that predates the by-ID status, or a
// failing request - it falls back to the health flag of the app-name status,
// and when that is missing too it says the information is unavailable. It never
// guesses a readiness.
func readinessOf(ctx context.Context, deps *Deps, projectID, projectName string, d *client.Deployment) readinessView {
	logs := fmt.Sprintf("heroctl logs %s --project %s", d.AppName, projectName)

	var err error
	if d.ID == "" {
		err = fmt.Errorf("the API did not return a deployment ID")
	}
	var st *client.DeploymentReadiness
	if err == nil {
		st, err = deps.Client.GetDeploymentReadiness(ctx, projectID, d.ID)
	}
	if err == nil {
		v := readinessView{
			VM: st.VM, Readiness: st.Readiness, Detail: readinessDetail(st),
			Check: st.Check, Failure: st.Failure, ByID: st,
		}
		if !st.Ready {
			v.LogsCommand = logs
			// Only where a failing check is plausible: the app is unhealthy, or
			// its VM runs and it is not ready. While the VM is still being placed
			// there is no check to have failed.
			v.FailureUnknown = st.Failure == "" && (st.Readiness == "unhealthy" || (st.VM == "running" && !st.Terminal))
		}
		return v
	}

	// Only the health flag, if that: it belongs to whatever the app's job runs now.
	check := checkOf(d)
	flag, flagErr := deps.Client.GetDeploymentStatus(ctx, projectID, d.AppName)
	if flagErr != nil {
		return readinessView{
			VM: "unknown", Readiness: "unknown",
			Detail: fmt.Sprintf("health information unavailable: %v", err),
			Check:  check, LogsCommand: logs, Err: err,
		}
	}
	v := readinessView{VM: flag.NomadStatus, Check: check, LogsCommand: logs, Err: err, Flag: flag}
	if flag.NomadStatus == "running" && flag.Healthy {
		v.Readiness, v.Detail, v.LogsCommand = "ready", "only the platform's health flag is available, and it is set", ""
		return v
	}
	v.Readiness = "not ready"
	v.Detail = "only the platform's health flag is available, and it is not set"
	v.FailureUnknown = true
	return v
}

// checkOf describes the check a deployment is configured with, from the fields
// `get` returns, for when the platform does not name it itself.
func checkOf(d *client.Deployment) string {
	switch d.HealthCheckType {
	case "none":
		return "none (a worker)"
	case "tcp":
		return fmt.Sprintf("TCP connect to port %d", d.Port)
	}
	path := d.HealthPath
	if path == "" {
		path = "/"
	}
	if d.ServiceScope == "internal" {
		return "GET " + path + " from inside the project"
	}
	return "GET " + path
}

func printReadiness(w io.Writer, v readinessView) {
	_, _ = fmt.Fprintf(w, "VM:        %s\n", v.VM)
	line := "Readiness: " + v.Readiness
	if v.Detail != "" {
		line += " (" + v.Detail + ")"
	}
	_, _ = fmt.Fprintln(w, line)
	if v.Check != "" {
		_, _ = fmt.Fprintf(w, "Check:     %s\n", v.Check)
	}
	if v.FailureUnknown {
		_, _ = fmt.Fprintln(w, "Failure:   not known; the platform has no result of the check to show")
	}
	if v.LogsCommand != "" {
		_, _ = fmt.Fprintf(w, "Logs:      %s\n", v.LogsCommand)
	}
}
