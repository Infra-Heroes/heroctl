package cmd

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// kindSandboxDisk is the disk a sandbox had before a reset.
const kindSandboxDisk = "sandbox_disk"

type trashPartJSON struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type trashEntryJSON struct {
	TrashID    string          `json:"trash_id"`
	Kind       string          `json:"kind"`
	Name       string          `json:"name"`
	Project    string          `json:"project"`
	SizeGB     *int            `json:"size_gb"`
	Contains   []trashPartJSON `json:"contains"`
	DeletedBy  *string         `json:"deleted_by"`
	DeletedAt  *string         `json:"deleted_at"`
	PurgeAfter *string         `json:"purge_after"`
}

type trashRestoredJSON struct {
	TrashID  string   `json:"trash_id"`
	Kind     string   `json:"kind"`
	Name     string   `json:"name"`
	Project  string   `json:"project"`
	Restored bool     `json:"restored"`
	Started  bool     `json:"started"`
	Warnings []string `json:"warnings"`
}

type trashPurgedJSON struct {
	TrashID string `json:"trash_id"`
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Project string `json:"project"`
	Deleted bool   `json:"deleted"`
}

func newTrashEntryJSON(e client.TrashEntry) trashEntryJSON {
	out := trashEntryJSON{TrashID: e.ID, Kind: e.Kind, Name: e.Name, Project: e.ProjectName, Contains: []trashPartJSON{},
		DeletedBy: strOrNil(firstNonEmpty(e.DeletedByEmail, e.DeletedBy)), DeletedAt: timeOrNil(e.DeletedAt), PurgeAfter: timeOrNil(e.PurgeAfter)}
	if e.SizeGB > 0 {
		out.SizeGB = &e.SizeGB
	}
	for _, p := range e.Contains {
		out.Contains = append(out.Contains, trashPartJSON(p))
	}
	return out
}

func trashCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "trash",
		Short: "See, restore or remove what was deleted",
		Long: `What was deleted stays in the trash for a while and can be restored: volumes, secrets, apps,
databases and projects for 7 days, sandboxes and the disk a sandbox had before a reset for
3 days (the newest 10 of each project). It costs nothing there.

The project of an active workspace is not used here: without --project these commands look
in all projects.`,
	}
	cmd.AddCommand(trashListCmd(deps), trashRestoreCmd(deps), trashDeleteCmd(deps))
	return cmd
}

func trashListCmd(deps *Deps) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List what can still be restored",
		Long: longWithJSON("Lists what was deleted and can still be restored, newest first, in all projects or in one.",
			`an array, newest first ([] when empty). Each entry: trash_id, kind (volume, secret, app,
database, sandbox, sandbox_disk, project), name, project, size_gb (null when it has no
size), contains (the kind and name of what comes back with it), deleted_by, deleted_at,
purge_after (when it is removed for good).`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			entries, err := listTrash(cmd.Context(), deps, project)
			if err != nil {
				return err
			}
			if jsonMode(cmd) {
				rows := make([]trashEntryJSON, 0, len(entries))
				for _, e := range entries {
					rows = append(rows, newTrashEntryJSON(e))
				}
				return writeJSON(cmd, rows)
			}
			out := cmd.OutOrStdout()
			if len(entries) == 0 {
				_, _ = fmt.Fprintln(out, "The trash is empty.")
				return nil
			}
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "NAME\tKIND\tPROJECT\tDELETED\tKEPT UNTIL\tID")
			for _, e := range entries {
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
					e.Name, kindText(e), e.ProjectName, untilText(e.DeletedAt), untilText(e.PurgeAfter), e.ID)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Only this project")
	return noWorkspaceProject(markJSON(cmd))
}

// kindText is the kind for people, with what comes along.
func kindText(e client.TrashEntry) string {
	kind := e.Kind
	if kind == kindSandboxDisk {
		kind = "sandbox disk before reset"
	}
	if e.SizeGB > 0 {
		kind += fmt.Sprintf(" (%d GB)", e.SizeGB)
	}
	if n := len(e.Contains); n > 0 {
		kind += fmt.Sprintf(" (+%d)", n)
	}
	return kind
}

func trashRestoreCmd(deps *Deps) *cobra.Command {
	var project, kind, newName string
	cmd := &cobra.Command{
		Use:   "restore <name or id>",
		Short: "Undo a delete",
		Long: longWithJSON(`Brings back what was deleted. An app returns with its last version, its settings, its volumes
and the secrets it names, and starts if it was running; a database is one app like that. A
project returns with everything that was in it. The disk a sandbox had before a reset takes
the place of the current one, which goes to the trash; the sandbox has to be stopped.

If the name is in use again it is refused: delete or rename the other one first. A volume can
come back under another name with --name.`,
			`one object: trash_id, kind, name, project, restored (true), started (its apps were started),
warnings (what did not come back).`),
		Example: `  heroctl trash restore data --project shop
  heroctl trash restore data --project shop --kind volume --name data-old
  heroctl trash restore shop`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := findTrash(cmd.Context(), deps, project, kind, args[0])
			if err != nil {
				return err
			}
			got, err := deps.Client.RestoreTrash(cmd.Context(), e.ID, newName)
			if err != nil {
				return fmt.Errorf("restore %s: %w", e.Name, err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, trashRestoredJSON{TrashID: e.ID, Kind: got.Kind, Name: got.Name, Project: e.ProjectName,
					Restored: true, Started: got.Started, Warnings: append([]string{}, got.Warnings...)})
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Restored: %s %s.", strings.ReplaceAll(got.Kind, "_", " "), got.Name)
			if got.Started {
				_, _ = fmt.Fprint(out, " It is starting.")
			}
			_, _ = fmt.Fprintln(out)
			for _, w := range got.Warnings {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", w)
			}
			return nil
		},
	}
	trashSelectFlags(cmd, &project, &kind)
	noWorkspaceProject(cmd)
	cmd.Flags().StringVar(&newName, "name", "", "Another name for a restored volume")
	return markJSON(cmd)
}

func trashDeleteCmd(deps *Deps) *cobra.Command {
	var project, kind string
	var yes func() bool
	cmd := &cobra.Command{
		Use:   "delete <name or id>",
		Short: "Remove something from the trash for good",
		Long: longWithJSON("Removes one entry of the trash for good, now. This cannot be undone.\n\n"+confirmHelp("the entry"),
			"one object: trash_id, kind, name, project, deleted (true)."),
		Example: "  heroctl trash delete data --project shop --yes",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			retry := "heroctl trash delete " + args[0]
			if project != "" {
				retry += " --project " + project
			}
			if kind != "" {
				retry += " --kind " + kind
			}
			retry += " --yes"
			noTerminal := fmt.Errorf("removing %q for good needs confirmation and there is no terminal to ask on; to do it, run: %s", args[0], retry)
			if err := confirmRefusal(cmd, yes(), noTerminal, retry); err != nil {
				return err
			}
			e, err := findTrash(cmd.Context(), deps, project, kind, args[0])
			if err != nil {
				return err
			}
			ok, err := confirmDestructiveWith(cmd, yes(), fmt.Sprintf("Remove %s %q of project %q for good? This cannot be undone.", kindText(*e), e.Name, e.ProjectName), noTerminal, retry)
			if err != nil || !ok {
				return err
			}
			if err := deps.Client.PurgeTrash(cmd.Context(), e.ID); err != nil {
				return fmt.Errorf("remove %s: %w", e.Name, err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, trashPurgedJSON{TrashID: e.ID, Kind: e.Kind, Name: e.Name, Project: e.ProjectName, Deleted: true})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s removed for good.\n", e.Name)
			return nil
		},
	}
	trashSelectFlags(cmd, &project, &kind)
	noWorkspaceProject(cmd)
	yes = yesFlag(cmd, false)
	return markJSON(cmd)
}

func trashSelectFlags(cmd *cobra.Command, project, kind *string) {
	cmd.Flags().StringVar(project, "project", "", "Only this project")
	cmd.Flags().StringVar(kind, "kind", "", "Only this kind, when a name is there more than once (see heroctl trash list)")
}

// listTrash is the trash of all projects, or of one. The project itself may be in
// there and no longer be listed, so its name is compared here.
func listTrash(ctx context.Context, deps *Deps, project string) ([]client.TrashEntry, error) {
	all, err := deps.Client.ListTrash(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("list trash: %w", err)
	}
	if project == "" {
		return all, nil
	}
	out := []client.TrashEntry{}
	for _, e := range all {
		if e.ProjectName == project {
			out = append(out, e)
		}
	}
	return out, nil
}

// findTrash finds one entry by ID or name. Several of the same name are not guessed
// between: the error lists them.
func findTrash(ctx context.Context, deps *Deps, project, kind, ref string) (*client.TrashEntry, error) {
	entries, err := listTrash(ctx, deps, project)
	if err != nil {
		return nil, err
	}
	var hits []client.TrashEntry
	for _, e := range entries {
		if e.ID == ref {
			return &e, nil
		}
		if e.Name == ref && (kind == "" || e.Kind == kind) {
			hits = append(hits, e)
		}
	}
	switch len(hits) {
	case 0:
		return nil, fmt.Errorf("%q is not in the trash (see: heroctl trash list)", ref)
	case 1:
		return &hits[0], nil
	}
	var b strings.Builder
	for _, e := range hits {
		_, _ = fmt.Fprintf(&b, "\n  %s  %s of project %s, deleted %s", e.ID, kindText(e), e.ProjectName, e.DeletedAt.Local().Format(time.DateTime))
	}
	return nil, fmt.Errorf("%q is in the trash %d times; name one by its ID:%s", ref, len(hits), b.String())
}
