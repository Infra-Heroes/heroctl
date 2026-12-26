package cmd

import (
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func volumesCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "volumes",
		Short: "Manage volumes (persistent block storage) for a project",
	}

	cmd.AddCommand(
		volumesCreateCmd(deps),
		volumesListCmd(deps),
		volumesDestroyCmd(deps),
		volumesResizeCmd(deps),
		volumesSnapshotsCmd(deps),
		volumesLsCmd(deps),
		volumesCpCmd(deps),
		volumesRmCmd(deps),
	)

	return cmd
}

func volumesCreateCmd(deps *Deps) *cobra.Command {
	var (
		projectName string
		sizeGB      int
	)

	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a new volume for a project",
		Long:  longWithJSON("Create a new volume for a project.", volumeJSONHelp+" It also has project."),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			name := args[0]

			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}

			vol, err := deps.Client.CreateVolume(ctx, project.ID, client.CreateVolumeRequest{
				Name:   name,
				SizeGB: sizeGB,
			})
			if err != nil {
				return fmt.Errorf("create volume: %w", err)
			}

			if jsonMode(cmd) {
				return writeJSON(cmd, volumeCreatedJSON{volumeJSON: newVolumeJSON(*vol), Project: projectName})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Volume %q created (%d GB) — ID: %s\n", vol.Name, vol.SizeGB, vol.ID)
			return nil
		},
	}

	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	cmd.Flags().IntVar(&sizeGB, "size", 0, "Volume size in gigabytes (required)")
	_ = cmd.MarkFlagRequired("size")

	return markJSON(cmd)
}

// volumeJSONHelp names the fields of a volume in the help of volumes create and list.
const volumeJSONHelp = `one object: volume_id, name, size_gb, status, attached_deployment_id (null when
free), mount_path (null when free), created_at.`

func volumesListCmd(deps *Deps) *cobra.Command {
	var projectName string

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List all volumes for a project",
		Long: longWithJSON("List all volumes for a project.",
			"an array (empty: []), one object per volume: volume_id, name, size_gb, status, attached_deployment_id (null when\nfree), mount_path (null when free), created_at."),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()

			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}

			vols, err := deps.Client.ListVolumes(ctx, project.ID)
			if err != nil {
				return fmt.Errorf("list volumes: %w", err)
			}

			if jsonMode(cmd) {
				rows := make([]volumeJSON, 0, len(vols))
				for _, v := range vols {
					rows = append(rows, newVolumeJSON(v))
				}
				return writeJSON(cmd, rows)
			}

			if len(vols) == 0 {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "No volumes. Create one with: heroctl volumes create <name> --size <gb> --project %s\n", projectName)
				return nil
			}

			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "NAME\tSIZE\tSTATUS\tATTACHED TO\tCREATED")
			for _, v := range vols {
				attachedTo := "-"
				if v.AttachedDeploymentID != nil {
					attachedTo = *v.AttachedDeploymentID
				}
				_, _ = fmt.Fprintf(w, "%s\t%d GB\t%s\t%s\t%s\n",
					v.Name, v.SizeGB, v.Status, attachedTo, v.CreatedAt)
			}
			return w.Flush()
		},
	}

	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")

	return markJSON(cmd)
}

func volumesDestroyCmd(deps *Deps) *cobra.Command {
	var projectName string
	var yes func() bool
	var permanent *bool

	cmd := &cobra.Command{
		Use:   "destroy <name>",
		Short: "Delete a volume (it can be restored for 7 days)",
		Long: longWithJSON("Deletes a volume with everything on it and its snapshots. Billing stops at once.\n"+trashHelp(trashTime)+"\n\n"+confirmHelp("the volume and its size"),
			"one object: volume_id, name, project, destroyed (true), trash_until (null when it was final)."),
		Example: `  heroctl volumes destroy data --project app
  heroctl volumes destroy data --project app --yes
  heroctl volumes destroy data --project app --permanent`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			name := args[0]
			retry := fmt.Sprintf("heroctl volumes destroy %s --project %s%s", name, projectName, deleteFlags(*permanent))
			noTerminal := fmt.Errorf("destroying volume %q in project %q needs confirmation and there is no terminal to ask on; to destroy it, run: %s", name, projectName, retry)
			if err := confirmRefusal(cmd, yes(), noTerminal, retry); err != nil {
				return err
			}

			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}

			vols, err := deps.Client.ListVolumes(ctx, project.ID)
			if err != nil {
				return fmt.Errorf("list volumes: %w", err)
			}

			var target *client.Volume
			for i := range vols {
				if vols[i].Name == name {
					target = &vols[i]
					break
				}
			}
			if target == nil {
				return fmt.Errorf("volume %q not found in project %q", name, projectName)
			}

			if target.Status == "attached" {
				return fmt.Errorf("volume %q belongs to an app, also while that app is stopped; take it out of the app's hero.toml and deploy, or delete the app (heroctl volumes list --project %s shows which)", name, projectName)
			}

			ok, err := confirmDestructiveWith(cmd, yes(), fmt.Sprintf("Delete volume %q (%d GB)? %s", name, target.SizeGB, undoHint(*permanent, trashTime)), noTerminal, retry)
			if err != nil || !ok {
				return err
			}

			until, err := deps.Client.RemoveVolume(ctx, project.ID, target.ID, *permanent)
			if err != nil {
				return fmt.Errorf("destroy volume: %w", err)
			}

			if jsonMode(cmd) {
				return writeJSON(cmd, volumeDestroyedJSON{VolumeID: target.ID, Name: name, Project: projectName, Destroyed: true, TrashUntil: timeOrNil(until)})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Volume %q destroyed.\n%s", name, restoreHint(until, name, projectName))
			return nil
		},
	}

	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	yes = yesFlag(cmd, true)
	permanent = permanentFlag(cmd)

	return markJSON(cmd)
}

func volumesResizeCmd(deps *Deps) *cobra.Command {
	var projectName string
	var size int
	cmd := &cobra.Command{
		Use:   "resize <name>",
		Short: "Make a volume larger",
		Long: longWithJSON(`Grows a volume to the given size in GB. A volume can only be made larger, never
smaller: shrinking would cut off whatever is written past the new end. The
filesystem on it grows with it when the volume is next mounted.`,
			`one object: volume_id, name, project, old_size_gb, size_gb, changed. changed is false, and nothing
is sent, when the volume already has that size.`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			project, vol, err := findVolume(ctx, deps, projectName, args[0])
			if err != nil {
				return err
			}
			if size <= 0 {
				return fmt.Errorf("--size must be above 0")
			}
			if size < vol.SizeGB {
				return fmt.Errorf("volume %q is %d GB; a volume cannot be made smaller (asked for %d GB)", vol.Name, vol.SizeGB, size)
			}
			result := volumeResizedJSON{VolumeID: vol.ID, Name: vol.Name, Project: projectName, OldSizeGB: vol.SizeGB, SizeGB: size}
			if size == vol.SizeGB {
				if jsonMode(cmd) {
					return writeJSON(cmd, result)
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Volume %q is already %d GB.\n", vol.Name, vol.SizeGB)
				return nil
			}
			if err := deps.Client.ResizeVolume(ctx, project.ID, vol.ID, size); err != nil {
				return fmt.Errorf("resize volume: %w", err)
			}
			if jsonMode(cmd) {
				result.Changed = true
				return writeJSON(cmd, result)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Volume %q grown from %d GB to %d GB.\n", vol.Name, vol.SizeGB, size)
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	cmd.Flags().IntVar(&size, "size", 0, "New size in GB (required)")
	_ = cmd.MarkFlagRequired("size")
	return markJSON(cmd)
}
