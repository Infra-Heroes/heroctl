package cmd

import (
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/workspace"
)

// workspaceCmd manages named contexts: a server, a login and a default project.
func workspaceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "workspace",
		Aliases: []string{"ws"},
		Short:   "Switch between logins, servers and default projects",
		Long: `A workspace is a named context: which server heroctl talks to, which login it
uses, and which project a command uses when --project is not given.

  heroctl workspace create acme --project shop     # a second login, project "shop"
  heroctl workspace use acme && heroctl login       # switch to it and sign in
  heroctl deployments list                          # runs in acme / shop
  heroctl --workspace default deployments list      # one command in another one

HERO_WORKSPACE selects one for a whole shell or CI job. The login you had before
workspaces existed is the workspace "default".`,
	}
	cmd.AddCommand(workspaceListCmd(), workspaceCreateCmd(), workspaceUseCmd(),
		workspaceCurrentCmd(), workspaceSetCmd(), workspaceDeleteCmd())
	return cmd
}

// workspaceHasLogin says whether the workspace has a login on this machine.
// A name that is not a valid workspace name (it may come from the command line) has none.
func workspaceHasLogin(name string) bool {
	if name != workspace.Default && workspace.ValidName(name) != nil {
		return false
	}
	p, err := workspace.TokenFile(name)
	if err != nil {
		return false
	}
	_, err = os.Stat(p) // #nosec G703 -- a valid workspace name has no path separators
	return err == nil
}

// activeWorkspaceName is the name of the workspace in use, empty if it does not exist.
func activeWorkspaceName(f *workspace.File) string {
	name, _, err := f.Active(os.Getenv("HERO_WORKSPACE"))
	if err != nil {
		return ""
	}
	return name
}

// workspaceResult is the --json result of the commands that show one workspace.
func workspaceResult(f *workspace.File, name string) workspaceJSON {
	return newWorkspaceJSON(name, activeWorkspaceName(f), f.Workspaces[name])
}

func workspaceListCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List workspaces; the active one is marked",
		RunE: func(cmd *cobra.Command, _ []string) error {
			f, err := workspace.Load()
			if err != nil {
				return err
			}
			active := activeWorkspaceName(f)
			if jsonMode(cmd) {
				items := make([]workspaceJSON, 0, len(f.Workspaces))
				for _, n := range f.Names() {
					items = append(items, newWorkspaceJSON(n, active, f.Workspaces[n]))
				}
				return writeJSON(cmd, items)
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "\tNAME\tPROJECT\tSERVER\tLOGIN")
			for _, n := range f.Names() {
				ws := f.Workspaces[n]
				mark := ""
				if n == active {
					mark = "*"
				}
				login := "no"
				if workspaceHasLogin(n) {
					login = "yes"
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", mark, n, orDash(ws.Project), orDash(ws.Server), login)
			}
			return w.Flush()
		},
	}
	return withJSON(cmd, "an array, one object per workspace: name, active, project and server (null: none, the built-in server), login\n"+
		"(whether it has a login on this machine).")
}

func workspaceCreateCmd() *cobra.Command {
	var ws workspace.Workspace
	var use bool
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a workspace (then: heroctl workspace use NAME && heroctl login)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if err := workspace.ValidName(name); err != nil {
				return err
			}
			f, err := workspace.Load()
			if err != nil {
				return err
			}
			if _, ok := f.Workspaces[name]; ok {
				return fmt.Errorf("workspace %q exists already", name)
			}
			f.Workspaces[name] = ws
			if use {
				f.Current = name
			}
			if err := f.Save(); err != nil {
				return err
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, workspaceResult(f, name))
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Created workspace %q.", name)
			if use {
				_, _ = fmt.Fprint(cmd.OutOrStdout(), " It is active; sign in with: heroctl login")
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout())
			return nil
		},
	}
	cmd.Flags().StringVar(&ws.Project, "project", "", "Project used when a command is not given --project")
	cmd.Flags().StringVar(&ws.Server, "server", "", "hero-api URL (default: the built-in one)")
	cmd.Flags().BoolVar(&use, "use", false, "Make it the active workspace")
	return withJSON(cmd, "one object, the new workspace: "+workspaceFields)
}

func workspaceUseCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "use <name>",
		Short: "Make a workspace the active one",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := workspace.Load()
			if err != nil {
				return err
			}
			if _, ok := f.Workspaces[args[0]]; !ok {
				return fmt.Errorf("workspace %q does not exist (heroctl workspace list)", args[0])
			}
			f.Current = args[0]
			if err := f.Save(); err != nil {
				return err
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, workspaceResult(f, args[0]))
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Now using workspace %q.\n", args[0])
			return nil
		},
	}
	return withJSON(cmd, "one object, the workspace now in use: "+workspaceFields)
}

func workspaceCurrentCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "current",
		Short: "Print the active workspace",
		RunE: func(cmd *cobra.Command, _ []string) error {
			f, err := workspace.Load()
			if err != nil {
				return err
			}
			name, ws, err := f.Active(os.Getenv("HERO_WORKSPACE"))
			if err != nil {
				return err
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, newWorkspaceJSON(name, name, ws))
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s (project %s, server %s)\n", name, orDash(ws.Project), orDash(ws.Server))
			return nil
		},
	}
	return withJSON(cmd, "one object, the workspace in use: "+workspaceFields)
}

func workspaceSetCmd() *cobra.Command {
	var project, server string
	cmd := &cobra.Command{
		Use:   "set <name>",
		Short: "Change a workspace's default project or server",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := workspace.Load()
			if err != nil {
				return err
			}
			ws, ok := f.Workspaces[args[0]]
			if !ok {
				return fmt.Errorf("workspace %q does not exist", args[0])
			}
			if cmd.Flags().Changed("project") {
				ws.Project = project
			}
			if cmd.Flags().Changed("server") {
				ws.Server = server
			}
			f.Workspaces[args[0]] = ws
			if err := f.Save(); err != nil {
				return err
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, workspaceResult(f, args[0]))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Default project (empty clears it)")
	cmd.Flags().StringVar(&server, "server", "", "hero-api URL (empty: the built-in one)")
	return withJSON(cmd, "one object, the workspace as changed: "+workspaceFields+" Without --json the command prints nothing.")
}

func workspaceDeleteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a workspace and its login",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if name == workspace.Default {
				return fmt.Errorf("the default workspace cannot be deleted")
			}
			f, err := workspace.Load()
			if err != nil {
				return err
			}
			if _, ok := f.Workspaces[name]; !ok {
				return fmt.Errorf("workspace %q does not exist", name)
			}
			delete(f.Workspaces, name)
			if f.Current == name {
				f.Current = ""
			}
			if err := f.Save(); err != nil {
				return err
			}
			if p, err := workspace.TokenFile(name); err == nil {
				_ = os.Remove(p)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, workspaceDeletedJSON{Name: name, Deleted: true})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Deleted workspace %q.\n", name)
			return nil
		},
	}
	return withJSON(cmd, "one object: name, deleted (true). The workspace's login on this machine is deleted with it.")
}

// workspaceFields describes one workspace in the --json help of the workspace commands.
const workspaceFields = "name, active, project and server (null: none, the built-in\nserver), login (whether it has a login on this machine)."

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
