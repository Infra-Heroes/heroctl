package cmd

import (
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func deploymentsCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "deployments",
		Short: "Manage deployments",
	}

	cmd.AddCommand(deploymentsListCmd(deps), deploymentsGetCmd(deps), deploymentsWaitCmd(deps), deploymentsStopCmd(deps), deploymentsDeleteCmd(deps), deploymentsStartCmd(deps), deploymentsRestartCmd(deps), deploymentsUpdateCmd(deps), consoleAccessCmd(deps), deploymentsScheduleCmd(deps), deploymentsRevisionsCmd(deps), deploymentsRollbackCmd(deps),
		deploymentsMetricsCmd(deps), deploymentsRequestsCmd(deps), deploymentsAutoscaleCmd(deps), deploymentsEventsCmd(deps), deploymentsAlertsCmd(deps), deploymentsEnvCmd(deps),
		deploymentsStagedCmd(deps),
		deploymentsDecideCmd(deps, "promote", "Make the staged version production; the old one stops", "%s: the staged version is now production."),
		deploymentsDecideCmd(deps, "discard", "Stop the staged version; production stays as it is", "%s: the staged version is discarded; production is unchanged."))
	return cmd
}

func deploymentsListCmd(deps *Deps) *cobra.Command {
	var listProject string
	var history bool
	list := &cobra.Command{
		Use:   "list",
		Short: "List the apps of a project",
		Long: `Shows one row per app: the deployment that serves production, or when none does
the latest attempt and its status. An app that was deployed fifty times is one line,
not fifty.

  SERVING  yes when the row is the deployment serving production, no when nothing
           serves and the row is the app's latest attempt (failed, stopped, ...)
  NOTES    what else the app has: a newer attempt that failed while the row shown
           keeps serving, and a staged version waiting beside production

Use "heroctl deployments get <app>" for the details of one app, including the
revision that is live, and --history for every deployment attempt, oldest first
(the list this command used to print).

With --json the result is an array (empty: []), one object per app:

  app_name, deployment_id, status, is_serving, url (https://..., null if private),
  hostname, service_scope, image, cpu, memory_mb, port, replicas, min_replicas,
  max_replicas, created_at, attempt_count
  latest_attempt   {deployment_id, status, image, created_at, updated_at} or null
  staged           {deployment_id, status, image, created_at, next_url} or null

With --history it is one object per attempt, oldest first, with the same per-deployment
fields (not is_serving, attempt_count, latest_attempt, staged).

` + jsonFailureHelp + `

  heroctl deployments list --project my-project
  heroctl deployments list --project my-project --history`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			project, err := resolveProject(cmd.Context(), deps, listProject)
			if err != nil {
				return err
			}
			if history {
				return printDeploymentHistory(cmd, deps, project.ID)
			}
			apps, err := deps.Client.ListApps(cmd.Context(), project.ID)
			if err != nil {
				return fmt.Errorf("list deployments: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, appsJSON(apps))
			}
			if len(apps) == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No deployments for this project.")
				return nil
			}
			return printApps(cmd.OutOrStdout(), apps, listProject)
		},
	}
	list.Flags().StringVar(&listProject, "project", "", "Project name (required)")
	_ = list.MarkFlagRequired("project")
	list.Flags().BoolVar(&history, "history", false, "List every deployment attempt, oldest first, instead of one row per app")
	return markJSON(list)
}

// printDeploymentHistory is the full list of deployment attempts, as it always
// was.
func printDeploymentHistory(cmd *cobra.Command, deps *Deps, projectID string) error {
	ds, err := deps.Client.ListDeployments(cmd.Context(), projectID)
	if err != nil {
		return fmt.Errorf("list deployments: %w", err)
	}
	if jsonMode(cmd) {
		return writeJSON(cmd, historyJSON(ds))
	}
	if len(ds) == 0 {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No deployments for this project.")
		return nil
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "APP\tSTATUS\tREPLICAS\tSCOPE\tHOSTNAME\tIMAGE\tCPU\tMEM(MB)\tPORT\tCREATED")
	for _, d := range ds {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%d\t%d\t%d\t%s\n",
			d.AppName, d.Status, replicasText(d), scopeOf(d), d.Hostname, d.Image, d.CPU, d.MemoryMB, d.Port, d.CreatedAt)
	}
	return w.Flush()
}

func scopeOf(d client.Deployment) string {
	if d.ServiceScope == "" {
		return "public"
	}
	return d.ServiceScope
}

func replicasText(d client.Deployment) string {
	if d.MinReplicas != d.MaxReplicas {
		return fmt.Sprintf("%d/%d-%d", d.Replicas, d.MinReplicas, d.MaxReplicas)
	}
	return fmt.Sprintf("%d", d.Replicas)
}

func deploymentsStopCmd(deps *Deps) *cobra.Command {
	var stopProject string
	stop := &cobra.Command{
		Use:   "stop <app>",
		Short: "Stop the active deployment for an app",
		Long: longWithJSON("Stop the active deployment for an app.",
			`one object: app_name, project, action ("stop").`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			project, err := resolveProject(cmd.Context(), deps, stopProject)
			if err != nil {
				return err
			}
			if err := deps.Client.StopDeployment(cmd.Context(), project.ID, args[0]); err != nil {
				return fmt.Errorf("stop deployment: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, appActionJSON{AppName: args[0], Project: stopProject, Action: "stop"})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Deployment %q stopped.\n", args[0])
			return nil
		},
	}
	stop.Flags().StringVar(&stopProject, "project", "", "Project name (required)")
	_ = stop.MarkFlagRequired("project")
	return markJSON(stop)
}

func deploymentsDeleteCmd(deps *Deps) *cobra.Command {
	var deleteProject string
	var yes bool
	var permanent *bool
	del := &cobra.Command{
		Use:   "delete <app> --project <project> [--yes]",
		Short: "Delete an app (it can be restored for 7 days)",
		Long: longWithJSON(`Delete an app: stop it and remove it with all its deployments, its alert
rules and its schedule. `+trashHelp(trashTime)+`

Its volumes are kept, stay available and are still billed; remove them with
"heroctl volumes destroy". Its scheduled jobs are apps of their own and are kept
too; the command names them.

In a terminal the command names the app and project and asks first; anything
but "y" or "yes" (including just Enter) aborts. Without a terminal it refuses
and sends nothing, unless --yes is given.`, "one object: app_name, project, deleted (true), trash_until (null when it was final)."),
		Example: `  heroctl deployments delete web --project shop
  heroctl deployments delete web --project shop --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			app := args[0]
			retry := fmt.Sprintf("heroctl deployments delete %s --project %s%s", app, deleteProject, deleteFlags(*permanent))
			prompt := fmt.Sprintf("Delete app %q in project %q? This stops it and removes the app with all its deployments. %s Its volumes are kept and still billed (remove them with heroctl volumes destroy).", app, deleteProject, undoHint(*permanent, trashTime))
			noTerminal := fmt.Errorf("deleting app %q in project %q needs confirmation and there is no terminal to ask on; to delete it, run: %s", app, deleteProject, retry)
			ok, err := confirmDestructiveWith(cmd, yes, prompt, noTerminal, retry)
			if err != nil || !ok {
				return err
			}
			project, err := resolveProject(cmd.Context(), deps, deleteProject)
			if err != nil {
				return err
			}
			until, err := deps.Client.RemoveDeployment(cmd.Context(), project.ID, app, *permanent)
			if err != nil {
				return fmt.Errorf("delete deployment: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, appDeletedJSON{AppName: app, Project: deleteProject, Deleted: true, TrashUntil: timeOrNil(until)})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Deployment %s deleted.\n%s", app, restoreHint(until, app, deleteProject))
			printJobsLeft(cmd.Context(), cmd.OutOrStdout(), deps, project.ID, app, deleteProject)
			return nil
		},
	}
	del.Flags().StringVar(&deleteProject, "project", "", "Project name (required)")
	del.Flags().BoolVarP(&yes, "yes", "y", false, "Do not ask for confirmation (for scripts)")
	permanent = permanentFlag(del)
	_ = del.MarkFlagRequired("project")
	return markJSON(del)
}

func deploymentsStartCmd(deps *Deps) *cobra.Command {
	var startProject string
	start := &cobra.Command{
		Use:   "start <app>",
		Short: "Start a stopped or failed deployment",
		Long: longWithJSON("Start a stopped or failed deployment.",
			"one object: deployment_id, app_name, project, status, url (https://..., null if private)."),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			project, err := resolveProject(cmd.Context(), deps, startProject)
			if err != nil {
				return err
			}
			d, err := deps.Client.StartDeployment(cmd.Context(), project.ID, args[0])
			if err != nil {
				return fmt.Errorf("start deployment: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, newDeploymentStarted(d, args[0], startProject))
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Deployment %q started. Status: %s\n", d.AppName, d.Status)
			if d.Hostname != "" {
				_, _ = fmt.Fprintf(out, "URL: https://%s\n", d.Hostname)
			}
			return nil
		},
	}
	start.Flags().StringVar(&startProject, "project", "", "Project name (required)")
	_ = start.MarkFlagRequired("project")
	return markJSON(start)
}

func deploymentsRestartCmd(deps *Deps) *cobra.Command {
	var restartProject string
	restart := &cobra.Command{
		Use:   "restart <app>",
		Short: "Restart a running deployment in-place",
		Long: longWithJSON("Restart a running deployment in-place.",
			"one object: deployment_id, app_name, project, status, url (https://..., null if private)."),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			project, err := resolveProject(cmd.Context(), deps, restartProject)
			if err != nil {
				return err
			}
			d, err := deps.Client.RestartDeployment(cmd.Context(), project.ID, args[0])
			if err != nil {
				return fmt.Errorf("restart deployment: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, newDeploymentStarted(d, args[0], restartProject))
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Deployment %q restarted. Status: %s\n", d.AppName, d.Status)
			if d.Hostname != "" {
				_, _ = fmt.Fprintf(out, "URL: https://%s\n", d.Hostname)
			}
			return nil
		},
	}
	restart.Flags().StringVar(&restartProject, "project", "", "Project name (required)")
	_ = restart.MarkFlagRequired("project")
	return markJSON(restart)
}

func deploymentsUpdateCmd(deps *Deps) *cobra.Command {
	var updateProject string
	var updateCPU int
	var updateMemory int
	update := &cobra.Command{
		Use:   "update <app>",
		Short: "Update CPU and/or memory resource limits for an app",
		Long: longWithJSON("Update CPU and/or memory resource limits for an app.",
			"one object: deployment_id, app_name, project, status, cpu, memory_mb, url (https://..., null if private)."),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if updateCPU <= 0 && updateMemory <= 0 {
				return fmt.Errorf("at least one of --cpu or --memory must be specified")
			}
			project, err := resolveProject(cmd.Context(), deps, updateProject)
			if err != nil {
				return err
			}
			d, err := deps.Client.UpdateDeploymentResources(cmd.Context(), project.ID, args[0], updateCPU, updateMemory)
			if err != nil {
				return fmt.Errorf("update deployment resources: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, deploymentUpdatedJSON{
					DeploymentID: strOrNil(d.ID), AppName: firstNonEmpty(d.AppName, args[0]), Project: updateProject,
					Status: strOrNil(d.Status), CPU: d.CPU, MemoryMB: d.MemoryMB, URL: urlOf(d.Hostname),
				})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Deployment %q updated. CPU: %d, Memory MB: %d\n", d.AppName, d.CPU, d.MemoryMB)
			return nil
		},
	}
	update.Flags().StringVar(&updateProject, "project", "", "Project name (required)")
	_ = update.MarkFlagRequired("project")
	update.Flags().IntVar(&updateCPU, "cpu", 0, "Number of vCPUs")
	update.Flags().IntVar(&updateMemory, "memory", 0, "Memory in MB")
	return markJSON(update)
}
