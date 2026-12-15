package cmd

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// yesFlag registers --yes/-y, the one way to skip a confirmation. With withForce
// the old name --force stays as a hidden alias, so existing scripts go on working.
// The returned func reports whether either was given.
func yesFlag(cmd *cobra.Command, withForce bool) func() bool {
	var yes, force bool
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Do not ask for confirmation (needed without a terminal)")
	if withForce {
		cmd.Flags().BoolVar(&force, "force", false, "Same as --yes")
		_ = cmd.Flags().MarkHidden("force")
	}
	return func() bool { return yes || force }
}

// confirmHelp is the paragraph every confirming command repeats in its help: it
// asks first, naming the effect, and refuses without a terminal unless --yes is given.
func confirmHelp(effect string) string {
	return "Asks first and names " + effect + ": in a terminal anything but \"y\" or \"yes\" (including\njust Enter) aborts. Without a terminal it refuses and sends nothing, unless --yes is given."
}

// findVolume looks a volume up by name in a project.
func findVolume(ctx context.Context, deps *Deps, projectName, name string) (*client.Project, *client.Volume, error) {
	project, err := resolveProject(ctx, deps, projectName)
	if err != nil {
		return nil, nil, err
	}
	vols, err := deps.Client.ListVolumes(ctx, project.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("list volumes: %w", err)
	}
	for i := range vols {
		if vols[i].Name == name {
			return project, &vols[i], nil
		}
	}
	return nil, nil, fmt.Errorf("volume %q not found in project %q", name, projectName)
}

// confirmTo asks a yes/no question, with the prompt written to w. Anything but y
// or yes is a no.
func confirmTo(in io.Reader, w io.Writer, prompt string) bool {
	_, _ = fmt.Fprint(w, prompt+" [y/N] ")
	scanner := bufio.NewScanner(in)
	scanner.Scan()
	answer := strings.TrimSpace(strings.ToLower(scanner.Text()))
	return answer == "y" || answer == "yes"
}

func humanSize(b int64) string {
	if b <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f GB", float64(b)/1024/1024/1024)
}

func volumesSnapshotsCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "snapshots",
		Short: "Recovery points of a volume: take, list, restore, remove, schedule",
		Long: `Recovery points (snapshots) of a volume.

A running app holds its volume exclusively, so taking or restoring one needs
the deployment stopped first. A snapshot is crash-consistent. Restoring one
discards everything written since. Automatic snapshots are named
auto-<UTC time>; only those are ever pruned by the schedule's retention.
Ones you take without a name are called manual-<UTC time>.`,
	}
	cmd.AddCommand(
		snapshotsListCmd(deps),
		snapshotsCreateCmd(deps),
		snapshotsDeleteCmd(deps),
		snapshotsRestoreCmd(deps),
		snapshotsScheduleCmd(deps),
	)
	return cmd
}

func snapshotsListCmd(deps *Deps) *cobra.Command {
	var projectName string
	cmd := &cobra.Command{
		Use:   "list <volume>",
		Short: "List a volume's recovery points",
		Long: longWithJSON("List a volume's recovery points.",
			"an array (empty: []), one object per recovery point: name, size_bytes (null when unknown), kind (automatic or manual)."),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			project, vol, err := findVolume(ctx, deps, projectName, args[0])
			if err != nil {
				return err
			}
			snaps, err := deps.Client.ListSnapshots(ctx, project.ID, vol.ID)
			if err != nil {
				return fmt.Errorf("list snapshots: %w", err)
			}
			if jsonMode(cmd) {
				rows := make([]snapshotRowJSON, 0, len(snaps))
				for _, s := range snaps {
					row := snapshotRowJSON{Name: s.Name, Kind: snapshotKind(s.Name)}
					if s.SizeBytes > 0 {
						size := s.SizeBytes
						row.SizeBytes = &size
					}
					rows = append(rows, row)
				}
				return writeJSON(cmd, rows)
			}
			out := cmd.OutOrStdout()
			if len(snaps) == 0 {
				_, _ = fmt.Fprintf(out, "No recovery points. Take one with: heroctl volumes snapshots create %s --project %s\n", vol.Name, projectName)
				return nil
			}
			w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "NAME\tSIZE\tKIND")
			for _, s := range snaps {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", s.Name, humanSize(s.SizeBytes), snapshotKind(s.Name))
			}
			return w.Flush()
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	return markJSON(cmd)
}

func snapshotsCreateCmd(deps *Deps) *cobra.Command {
	var projectName, name string
	cmd := &cobra.Command{
		Use:   "create <volume>",
		Short: "Take a recovery point (the deployment must be stopped)",
		Long: longWithJSON("Take a recovery point (the deployment must be stopped).",
			"one object: volume (its name), volume_id, project, snapshot (the name the server chose)."),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			project, vol, err := findVolume(ctx, deps, projectName, args[0])
			if err != nil {
				return err
			}
			got, err := deps.Client.CreateSnapshot(ctx, project.ID, vol.ID, name)
			if err != nil {
				return fmt.Errorf("create snapshot: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, snapshotCreatedJSON{Volume: vol.Name, VolumeID: vol.ID, Project: projectName, Snapshot: got})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Recovery point %q taken for volume %q.\n", got, vol.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	cmd.Flags().StringVar(&name, "name", "", "Name for the recovery point (default: a sortable timestamp)")
	return markJSON(cmd)
}

func snapshotsDeleteCmd(deps *Deps) *cobra.Command {
	var projectName string
	var yes func() bool
	cmd := &cobra.Command{
		Use:   "delete <volume> <snapshot>",
		Short: "Remove a recovery point",
		Long: longWithJSON(`Removes one recovery point of a volume. The volume and its data stay as they are.

`+confirmHelp("the recovery point"),
			"one object: volume (its name), volume_id, project, snapshot, deleted (true)."),
		Example: `  heroctl volumes snapshots delete data snap-1 --project app
  heroctl volumes snapshots delete data snap-1 --project app --yes`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			retry := fmt.Sprintf("heroctl volumes snapshots delete %s %s --project %s --yes", args[0], args[1], projectName)
			noTerminal := fmt.Errorf("removing recovery point %q of volume %q in project %q needs confirmation and there is no terminal to ask on; to remove it, run: %s", args[1], args[0], projectName, retry)
			if err := confirmRefusal(cmd, yes(), noTerminal, retry); err != nil {
				return err
			}
			project, vol, err := findVolume(ctx, deps, projectName, args[0])
			if err != nil {
				return err
			}
			ok, err := confirmDestructiveWith(cmd, yes(), fmt.Sprintf("Remove recovery point %q of volume %q?", args[1], vol.Name), noTerminal, retry)
			if err != nil || !ok {
				return err
			}
			if err := deps.Client.DeleteSnapshot(ctx, project.ID, vol.ID, args[1]); err != nil {
				return fmt.Errorf("delete snapshot: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, snapshotDeletedJSON{Volume: vol.Name, VolumeID: vol.ID, Project: projectName, Snapshot: args[1], Deleted: true})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Recovery point %q removed.\n", args[1])
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	yes = yesFlag(cmd, true)
	return markJSON(cmd)
}

func snapshotsRestoreCmd(deps *Deps) *cobra.Command {
	var projectName string
	var yes func() bool
	cmd := &cobra.Command{
		Use:   "restore <volume> <snapshot>",
		Short: "Roll a volume back to a recovery point (discards everything written since)",
		Long: longWithJSON(`Rolls a volume back to one of its recovery points. Everything written since is
discarded and there is no undo.

`+confirmHelp("what is lost"),
			"one object: volume (its name), volume_id, project, snapshot, restored (true)."),
		Example: `  heroctl volumes snapshots restore data snap-1 --project app
  heroctl volumes snapshots restore data snap-1 --project app --yes`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			retry := fmt.Sprintf("heroctl volumes snapshots restore %s %s --project %s --yes", args[0], args[1], projectName)
			noTerminal := fmt.Errorf("rolling volume %q in project %q back to %q needs confirmation and there is no terminal to ask on; to restore it, run: %s", args[0], projectName, args[1], retry)
			if err := confirmRefusal(cmd, yes(), noTerminal, retry); err != nil {
				return err
			}
			project, vol, err := findVolume(ctx, deps, projectName, args[0])
			if err != nil {
				return err
			}
			// Not refused here on the volume's status: a stopped deployment keeps its
			// volume reserved ("attached"), and the server alone knows whether
			// anything still runs or holds the disk. Its answer names the reason.
			ok, err := confirmDestructiveWith(cmd, yes(), fmt.Sprintf(
				"Roll volume %q back to %q? Everything written since is discarded and there is no undo.", vol.Name, args[1]), noTerminal, retry)
			if err != nil || !ok {
				return err
			}
			if err := deps.Client.RestoreSnapshot(ctx, project.ID, vol.ID, args[1]); err != nil {
				return fmt.Errorf("restore snapshot: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, snapshotRestoredJSON{Volume: vol.Name, VolumeID: vol.ID, Project: projectName, Snapshot: args[1], Restored: true})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Volume %q restored to %q.\n", vol.Name, args[1])
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	yes = yesFlag(cmd, true)
	return markJSON(cmd)
}

func snapshotsScheduleCmd(deps *Deps) *cobra.Command {
	var (
		projectName string
		hour, keep  int
		off, on     bool
	)
	cmd := &cobra.Command{
		Use:   "schedule <volume>",
		Short: "Show or set the automatic daily snapshot (--at, --keep, --off)",
		Long: longWithJSON(`Without flags, shows the volume's automatic-snapshot schedule.

  heroctl volumes snapshots schedule data --project app --at 3 --keep 10
  heroctl volumes snapshots schedule data --project app --off

--at is the hour in UTC (0-23); --keep is how many automatic ones to keep (1-14).
Recovery points you took yourself are never removed by the schedule.`,
			`one object, for showing and setting alike: volume (its name), volume_id, project, configured,
enabled, hour_utc, keep, last_run_at, last_status, last_error (null when there was no automatic run, or no error).`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if off && (cmd.Flags().Changed("at") || cmd.Flags().Changed("keep") || on) {
				return fmt.Errorf("--off cannot be combined with --at, --keep or --on")
			}
			project, vol, err := findVolume(ctx, deps, projectName, args[0])
			if err != nil {
				return err
			}

			var pol *client.SnapshotPolicy
			if cmd.Flags().Changed("at") || cmd.Flags().Changed("keep") || off || on {
				req := client.SnapshotPolicyRequest{}
				enabled := !off
				req.Enabled = &enabled
				if cmd.Flags().Changed("at") {
					req.HourUTC = &hour
				}
				if cmd.Flags().Changed("keep") {
					req.Keep = &keep
				}
				pol, err = deps.Client.PutSnapshotPolicy(ctx, project.ID, vol.ID, req)
				if err != nil {
					return fmt.Errorf("save schedule: %w", err)
				}
			} else {
				pol, err = deps.Client.GetSnapshotPolicy(ctx, project.ID, vol.ID)
				if err != nil {
					return fmt.Errorf("read schedule: %w", err)
				}
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, snapshotPolicyJSON{
					Volume: vol.Name, VolumeID: vol.ID, Project: projectName, Configured: pol.Configured, Enabled: pol.Enabled,
					HourUTC: pol.HourUTC, Keep: pol.Keep, LastRunAt: nonEmpty(pol.LastRunAt), LastStatus: nonEmpty(pol.LastStatus),
					LastError: nonEmpty(pol.LastError),
				})
			}
			printPolicy(cmd.OutOrStdout(), vol.Name, pol)
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	cmd.Flags().IntVar(&hour, "at", 2, "Hour of the day in UTC (0-23)")
	cmd.Flags().IntVar(&keep, "keep", 7, "How many automatic recovery points to keep (1-14)")
	cmd.Flags().BoolVar(&off, "off", false, "Turn automatic snapshots off (existing ones stay)")
	cmd.Flags().BoolVar(&on, "on", false, "Turn automatic snapshots on with the current or default settings")
	return markJSON(cmd)
}

// nonEmpty is s, or nil when it is nil or empty.
func nonEmpty(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}

func printPolicy(w io.Writer, volume string, p *client.SnapshotPolicy) {
	if !p.Enabled {
		_, _ = fmt.Fprintf(w, "Volume %q: automatic snapshots are off.\n", volume)
		return
	}
	_, _ = fmt.Fprintf(w, "Volume %q: a recovery point every day at %02d:00 UTC, newest %d kept.\n", volume, p.HourUTC, p.Keep)
	if p.LastStatus != nil && *p.LastStatus == "error" {
		reason := "no reason given"
		if p.LastError != nil {
			reason = *p.LastError
		}
		_, _ = fmt.Fprintf(w, "The last automatic run failed: %s (retried shortly).\n", reason)
	} else if p.LastRunAt != nil {
		_, _ = fmt.Fprintf(w, "Last automatic run: %s\n", *p.LastRunAt)
	}
}
