package cmd

import (
	"fmt"
	"os"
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

			fmt.Printf("Volume %q created (%d GB) — ID: %s\n", vol.Name, vol.SizeGB, vol.ID)
			return nil
		},
	}

	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	cmd.Flags().IntVar(&sizeGB, "size", 0, "Volume size in gigabytes (required)")
	_ = cmd.MarkFlagRequired("size")

	return cmd
}

func volumesListCmd(deps *Deps) *cobra.Command {
	var projectName string

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List all volumes for a project",
		Args:  cobra.NoArgs,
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

			if len(vols) == 0 {
				fmt.Printf("No volumes. Create one with: heroctl volumes create <name> --size <gb> --project %s\n", projectName)
				return nil
			}

			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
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

	return cmd
}

func volumesDestroyCmd(deps *Deps) *cobra.Command {
	var projectName string
	var yes func() bool

	cmd := &cobra.Command{
		Use:   "destroy <name>",
		Short: "Destroy a volume (permanently deletes the block device)",
		Long: `Destroys a volume: its block device and everything on it. This cannot be undone.

` + confirmHelp("the volume and its size"),
		Example: `  heroctl volumes destroy data --project app
  heroctl volumes destroy data --project app --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			name := args[0]
			retry := fmt.Sprintf("heroctl volumes destroy %s --project %s --yes", name, projectName)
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
				return fmt.Errorf("volume %q is attached to a deployment — stop the deployment first", name)
			}

			ok, err := confirmDestructiveWith(cmd, yes(), fmt.Sprintf("Are you sure you want to permanently destroy volume %q (%d GB)?", name, target.SizeGB), noTerminal, retry)
			if err != nil || !ok {
				return err
			}

			if err := deps.Client.DeleteVolume(ctx, project.ID, target.ID); err != nil {
				return fmt.Errorf("destroy volume: %w", err)
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Volume %q destroyed.\n", name)
			return nil
		},
	}

	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	yes = yesFlag(cmd, true)

	return cmd
}

func volumesResizeCmd(deps *Deps) *cobra.Command {
	var projectName string
	var size int
	cmd := &cobra.Command{
		Use:   "resize <name>",
		Short: "Make a volume larger",
		Long: `Grows a volume to the given size in GB. A volume can only be made larger, never
smaller: shrinking would cut off whatever is written past the new end. The
filesystem on it grows with it when the volume is next mounted.`,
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
			if size == vol.SizeGB {
				fmt.Printf("Volume %q is already %d GB.\n", vol.Name, vol.SizeGB)
				return nil
			}
			if err := deps.Client.ResizeVolume(ctx, project.ID, vol.ID, size); err != nil {
				return fmt.Errorf("resize volume: %w", err)
			}
			fmt.Printf("Volume %q grown from %d GB to %d GB.\n", vol.Name, vol.SizeGB, size)
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	cmd.Flags().IntVar(&size, "size", 0, "New size in GB (required)")
	_ = cmd.MarkFlagRequired("size")
	return cmd
}
