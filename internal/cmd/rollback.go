package cmd

import (
	"cmp"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// minRevisionSuffix is how much of a revision id has to be typed. The list shows
// eight characters; anything shorter than four is more likely a typo than a name.
//
// It is the END of the id that names a revision: ids are time-ordered (UUIDv7),
// so everything deployed in the same minute starts with the same characters, and
// only the end tells them apart.
const minRevisionSuffix = 4

func deploymentsRevisionsCmd(deps *Deps) *cobra.Command {
	var projectName string
	var limit int
	cmd := &cobra.Command{
		Use:   "revisions <app>",
		Short: "List what has been deployed: the history a rollback goes back to",
		Long: `Every deploy, resize, environment change and rollback leaves a revision behind.
The newest is on top. The revision that serves production now is marked with *;
it is the newest revision of the deployment that serves, so several revisions with
the same image are never all marked. When the platform cannot tell which revision
is live (nothing serves, or no revision was recorded for the serving deployment),
nothing is marked and the output says so.

PORT / CHECK is the listen port and health check the revision recorded, which a
rollback restores. Revisions from before these were captured say "not captured";
rolling back to one keeps the deployment's current port and check.

The last line names the revision "rollback" without a revision would use: the
newest one before the live revision that previously served production. When that
cannot be told reliably, none is named and a revision has to be given.

With --json the result is an object, not an array, because the list carries facts
about the whole history:

  app_name, project, total
  live_revision_id, live_revision_reason
  previous_live_revision_id, previous_live_revision_reason   (the default target of a
                   rollback without a revision)
  serving_deployment_id   null when not known, or when the platform is too old to say
  revisions        [] when there are none, else one object per revision, newest first:
                   revision_id, deployment_id, image, cpu, memory_mb, replicas,
                   live (the revision marked *), created_by, created_by_email, created_at,
                   runtime_captured, port, health_path, health_check_type,
                   health_check_port (null where not captured)

--limit applies as without --json.

` + jsonFailureHelp + `

  heroctl deployments revisions my-app --project my-project
  heroctl deployments rollback my-app --project my-project              go back to the revision that served before
  heroctl deployments rollback my-app <revision> --project my-project   go back to a given one`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			got, err := deps.Client.ListDeploymentRevisions(ctx, project.ID, args[0], limit)
			if err != nil {
				return fmt.Errorf("list revisions: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, newRevisionsResult(got, args[0], projectName))
			}
			if len(got.Revisions) == 0 {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s has no revisions yet.\n", args[0])
				return nil
			}
			printRevisions(cmd.OutOrStdout(), got, args[0], projectName)
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	cmd.Flags().IntVar(&limit, "limit", 20, "How many revisions to show (newest first)")
	return markJSON(cmd)
}

// revisionsResult is the JSON result of `deployments revisions`. It is an object,
// not an array, because the list carries facts about the whole history; the
// revisions are under "revisions".
type revisionsResult struct {
	AppName string `json:"app_name"`
	Project string `json:"project"`
	// Total is how many revisions the app has; revisions holds the newest --limit.
	Total int64 `json:"total"`
	// LiveRevisionID is the revision that serves production now, null when the
	// platform cannot tell (or is too old to say).
	LiveRevisionID     *string `json:"live_revision_id"`
	LiveRevisionReason *string `json:"live_revision_reason"`
	// PreviousLiveRevisionID is the revision that served before the live one: the
	// default target of a rollback without a revision.
	PreviousLiveRevisionID     *string        `json:"previous_live_revision_id"`
	PreviousLiveRevisionReason *string        `json:"previous_live_revision_reason"`
	ServingDeploymentID        *string        `json:"serving_deployment_id"`
	Revisions                  []revisionJSON `json:"revisions"`
}

// revisionJSON is one revision; a value the revision did not capture is null.
type revisionJSON struct {
	RevisionID   string  `json:"revision_id"`
	DeploymentID *string `json:"deployment_id"`
	Image        string  `json:"image"`
	CPU          int32   `json:"cpu"`
	MemoryMB     int32   `json:"memory_mb"`
	Replicas     int32   `json:"replicas"`
	// Live is the API's mark for the live revision (its "current").
	Live            bool    `json:"live"`
	CreatedBy       *string `json:"created_by"`
	CreatedByEmail  *string `json:"created_by_email"`
	CreatedAt       *string `json:"created_at"`
	RuntimeCaptured bool    `json:"runtime_captured"`
	Port            *int32  `json:"port"`
	HealthPath      *string `json:"health_path"`
	HealthCheckType *string `json:"health_check_type"`
	HealthCheckPort *int32  `json:"health_check_port"`
}

func newRevisionsResult(r *client.DeploymentRevisions, app, project string) revisionsResult {
	res := revisionsResult{
		AppName: app, Project: project, Total: r.Total,
		LiveRevisionID:             r.LiveRevisionID,
		LiveRevisionReason:         strOrNil(r.LiveRevisionReason),
		PreviousLiveRevisionID:     r.PreviousLiveRevisionID,
		PreviousLiveRevisionReason: strOrNil(r.PreviousLiveRevisionReason),
		ServingDeploymentID:        strOrNil(r.ServingDeploymentID),
		Revisions:                  make([]revisionJSON, 0, len(r.Revisions)),
	}
	for _, v := range r.Revisions {
		res.Revisions = append(res.Revisions, revisionJSON{
			RevisionID: v.ID, DeploymentID: v.DeploymentID, Image: v.Image, CPU: v.CPU, MemoryMB: v.MemoryMB, Replicas: v.Replicas,
			Live: v.Current, CreatedBy: strOrNil(v.CreatedBy), CreatedByEmail: strOrNil(v.CreatedByEmail), CreatedAt: strOrNil(v.CreatedAt),
			RuntimeCaptured: v.RuntimeCaptured, Port: v.Port, HealthPath: v.HealthPath,
			HealthCheckType: v.HealthCheckType, HealthCheckPort: v.HealthCheckPort,
		})
	}
	return res
}

func deploymentsRollbackCmd(deps *Deps) *cobra.Command {
	var projectName string
	var yes, force bool
	timeout := defaultWaitTimeout
	cmd := &cobra.Command{
		Use:   "rollback <app> [revision]",
		Short: "Put an earlier revision of a deployment back into service",
		Long: `Redeploys an earlier revision with the image, CPU, memory, environment, replica
count, listen port and health check it had. A revision is the id from
"heroctl deployments revisions"; the last characters are enough as long as they
are unique.

Without a revision, the revision that served production before the live one is
used. That is not simply "the one before the newest": a deploy that failed and was
rolled back by the platform, or a staged version, never served and is skipped.
When the platform cannot tell reliably (a record is missing, or an older API does
not say), rollback stops and asks for a revision.

The target is shown before anything is sent, and then asked about: in a terminal
anything but "y" or "yes" (including just Enter) aborts, exit status 0. Without a
terminal, and with --json, nothing is asked and the command refuses, sending nothing,
unless --yes is given.

After it is submitted, the output names the revision you asked for and the new
revision the rollback created (a rollback is a deploy of its own and appears in the
history, so it can be undone the same way). Only the new revision is marked live.
"Submitted" is not "ready": the command then waits, as "heroctl deploy" does, until
the rolled-back deployment is ready (the new version passes its health check and
receives traffic), over, or --timeout (default 5m) has run out. Ready exits 0; a
failure, a replacement by a newer deploy and a timeout exit non-zero. Ctrl-C and the
timeout end only the wait: the rollback carries on in the platform, and the error
names the exact command to pick the wait up again
(heroctl deployments wait <deployment-id> --project <project>).

A revision recorded before the listen port and health check were captured has
neither; the deployment keeps its current values for those and the output says so.
A deployment with a volume is stopped and started again, which takes it offline for
a short while.

With --json (which needs --yes) the result is one object, written once the rollback
was submitted:

  deployment_id, app_name, project, project_id
  requested_revision_id   the revision asked for
  revision_id      the new revision the rollback created; null if not recorded or
                   not reported by the platform
  image            the image of the rolled-back deployment
  applied          {port, health_path, health_check_type, health_check_port} or null
  not_restored     the settings the old revision did not capture ([] when none)
  warning          string or null
  status, readiness, ready, terminal, vm, reason, check, failure, superseded_by
                   as for "heroctl deployments wait": the last status read
  outcome          ready (exit 0), not_ready, timeout, interrupted (exit 1);
                   submitted when there was nothing to wait for (exit 0)
  resume_command   heroctl deployments wait <deployment-id> --project <project>
  error            only on failure

The target and the "submitted" lines go to stderr. A failure before the submission
(no such revision, nothing confirmed, the API refused it) has no result.

` + jsonFailureHelp + `

Example:

  heroctl deployments rollback my-app <revision-id> --project my-project --yes --json`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := parseWaitTimeout(timeout); err != nil {
				return err
			}
			ctx := cmd.Context()
			out := progressOut(cmd)
			app := args[0]
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			// A page this size reaches far enough back to name a revision by its
			// first characters without asking the server to search.
			got, err := deps.Client.ListDeploymentRevisions(ctx, project.ID, app, 100)
			if err != nil {
				return fmt.Errorf("list revisions: %w", err)
			}
			var rev *client.DeploymentRevision
			if len(args) == 2 {
				rev, err = pickRevision(got.Revisions, args[1], args[0], projectName)
			} else {
				rev, err = defaultRevision(got, app, projectName)
			}
			if err != nil {
				return err
			}

			printRollbackTarget(out, app, rev, got)
			noTerminal := fmt.Errorf("rolling back %q in project %q to revision %s needs confirmation and there is no terminal to ask on; to roll back, run: heroctl deployments rollback %s %s --project %s --yes",
				app, projectName, rev.ID, app, rev.ID, projectName)
			retry := fmt.Sprintf("heroctl deployments rollback %s %s --project %s --yes", app, rev.ID, projectName)
			ok, err := confirmDestructiveWith(cmd, yes || force, "Redeploy it?", noTerminal, retry)
			if err != nil || !ok {
				return err
			}

			res, err := deps.Client.RollbackDeployment(ctx, project.ID, app, rev.ID)
			if err != nil {
				return fmt.Errorf("rollback: %w", err)
			}
			printRollbackSubmitted(out, res, rev, app, projectName)
			target := waitTarget{ID: res.ID, ProjectID: project.ID, Project: projectName, App: app}
			end, err := waitForRollback(ctx, deps, out, res, rev, target, timeout)
			if jsonMode(cmd) {
				if werr := writeJSON(cmd, newRollbackResult(target, res, rev, end, err)); werr != nil && err == nil {
					return werr
				}
			}
			return err
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Do not ask for confirmation (needed without a terminal and with --json)")
	// The old name of --yes, kept so that existing scripts go on working.
	cmd.Flags().BoolVar(&force, "force", false, "Same as --yes")
	_ = cmd.Flags().MarkHidden("force")
	cmd.Flags().DurationVar(&timeout, "timeout", defaultWaitTimeout, "How long to wait for the rolled-back deployment to become ready, e.g. 10m; it continues on the platform after that (resume with: heroctl deployments wait)")
	return markJSON(cmd)
}

// defaultRevision is the revision a rollback without a name goes to: the one the
// API says served production before the live one. The API decides, because it has
// the deployment rows; counting back in the list cannot tell a revision that
// served from one the platform rolled back or that waited as a staged version.
// Without an answer there is no default, and the user is told how to choose.
func defaultRevision(got *client.DeploymentRevisions, app, project string) (*client.DeploymentRevision, error) {
	list := fmt.Sprintf("heroctl deployments revisions %s --project %s", app, project)
	pick := fmt.Sprintf("heroctl deployments rollback %s <revision> --project %s", app, project)
	var reason string
	switch {
	case len(got.Revisions) < 2:
		return nil, fmt.Errorf("there is no earlier revision to roll back to")
	case !got.KnowsLiveRevision:
		reason = "this platform version does not say which revision served before"
	case got.PreviousLiveRevisionID == nil:
		reason = got.PreviousLiveRevisionReason
		if reason == "" {
			reason = "none of the earlier revisions is known to have served production"
		}
	default:
		for i := range got.Revisions {
			if got.Revisions[i].ID == *got.PreviousLiveRevisionID {
				return &got.Revisions[i], nil
			}
		}
		return nil, fmt.Errorf("the revision that served before, %s, is not among the newest %d; name it: %s",
			*got.PreviousLiveRevisionID, len(got.Revisions), pick)
	}
	return nil, fmt.Errorf("cannot tell which revision to go back to: %s.\nList them with: %s\nThen name one: %s", reason, list, pick)
}

// pickRevision finds the revision a name stands for in a history that comes newest
// first: an id or the end of one. Choosing one when no name is given is
// defaultRevision's job, which asks the API.
func pickRevision(revs []client.DeploymentRevision, want, app, project string) (*client.DeploymentRevision, error) {
	if want == "" {
		return nil, fmt.Errorf("no revision given")
	}
	want = strings.ToLower(want)
	if len(want) < minRevisionSuffix {
		return nil, fmt.Errorf("revision %q is too short: give at least %d characters from the end of its id", want, minRevisionSuffix)
	}
	var found []*client.DeploymentRevision
	for i := range revs {
		if revs[i].ID == want || strings.HasSuffix(revs[i].ID, want) {
			found = append(found, &revs[i])
		}
	}
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("no revision ends with %q; list them with: heroctl deployments revisions %s --project %s", want, app, project)
	case 1:
		return found[0], nil
	default:
		return nil, fmt.Errorf("%d revisions end with %q; give more of the id", len(found), want)
	}
}

func printRevisions(w io.Writer, r *client.DeploymentRevisions, app, project string) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "\tREVISION\tIMAGE\tCPU\tMEM(MB)\tREPLICAS\tPORT / CHECK\tBY\tWHEN")
	live := false
	for _, v := range r.Revisions {
		mark := " "
		if v.Current {
			mark, live = "*", true
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%d\t%s\t%s\t%s\n",
			mark, shortID(v.ID), shortImage(v.Image), v.CPU, v.MemoryMB, v.Replicas, runtimeText(v), dash(cmp.Or(v.CreatedByEmail, v.CreatedBy)), when(v.CreatedAt))
	}
	_ = tw.Flush()
	if int(r.Total) > len(r.Revisions) {
		_, _ = fmt.Fprintf(w, "\nShowing %d of %d. More with --limit.\n", len(r.Revisions), r.Total)
	}
	if !r.KnowsLiveRevision {
		return // an older API: the mark is all it says
	}
	_, _ = fmt.Fprintln(w)
	switch {
	case r.LiveRevisionID == nil:
		_, _ = fmt.Fprintf(w, "Live revision: unavailable (%s). None is marked.\n", orDefault(r.LiveRevisionReason, "the platform cannot identify it"))
	case !live:
		_, _ = fmt.Fprintf(w, "Live revision: %s (not on this page)\n", *r.LiveRevisionID)
	default:
		_, _ = fmt.Fprintf(w, "Live revision: %s\n", *r.LiveRevisionID)
	}
	if r.PreviousLiveRevisionID != nil {
		_, _ = fmt.Fprintf(w, "Rollback without a revision goes to: %s (the one that served before)\n", shortID(*r.PreviousLiveRevisionID))
	} else {
		_, _ = fmt.Fprintf(w, "Rollback without a revision: not possible (%s); name a revision: heroctl deployments rollback %s <revision> --project %s\n",
			orDefault(r.PreviousLiveRevisionReason, "no earlier revision is known to have served"), app, project)
	}
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// runtimeText is the port and health check a revision recorded, as one cell.
func runtimeText(v client.DeploymentRevision) string {
	if !v.RuntimeCaptured || v.Port == nil {
		return "not captured"
	}
	return checkText(*v.Port, v.HealthCheckType, v.HealthPath, v.HealthCheckPort)
}

// checkText words a port and a health check: "80, http /index.html", "9000, tcp
// on port 9100", "80, no check".
func checkText(port int32, typ, path *string, checkPort *int32) string {
	kind := "http"
	if typ != nil && *typ != "" {
		kind = *typ
	}
	text := fmt.Sprintf("%d, %s", port, kind)
	switch kind {
	case "http":
		p := "/"
		if path != nil && *path != "" {
			p = *path
		}
		text += " " + p
	case "none":
		text = fmt.Sprintf("%d, no check (worker)", port)
	}
	if kind != "none" && checkPort != nil && *checkPort > 0 {
		text += fmt.Sprintf(" on port %d", *checkPort)
	}
	return text
}

// shortID is the last eight characters: the part of a time-ordered id that
// differs from one revision to the next.
func shortID(id string) string {
	if len(id) > 8 {
		return id[len(id)-8:]
	}
	return id
}

// shortImage drops the registry and organisation, which are the same on every
// line, and keeps name:tag.
func shortImage(image string) string {
	if i := strings.LastIndex(image, "/"); i >= 0 {
		return image[i+1:]
	}
	return image
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func when(ts string) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return ts
	}
	return t.Local().Format("2006-01-02 15:04")
}
