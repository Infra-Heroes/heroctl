package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// defaultWaitTimeout is how long `deploy` and `deployments wait` wait for a
// deployment to become ready unless --timeout says otherwise. It is the five
// minutes `deploy` always waited, and it is a bound for `wait` too: a command an
// agent or a pipeline runs must end.
const defaultWaitTimeout = 5 * time.Minute

// waitPollInterval is how often the wait asks the platform. A microVM is usually
// ready within a few seconds, so a longer pause would be most of the deploy. A
// variable so tests do not have to wait for it.
var waitPollInterval = time.Second

// waitHeartbeat is how often a state that has not changed is said again, so a
// long wait on the same state does not look like a hung command. A variable for tests.
var waitHeartbeat = 30 * time.Second

// waitTarget is the deployment a wait is about.
type waitTarget struct {
	ID        string
	ProjectID string
	// Project is the project's name, for the commands the messages suggest.
	Project string
	// App is the app name when it is known (deploy knows it, wait learns it from
	// the status), for the same reason.
	App string
	// Worker words the messages for something that is started, not served.
	Worker bool
	// Hint is appended to a timeout or failure message: what usually causes it,
	// from what only the caller knows (the hero.toml).
	Hint string
}

// resumeCommand is the exact command that picks the wait up again.
func (t waitTarget) resumeCommand() string {
	return fmt.Sprintf("heroctl deployments wait %s --project %s", t.ID, t.Project)
}

func (t waitTarget) logsCommand() string {
	if t.App == "" {
		return ""
	}
	return fmt.Sprintf("heroctl logs %s --project %s", t.App, t.Project)
}

// errWaitInterrupted is what a wait returns when the user stopped it.
var errWaitInterrupted = errors.New("interrupted")

// errNoStatusRoute is what a wait returns against a hero-api that has no status
// by deployment ID (it answers 404 without its JSON error). `deployments wait`
// reports it; `deploy`, which knows the app name, falls back to the app-name
// status. `deployments wait` cannot: with only an ID it would be reporting on
// whatever the app runs now.
var errNoStatusRoute = errors.New("this hero-api cannot report the status of a deployment by ID yet")

// parseWaitTimeout rejects a timeout that could never be met. A zero would end
// the wait before the first answer; a negative one is a typo.
func parseWaitTimeout(d time.Duration) error {
	if d <= 0 {
		return fmt.Errorf("--timeout must be greater than 0 (for example 5m), got %s", d)
	}
	return nil
}

// waitForReady waits until the deployment is ready, over, or the timeout has run
// out, telling the user what changes on the way.
//
// It asks about the deployment by its ID and reads nothing but that status. The
// app name would not do: it names whatever is running now, so a newer deploy, or
// the old version put back after a failed one, would answer as this one. Only
// a ready answer is success. Transient trouble - the API not answering, a check
// that fails while the app is still starting - is not an end: it goes on until
// the deployment is terminal or the time is up.
//
// ctx is the user's: when it is cancelled (Ctrl-C) the wait stops and says how to
// pick it up again; the deployment itself carries on on the platform.
//
// Besides the error it reports how the wait ended and the last status it read, for
// the JSON result.
func waitForReady(ctx context.Context, deps *Deps, out io.Writer, t waitTarget, timeout time.Duration) (waitEnd, error) {
	start := time.Now()
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var (
		lastKey  string
		lastSaid time.Time
		lastErr  error
		last     *client.DeploymentReadiness
	)
	say := func(format string, a ...any) {
		_, _ = fmt.Fprintf(out, "[%s] %s\n", elapsed(start), fmt.Sprintf(format, a...))
		lastSaid = time.Now()
	}

	for {
		st, err := deps.Client.GetDeploymentReadiness(wctx, t.ProjectID, t.ID)
		switch {
		case err == nil:
			lastErr = nil
			last = st
			if st.AppName != "" {
				t.App = st.AppName
			}
			key := st.Readiness + "|" + readinessDetail(st)
			if key != lastKey {
				lastKey = key
				say("%s", readinessLine(st))
			} else if time.Since(lastSaid) >= waitHeartbeat {
				say("still %s", readinessLine(st))
			}
			if st.Ready {
				return waitEnd{Outcome: outcomeReady, Last: last}, nil
			}
			if st.Terminal || isTerminalReadiness(st.Readiness) {
				return waitEnd{Outcome: outcomeNotReady, Last: last}, t.failure(st)
			}
			if st.ImageProblemPermanent {
				return waitEnd{Outcome: outcomeNotReady, Last: last}, t.imageFailure(st)
			}
		case wctx.Err() != nil:
			// The request was cut by the deadline or by Ctrl-C; handled below.
		default:
			if fatal := t.fatalStatusError(err); fatal != nil {
				return waitEnd{Last: last}, fatal
			}
			// The platform could not answer; say so once per kind of trouble.
			lastErr = err
			if key := "error|" + err.Error(); key != lastKey {
				lastKey = key
				say("could not read the status (%v); trying again", err)
			}
		}

		select {
		case <-wctx.Done():
			return waitEnd{Outcome: stoppedOutcome(ctx), Last: last}, t.stopped(ctx, timeout, last, lastErr)
		case <-time.After(waitPollInterval):
		}
	}
}

// stoppedOutcome is how a wait that was cut short ended: the user's context is
// cancelled when it was interrupted, otherwise the timeout ran out.
func stoppedOutcome(ctx context.Context) string {
	if ctx.Err() != nil {
		return outcomeInterrupted
	}
	return outcomeTimeout
}

// stopped words the end of a wait that ran out of time or was interrupted. In
// both the ID and the way to pick the wait up again are named: nothing about the
// deployment was undone.
func (t waitTarget) stopped(ctx context.Context, timeout time.Duration, last *client.DeploymentReadiness, lastErr error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("%w: deployment %s carries on in the platform; wait for it again with: %s",
			errWaitInterrupted, t.ID, t.resumeCommand())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "timed out after %s waiting for deployment %s", timeout, t.ID)
	switch {
	case last != nil:
		fmt.Fprintf(&b, " (last status: %s)", readinessLine(last))
	case lastErr != nil:
		fmt.Fprintf(&b, " (the status could not be read: %v)", lastErr)
	}
	fmt.Fprintf(&b, ". It carries on in the platform; wait for it again with: %s (--timeout 10m waits longer)", t.resumeCommand())
	if t.Hint != "" {
		b.WriteString(". " + t.Hint)
	}
	if c := t.logsCommand(); c != "" {
		b.WriteString(". Look at the app's output with: " + c)
	}
	return errors.New(b.String())
}

// failure words a deployment that ended without becoming ready.
func (t waitTarget) failure(st *client.DeploymentReadiness) error {
	what := "deployment"
	if t.Worker {
		what = "worker"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s did not become ready: %s", what, t.ID, readinessLine(st))
	switch st.Readiness {
	case "superseded":
		// Whatever the newer one does is its own story; point to it.
		if st.SupersededBy != "" {
			fmt.Fprintf(&b, ". Follow the newer one with: heroctl deployments wait %s --project %s", st.SupersededBy, t.Project)
		}
	case "staged", "discarded":
		// An old version that never served; a log would explain nothing.
	default:
		if t.Hint != "" {
			b.WriteString(". " + t.Hint)
		}
		if c := t.logsCommand(); c != "" {
			b.WriteString(". Look at the app's output with: " + c)
		}
	}
	return errors.New(b.String())
}

// imageFailure words the end of a wait for an image that can never start. Neither
// the port nor the logs have anything to do with it: no app ever ran.
func (t waitTarget) imageFailure(st *client.DeploymentReadiness) error {
	return fmt.Errorf("deployment %s cannot start: %s. Waiting does not help; deploy again when the image is right", t.ID, st.Failure)
}

// fatalStatusError returns the error that ends the wait when polling again
// cannot help: the platform says the deployment is not there, or the caller may
// not read it. nil means "transient".
func (t waitTarget) fatalStatusError(err error) error {
	var se *client.StatusError
	if !errors.As(err, &se) {
		return nil
	}
	switch {
	case se.Code == http.StatusNotFound && se.Message != "":
		return fmt.Errorf("deployment %s was not found in project %q (%s). Check the ID and that --project is the project it was deployed to", t.ID, t.Project, se.Message)
	case se.Code == http.StatusNotFound:
		return fmt.Errorf("%w (it answered 404); update the platform, then run: %s", errNoStatusRoute, t.resumeCommand())
	case se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden:
		return fmt.Errorf("cannot read deployment %s in project %q: %w", t.ID, t.Project, err)
	}
	return nil
}

// isTerminalReadiness is the fallback for a status from a newer API whose
// readiness word this client does not know and which did not say terminal: the
// words that end a wait are known, anything else is not assumed to.
func isTerminalReadiness(r string) bool {
	switch r {
	case "ready", "failed", "superseded", "stopped", "staged", "discarded":
		return true
	}
	return false
}

// readinessDetail is what a status line says after the state: the latest failure
// of the check when the platform knows it, otherwise why the state is what it is.
func readinessDetail(st *client.DeploymentReadiness) string {
	if st.Failure != "" {
		return st.Failure
	}
	return st.Reason
}

func readinessLine(st *client.DeploymentReadiness) string {
	if d := readinessDetail(st); d != "" {
		return st.Readiness + ": " + d
	}
	return st.Readiness
}

func elapsed(since time.Time) string {
	return time.Since(since).Round(time.Second).String()
}
