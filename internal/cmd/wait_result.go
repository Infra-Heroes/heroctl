package cmd

import "github.com/Infra-Heroes/heroctl/internal/client"

// How a wait, and so a command that waits, ended: the "outcome" of the JSON result.
// The exit status is 0 for ready and submitted and 1 for everything else.
const (
	// outcomeReady: the deployment is ready (its health check passes and it receives
	// traffic; a worker: it has started).
	outcomeReady = "ready"
	// outcomeNotReady: the deployment ended without becoming ready (failed,
	// superseded, stopped, staged or discarded).
	outcomeNotReady = "not_ready"
	// outcomeTimeout: --timeout ran out; the deployment carries on.
	outcomeTimeout = "timeout"
	// outcomeInterrupted: Ctrl-C or SIGTERM ended the wait; the deployment carries on.
	outcomeInterrupted = "interrupted"
	// outcomeSubmitted: a rollback was submitted and not waited for (the platform named
	// no deployment to wait for, or cannot be asked about one by ID).
	outcomeSubmitted = "submitted"
	// outcomeUnknown: the wait could not go on (the platform refused to report the
	// deployment) and nothing says how the deployment ended; the error says why.
	outcomeUnknown = "unknown"
)

// waitEnd is how a wait ended and the last status it read.
type waitEnd struct {
	// Outcome is one of the outcome constants, "" when the wait stopped on an error
	// that says nothing about the deployment (it is not found, may not be read, or
	// the platform has no status by ID).
	Outcome string
	// Last is the last status the platform answered, nil if it never did.
	Last *client.DeploymentReadiness
}

// waitFields are the fields every command that waits for a deployment (deploy,
// deployments wait, deployments rollback) reports in its JSON result. They come from
// the last status the platform answered; what was never read is null.
type waitFields struct {
	DeploymentID *string `json:"deployment_id"`
	AppName      *string `json:"app_name"`
	Project      string  `json:"project"`
	ProjectID    string  `json:"project_id"`
	// Status is the deployment's recorded status, last known: the answer of the
	// submission until a status was read.
	Status *string `json:"status"`
	// Readiness is exactly the platform's word, or null when it was never read.
	Readiness *string `json:"readiness"`
	Ready     bool    `json:"ready"`
	Terminal  bool    `json:"terminal"`
	VM        *string `json:"vm"`
	Reason    *string `json:"reason"`
	Check     *string `json:"check"`
	Failure   *string `json:"failure"`
	// SupersededBy is the newer deployment that replaced this one.
	SupersededBy *string `json:"superseded_by"`
	Outcome      string  `json:"outcome"`
	// ResumeCommand takes the wait up again; present whenever the ID is known.
	ResumeCommand *string `json:"resume_command"`
	// Error is set only when the command failed.
	Error *string `json:"error,omitempty"`
}

// newWaitFields builds the common fields of a result. submittedStatus is the status
// the submission answered with; outcome overrides end.Outcome when not empty.
func newWaitFields(t waitTarget, submittedStatus, outcome string, end waitEnd, err error) waitFields {
	f := waitFields{
		DeploymentID: strOrNil(t.ID),
		AppName:      strOrNil(t.App),
		Project:      t.Project,
		ProjectID:    t.ProjectID,
		Status:       strOrNil(submittedStatus),
		Outcome:      outcome,
	}
	if f.Outcome == "" {
		f.Outcome = end.Outcome
	}
	if f.Outcome == "" {
		f.Outcome = outcomeUnknown
	}
	if st := end.Last; st != nil {
		if st.AppName != "" {
			f.AppName = strOrNil(st.AppName)
		}
		if st.Status != "" {
			f.Status = strOrNil(st.Status)
		}
		f.Readiness = strOrNil(st.Readiness)
		f.Ready, f.Terminal = st.Ready, st.Terminal
		f.VM, f.Reason, f.Check, f.Failure = strOrNil(st.VM), strOrNil(st.Reason), strOrNil(st.Check), strOrNil(st.Failure)
		f.SupersededBy = strOrNil(st.SupersededBy)
	}
	if t.ID != "" {
		f.ResumeCommand = strOrNil(t.resumeCommand())
	}
	if err != nil {
		f.Error = strOrNil(err.Error())
	}
	return f
}
