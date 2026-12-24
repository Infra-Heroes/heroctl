package cmd

import (
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func imagesCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "images",
		Aliases: []string{"image"},
		Short:   "List and delete the images pushed for a project",
		Long: `Every "heroctl deploy" that builds pushes an image for the project and leaves the older ones
in the registry. These commands show them and delete the ones no app needs.`,
	}
	cmd.AddCommand(imagesListCmd(deps), imagesDeleteCmd(deps))
	return cmd
}

// imageJSON is one image, as images list shows it.
type imageJSON struct {
	Tag         string   `json:"tag"`
	Digest      *string  `json:"digest"`
	SizeBytes   int64    `json:"size_bytes"`
	CreatedAt   *string  `json:"created_at"`
	UsedBy      []string `json:"used_by"`
	RollbackFor []string `json:"rollback_for"`
}

type imageDeletedJSON struct {
	Tag     string `json:"tag"`
	Project string `json:"project"`
	Deleted bool   `json:"deleted"`
}

func imagesListCmd(deps *Deps) *cobra.Command {
	var projectName string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the images pushed for a project, newest first",
		Long: longWithJSON(`List the images pushed for a project, newest first. IN USE names the apps that need an image:
they run it, are stopped on it, have it staged, or changed from it less than an hour ago. ROLLBACK names
the apps that have it in their history. SIZE is compressed; images share layers.`,
			`an array (empty: []), one object per image: tag, digest (null when it cannot be read), size_bytes,
created_at (null when the image does not say), used_by, rollback_for.`),
		Example: "  heroctl images list --project app",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			project, err := resolveProject(cmd.Context(), deps, projectName)
			if err != nil {
				return err
			}
			images, err := deps.Client.ListImages(cmd.Context(), project.ID)
			if err != nil {
				return fmt.Errorf("list images: %w", err)
			}
			if jsonMode(cmd) {
				rows := make([]imageJSON, 0, len(images))
				for _, i := range images {
					rows = append(rows, imageJSON{
						Tag: i.Tag, Digest: strOrNil(i.Digest), SizeBytes: i.SizeBytes, CreatedAt: i.CreatedAt,
						UsedBy: append([]string{}, i.UsedBy...), RollbackFor: append([]string{}, i.RollbackFor...),
					})
				}
				return writeJSON(cmd, rows)
			}
			if len(images) == 0 {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "No images in project %q.\n", projectName)
				return nil
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "TAG\tSIZE\tCREATED\tIN USE\tROLLBACK")
			for _, i := range images {
				created := "-"
				if i.CreatedAt != nil {
					created = *i.CreatedAt
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", i.Tag, humanBytes(float64(i.SizeBytes)), created, namesOrDash(i.UsedBy), namesOrDash(i.RollbackFor))
			}
			return w.Flush()
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	return markJSON(cmd)
}

func namesOrDash(names []string) string {
	if len(names) == 0 {
		return "-"
	}
	return strings.Join(names, ", ")
}

func imagesDeleteCmd(deps *Deps) *cobra.Command {
	var projectName string
	var yes func() bool
	cmd := &cobra.Command{
		Use:   "delete <tag>",
		Short: "Delete an image from the registry",
		Long: longWithJSON(`Deletes an image, named by its tag as "heroctl images list" shows it. This cannot be undone. An
image that an app needs is refused; an app that only has it in its history can no longer be rolled back to it.

`+confirmHelp("the image and the apps that lose a rollback"), "one object: tag, project, deleted (true)."),
		Example: `  heroctl images delete 9a21be8 --project app
  heroctl images delete 9a21be8 --project app --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, tag := cmd.Context(), args[0]
			retry := fmt.Sprintf("heroctl images delete %s --project %s --yes", tag, projectName)
			noTerminal := fmt.Errorf("deleting image %q in project %q needs confirmation and there is no terminal to ask on; to delete it, run: %s", tag, projectName, retry)
			if err := confirmRefusal(cmd, yes(), noTerminal, retry); err != nil {
				return err
			}
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			images, err := deps.Client.ListImages(ctx, project.ID)
			if err != nil {
				return fmt.Errorf("list images: %w", err)
			}
			at := slices.IndexFunc(images, func(i client.Image) bool { return i.Tag == tag })
			if at < 0 {
				return fmt.Errorf("image %q not found in project %q; see: heroctl images list --project %s", tag, projectName, projectName)
			}
			if used := images[at].UsedBy; len(used) > 0 {
				return fmt.Errorf("image %q is in use by %s; deploy another image or delete the app first", tag, strings.Join(used, ", "))
			}
			question := fmt.Sprintf("Permanently delete image %q (%s) from project %q?", tag, humanBytes(float64(images[at].SizeBytes)), projectName)
			if apps := images[at].RollbackFor; len(apps) > 0 {
				question += fmt.Sprintf(" No rollback to it any more: %s.", strings.Join(apps, ", "))
			}
			ok, err := confirmDestructiveWith(cmd, yes(), question, noTerminal, retry)
			if err != nil || !ok {
				return err
			}
			if err := deps.Client.DeleteImage(ctx, project.ID, tag); err != nil {
				return fmt.Errorf("delete image: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, imageDeletedJSON{Tag: tag, Project: projectName, Deleted: true})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Image %q deleted.\n", tag)
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	yes = yesFlag(cmd, false)
	return markJSON(cmd)
}
