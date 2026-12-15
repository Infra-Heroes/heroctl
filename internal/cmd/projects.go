package cmd

import (
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

func projectsCmd(deps *Deps) *cobra.Command {
	const listResult = "an array, one object per project: project_id, name, created_at."
	cmd := &cobra.Command{
		Use:   "projects",
		Short: "Manage projects",
		RunE: func(cmd *cobra.Command, args []string) error {
			return listProjects(cmd, deps)
		},
	}
	withJSON(cmd, "without a subcommand, what \"projects list\" prints: "+listResult)

	list := withJSON(&cobra.Command{
		Use:   "list",
		Short: "List projects",
		RunE: func(cmd *cobra.Command, args []string) error {
			return listProjects(cmd, deps)
		},
	}, listResult)

	create := withJSON(&cobra.Command{
		Use:   "create <name>",
		Short: "Create a project (provisions overlay network)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := deps.Client.CreateProject(cmd.Context(), args[0])
			if err != nil {
				return fmt.Errorf("create project: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, newProjectJSON(*p))
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Project %q created (ID: %s)\n", p.Name, p.ID)
			return nil
		},
	}, "one object: project_id, name, created_at.")

	get := withJSON(&cobra.Command{
		Use:   "get <name>",
		Short: "Get a project by name",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := resolveProject(cmd.Context(), deps, args[0])
			if err != nil {
				return err
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, newProjectJSON(*p))
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Name:      %s\n", p.Name)
			_, _ = fmt.Fprintf(out, "ID:        %s\n", p.ID)
			_, _ = fmt.Fprintf(out, "Created:   %s\n", p.CreatedAt)
			return nil
		},
	}, "one object: project_id, name, created_at.")

	var deleteYes func() bool
	del := withJSON(&cobra.Command{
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
			if jsonMode(cmd) {
				return writeJSON(cmd, projectDeletedJSON{ProjectID: p.ID, Name: p.Name, Deleted: true})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Project %q deleted.\n", p.Name)
			return nil
		},
	}, "one object: project_id, name, deleted (true). Without --yes it refuses, before anything is sent.")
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

	list := withJSON(&cobra.Command{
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
			if jsonMode(cmd) {
				items := make([]projectMemberJSON, 0, len(members))
				for _, m := range members {
					items = append(items, projectMemberJSON{PrincipalID: m.PrincipalID, PrincipalType: m.PrincipalType, Role: m.Role, CreatedAt: strOrNil(m.CreatedAt)})
				}
				return writeJSON(cmd, items)
			}
			out := cmd.OutOrStdout()
			if len(members) == 0 {
				_, _ = fmt.Fprintln(out, "No explicit project members (owner/admin have implicit access).")
				return nil
			}
			_, _ = fmt.Fprintf(out, "%-42s  %-8s\n", "PRINCIPAL ID", "ROLE")
			for _, m := range members {
				_, _ = fmt.Fprintf(out, "%-42s  %-8s\n", m.PrincipalID, m.Role)
			}
			return nil
		},
	}, "an array, one object per explicit project member: principal_id, principal_type, role, created_at.")

	var role string
	add := withJSON(&cobra.Command{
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
			if jsonMode(cmd) {
				return writeJSON(cmd, projectMemberSetJSON{ProjectID: p.ID, Project: p.Name, PrincipalID: args[1], Role: role})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Member %s added to project %q with role %s.\n", args[1], p.Name, role)
			return nil
		},
	}, "one object: project_id, project (its name), principal_id, role.")
	add.Flags().StringVar(&role, "role", "viewer", "Project role: 'editor' or 'viewer'")

	remove := withJSON(&cobra.Command{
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
			if jsonMode(cmd) {
				return writeJSON(cmd, projectMemberRemovedJSON{ProjectID: p.ID, Project: p.Name, PrincipalID: args[1], Removed: true})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Member %s removed from project %q.\n", args[1], p.Name)
			return nil
		},
	}, "one object: project_id, project (its name), principal_id, removed (true).")

	cmd.AddCommand(list, add, remove)
	return cmd
}

func listProjects(cmd *cobra.Command, deps *Deps) error {
	projects, err := deps.Client.ListProjects(cmd.Context())
	if err != nil {
		return fmt.Errorf("list projects: %w", err)
	}
	if jsonMode(cmd) {
		items := make([]projectJSON, 0, len(projects))
		for _, p := range projects {
			items = append(items, newProjectJSON(p))
		}
		return writeJSON(cmd, items)
	}
	if len(projects) == 0 {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No projects. Create one with: heroctl projects create <name>")
		return nil
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "ID\tNAME\tCREATED")
	for _, p := range projects {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", p.ID, p.Name, p.CreatedAt)
	}
	return w.Flush()
}
