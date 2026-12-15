package cmd

import (
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

func projectsCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "projects",
		Short: "Manage projects",
		RunE: func(cmd *cobra.Command, args []string) error {
			return listProjects(cmd, deps)
		},
	}

	list := &cobra.Command{
		Use:   "list",
		Short: "List projects",
		RunE: func(cmd *cobra.Command, args []string) error {
			return listProjects(cmd, deps)
		},
	}

	create := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a project (provisions overlay network)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := deps.Client.CreateProject(cmd.Context(), args[0])
			if err != nil {
				return fmt.Errorf("create project: %w", err)
			}
			fmt.Printf("Project %q created (ID: %s)\n", p.Name, p.ID)
			return nil
		},
	}

	get := &cobra.Command{
		Use:   "get <name>",
		Short: "Get a project by name",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := resolveProject(cmd.Context(), deps, args[0])
			if err != nil {
				return err
			}
			fmt.Printf("Name:      %s\n", p.Name)
			fmt.Printf("ID:        %s\n", p.ID)
			fmt.Printf("Created:   %s\n", p.CreatedAt)
			return nil
		},
	}

	var deleteYes func() bool
	del := &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a project by name",
		Long: `Deletes a project with everything in it: it stops and removes all of its apps and
deletes their history, its secrets and its project tokens. This cannot be undone.
A project that still has volumes cannot be deleted: remove them first with
"heroctl volumes destroy", otherwise the server would stop its apps and then refuse.

` + confirmHelp("the project and what goes with it"),
		Example: `  heroctl projects delete shop
  heroctl projects delete shop --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			retry := fmt.Sprintf("heroctl projects delete %s --yes", args[0])
			noTerminal := fmt.Errorf("deleting project %q needs confirmation and there is no terminal to ask on; to delete it, run: %s", args[0], retry)
			if err := confirmRefusal(cmd, deleteYes(), noTerminal, retry); err != nil {
				return err
			}
			p, err := resolveProject(ctx, deps, args[0])
			if err != nil {
				return err
			}
			// hero-api stops every app of the project before the row delete, which a
			// volume refuses: the apps would be down and the project still there.
			vols, err := deps.Client.ListVolumes(ctx, p.ID)
			if err != nil {
				return fmt.Errorf("list volumes: %w", err)
			}
			if len(vols) > 0 {
				names := make([]string, len(vols))
				for i, v := range vols {
					names[i] = v.Name
				}
				return fmt.Errorf("project %q still has %d volume(s) (%s); a project with volumes cannot be deleted, and the server would stop its apps before refusing. Remove them first: heroctl volumes destroy <name> --project %s",
					p.Name, len(vols), strings.Join(names, ", "), p.Name)
			}
			prompt := fmt.Sprintf("Delete project %q with everything in it? This stops and removes all of its apps and deletes their history, its secrets and its project tokens; it cannot be undone.", p.Name)
			ok, err := confirmDestructiveWith(cmd, deleteYes(), prompt, noTerminal, retry)
			if err != nil || !ok {
				return err
			}
			if err := deps.Client.DeleteProject(ctx, p.ID); err != nil {
				return fmt.Errorf("delete project: %w", err)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Project %q deleted.\n", p.Name)
			return nil
		},
	}
	deleteYes = yesFlag(del, false)

	projectMembersCmd := projectsMembersCmd(deps)
	cmd.AddCommand(list, create, get, del, projectMembersCmd)
	return cmd
}

func projectsMembersCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "members",
		Short: "Manage project-level members",
	}

	list := &cobra.Command{
		Use:   "list <project-name>",
		Short: "List members of a project",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := resolveProject(cmd.Context(), deps, args[0])
			if err != nil {
				return err
			}
			members, err := deps.Client.ListProjectMembers(cmd.Context(), p.ID)
			if err != nil {
				return err
			}
			if len(members) == 0 {
				fmt.Println("No explicit project members (owner/admin have implicit access).")
				return nil
			}
			fmt.Printf("%-42s  %-8s\n", "PRINCIPAL ID", "ROLE")
			for _, m := range members {
				fmt.Printf("%-42s  %-8s\n", m.PrincipalID, m.Role)
			}
			return nil
		},
	}

	var role string
	add := &cobra.Command{
		Use:   "add <project-name> <principalID>",
		Short: "Add or update a project member",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := resolveProject(cmd.Context(), deps, args[0])
			if err != nil {
				return err
			}
			if err := deps.Client.UpsertProjectMember(cmd.Context(), p.ID, args[1], role); err != nil {
				return err
			}
			fmt.Printf("Member %s added to project %q with role %s.\n", args[1], p.Name, role)
			return nil
		},
	}
	add.Flags().StringVar(&role, "role", "viewer", "Project role: 'editor' or 'viewer'")

	remove := &cobra.Command{
		Use:   "remove <project-name> <principalID>",
		Short: "Remove a project member",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := resolveProject(cmd.Context(), deps, args[0])
			if err != nil {
				return err
			}
			if err := deps.Client.RemoveProjectMember(cmd.Context(), p.ID, args[1]); err != nil {
				return err
			}
			fmt.Printf("Member %s removed from project %q.\n", args[1], p.Name)
			return nil
		},
	}

	cmd.AddCommand(list, add, remove)
	return cmd
}

func listProjects(cmd *cobra.Command, deps *Deps) error {
	projects, err := deps.Client.ListProjects(cmd.Context())
	if err != nil {
		return fmt.Errorf("list projects: %w", err)
	}
	if len(projects) == 0 {
		fmt.Println("No projects. Create one with: heroctl projects create <name>")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "ID\tNAME\tCREATED")
	for _, p := range projects {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", p.ID, p.Name, p.CreatedAt)
	}
	return w.Flush()
}
