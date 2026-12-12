package cmd

import (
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
			if len(got.Revisions) == 0 {
				fmt.Printf("%s has no revisions yet.\n", args[0])
				return nil
			}
			printRevisions(cmd.OutOrStdout(), got, args[0], projectName)
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	cmd.Flags().IntVar(&limit, "limit", 20, "How many revisions to show (newest first)")
	return cmd
}

func deploymentsRollbackCmd(deps *Deps) *cobra.Command {
	var projectName string
	var force bool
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

The target is shown before anything is sent. After it is submitted, the output names
the revision you asked for and the new revision the rollback created (a rollback is
a deploy of its own and appears in the history, so it can be undone the same way).
Only the new revision is marked live. "Submitted" is not "ready": the command then
waits, as "heroctl deploy" does, until the rolled-back deployment is ready (the new
version passes its health check and receives traffic), over, or --timeout (default
5m) has run out. Ready exits 0; a failure, a replacement by a newer deploy and a
timeout exit non-zero. Ctrl-C and the timeout end only the wait: the rollback carries
on in the platform, and the error names the exact command to pick the wait up again
(heroctl deployments wait <deployment-id> --project <project>).

A revision recorded before the listen port and health check were captured has
neither; the deployment keeps its current values for those and the output says so.
A deployment with a volume is stopped and started again, which takes it offline for
a short while.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := parseWaitTimeout(timeout); err != nil {
				return err
			}
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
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
				rev, err = pickRevision(got.Revisions, args[1])
			} else {
				rev, err = defaultRevision(got, app, projectName)
			}
			if err != nil {
				return err
			}

			printRollbackTarget(out, app, rev, got)
			if !force && !confirm(cmd.InOrStdin(), "Redeploy it?") {
				_, _ = fmt.Fprintln(out, "Aborted.")
				return nil
			}

			res, err := deps.Client.RollbackDeployment(ctx, project.ID, app, rev.ID)
			if err != nil {
				return fmt.Errorf("rollback: %w", err)
			}
			printRollbackSubmitted(out, res, rev, app, projectName)
			return waitForRollback(ctx, deps, out, res, rev, project.ID, app, projectName, timeout)
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	cmd.Flags().BoolVar(&force, "force", false, "Do not ask for confirmation")
	cmd.Flags().DurationVar(&timeout, "timeout", defaultWaitTimeout, "How long to wait for the rolled-back deployment to become ready, e.g. 10m; it continues on the platform after that (resume with: heroctl deployments wait)")
	return cmd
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
func pickRevision(revs []client.DeploymentRevision, want string) (*client.DeploymentRevision, error) {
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
		return nil, fmt.Errorf("no revision ends with %q; list them with: heroctl deployments revisions <app> --project <project>", want)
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
			mark, shortID(v.ID), shortImage(v.Image), v.CPU, v.MemoryMB, v.Replicas, runtimeText(v), dash(v.CreatedBy), when(v.CreatedAt))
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
