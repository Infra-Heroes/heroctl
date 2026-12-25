package cmd

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/managed"
)

func dbCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "db",
		Short: "Managed databases declared with [[databases]] in hero.toml",
		Long: `A database is declared next to the app in hero.toml and created on the next
deploy:

  [[databases]]
  name    = "db"
  engine  = "postgres"   # postgres, mysql or redis
  version = "17"         # optional
  size_gb = 5            # optional

heroctl then runs it as a private deployment of its own in the project, with a
volume and a generated password, and gives the app its connection URL as
DATABASE_URL (REDIS_URL for redis). These commands list and remove them.`,
	}
	cmd.AddCommand(dbListCmd(deps), dbDestroyCmd(deps))
	return cmd
}

func managedDatabases(deps []client.Deployment) []client.Deployment {
	var out []client.Deployment
	for _, d := range deps {
		if d.Labels[managed.LabelEngine] != "" {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AppName < out[j].AppName })
	return out
}

func dbListCmd(deps *Deps) *cobra.Command {
	var projectName string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the managed databases of a project",
		Long: longWithJSON("List the managed databases of a project.",
			`an array (empty: []), one object per database: name, deployment_id, engine, for_app (the app
it was created for, null when unlabeled), status, image (the full image reference).`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			all, err := deps.Client.ListDeployments(ctx, project.ID)
			if err != nil {
				return fmt.Errorf("list deployments: %w", err)
			}
			dbs := managedDatabases(all)
			if jsonMode(cmd) {
				rows := make([]databaseJSON, 0, len(dbs))
				for _, d := range dbs {
					rows = append(rows, newDatabaseJSON(d))
				}
				return writeJSON(cmd, rows)
			}
			if len(dbs) == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No managed databases. Declare one with [[databases]] in hero.toml.")
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "DATABASE\tENGINE\tFOR APP\tSTATUS\tIMAGE")
			for _, d := range dbs {
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", d.AppName, d.Labels[managed.LabelEngine], dash(d.Labels[managed.LabelFor]), d.Status, shortImage(d.Image))
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	return markJSON(cmd)
}

func dbDestroyCmd(deps *Deps) *cobra.Command {
	var projectName string
	var yes func() bool
	var permanent *bool
	cmd := &cobra.Command{
		Use:   "destroy <database>",
		Short: "Delete a managed database with its data, volume and secrets",
		Long: longWithJSON(`Deletes the database deployment, its volume (all data) and its two secrets.
`+trashHelp(trashTime)+` "heroctl trash restore <database>" brings all of
it back in one step. <database> is the name shown by "heroctl db list".

`+confirmHelp("the database and its data"),
			`one object: database, project, deployment_deleted (true), volume (its name,
null when none was found), volume_deleted, secrets_deleted (the keys of the secrets that were
deleted), warnings (the texts of the warnings; the volume and the secrets are removed on a
best-effort basis, a failure there is a warning and does not change the exit status), trash_until
(null when it was final).`),
		Example: `  heroctl db destroy app-db --project app
  heroctl db destroy app-db --project app --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			retry := fmt.Sprintf("heroctl db destroy %s --project %s%s", args[0], projectName, deleteFlags(*permanent))
			noTerminal := fmt.Errorf("deleting database %q in project %q needs confirmation and there is no terminal to ask on; to delete it, run: %s", args[0], projectName, retry)
			if err := confirmRefusal(cmd, yes(), noTerminal, retry); err != nil {
				return err
			}
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			all, err := deps.Client.ListDeployments(ctx, project.ID)
			if err != nil {
				return fmt.Errorf("list deployments: %w", err)
			}
			var target *client.Deployment
			for _, d := range managedDatabases(all) {
				if d.AppName == args[0] {
					d := d
					target = &d
				}
			}
			if target == nil {
				return fmt.Errorf("%q is not a managed database of project %q (see: heroctl db list --project %s)", args[0], projectName, projectName)
			}
			ok, err := confirmDestructiveWith(cmd, yes(), fmt.Sprintf("Delete database %q with all its data? %s", target.AppName, undoHint(*permanent, trashTime)), noTerminal, retry)
			if err != nil || !ok {
				return err
			}
			report, err := destroyDatabase(ctx, progressOut(cmd), deps, project.ID, *target, *permanent)
			if err != nil {
				return err
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, newDatabaseDestroyed(target.AppName, projectName, report))
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Database %s deleted.\n%s", target.AppName, restoreHint(report.TrashUntil, target.AppName, projectName))
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	yes = yesFlag(cmd, true)
	permanent = permanentFlag(cmd)
	return markJSON(cmd)
}

// destroyDatabase deletes a managed database's deployment, its volume and its two
// secrets, and reports what it removed. The volume and the secrets are cleaned up on
// a best-effort basis: once the deployment is gone the database is gone, and a
// leftover is only clutter. A warning is written to warn as well as reported.
func destroyDatabase(ctx context.Context, warn io.Writer, deps *Deps, projectID string, target client.Deployment, permanent bool) (destroyReport, error) {
	var report destroyReport
	forApp := target.Labels[managed.LabelFor]
	n := managed.NamesFor(forApp, strings.TrimPrefix(target.AppName, forApp+"-"))
	until, err := deps.Client.RemoveDeployment(ctx, projectID, target.AppName, permanent)
	if err != nil {
		return report, fmt.Errorf("delete deployment: %w", err)
	}
	report.TrashUntil = until
	if vols, err := deps.Client.ListVolumes(ctx, projectID); err == nil {
		for _, v := range vols {
			if v.Name == n.Volume {
				if report.Volume == nil {
					name := v.Name
					report.Volume = &name
				}
				if _, err := deps.Client.RemoveVolume(ctx, projectID, v.ID, permanent); err != nil {
					warning := fmt.Sprintf("Warning: the volume %s was not deleted: %v", v.Name, err)
					_, _ = fmt.Fprintln(warn, warning)
					report.Warnings = append(report.Warnings, warning)
					continue
				}
				report.VolumeDeleted = true
			}
		}
	}
	for _, k := range []string{n.PasswordKey, n.URLKey} {
		if _, err := deps.Client.RemoveSecret(ctx, projectID, k, permanent); err == nil {
			report.SecretsDeleted = append(report.SecretsDeleted, k)
		}
	}
	return report, nil
}
