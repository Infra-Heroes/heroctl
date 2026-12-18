package cmd

import (
	"errors"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func deploymentsRequestsCmd(deps *Deps) *cobra.Command {
	var project string
	var days int
	cmd := &cobra.Command{
		Use:   "requests <app>",
		Short: "Show how many HTTP requests reached an app per day",
		Long: `Shows how many HTTP requests reached an app from outside, per day (UTC): answered
normally, with a client error (4xx) and with a server error (5xx). Today is the day so
far. Requests between apps of the same project do not pass the platform's proxy and are
not counted, so a private app shows zeros.`,
		Example: "  heroctl deployments requests my-app --project my-project\n  heroctl deployments requests my-app --project my-project --days 7",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if days < 1 {
				return errors.New("--days must be at least 1")
			}
			p, err := resolveProject(cmd.Context(), deps, project)
			if err != nil {
				return err
			}
			list, err := deps.Client.GetDeploymentRequests(cmd.Context(), p.ID, args[0], days)
			if err != nil {
				return fmt.Errorf("requests: %w", err)
			}
			if jsonMode(cmd) {
				res := requestsJSON{AppName: args[0], Project: project, Days: make([]requestDayJSON, 0, len(list))}
				for _, d := range list {
					res.Days = append(res.Days, requestDayJSON{d.Day, int64(d.Total), int64(d.Success), int64(d.ClientError), int64(d.ServerError)})
				}
				return writeJSON(cmd, res)
			}
			return printRequests(cmd.OutOrStdout(), args[0], list)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	cmd.Flags().IntVar(&days, "days", 14, "How many days, today included (the platform keeps 90)")
	return withJSON(cmd, "one object: app_name, project and days, oldest first: day (YYYY-MM-DD, UTC), total, success (1xx to 3xx),\n"+
		"client_error (4xx), server_error (5xx).")
}

func printRequests(out io.Writer, app string, list []client.RequestDay) error {
	var sum client.RequestDay
	course := make([]float64, len(list))
	for i, d := range list {
		course[i] = d.Total
		sum.Total += d.Total
		sum.Success += d.Success
		sum.ClientError += d.ClientError
		sum.ServerError += d.ServerError
	}
	_, _ = fmt.Fprintf(out, "Requests to %s per day (UTC)  %s\n\n", app, sparkline(course, 30))
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "DAY\tTOTAL\tOK\t4XX\t5XX")
	for _, d := range append(list, client.RequestDay{Day: "Sum", Total: sum.Total, Success: sum.Success, ClientError: sum.ClientError, ServerError: sum.ServerError}) {
		_, _ = fmt.Fprintf(w, "%s\t%.0f\t%.0f\t%.0f\t%.0f\n", d.Day, d.Total, d.Success, d.ClientError, d.ServerError)
	}
	return w.Flush()
}

type requestsJSON struct {
	AppName string           `json:"app_name"`
	Project string           `json:"project"`
	Days    []requestDayJSON `json:"days"`
}

type requestDayJSON struct {
	Day         string `json:"day"`
	Total       int64  `json:"total"`
	Success     int64  `json:"success"`
	ClientError int64  `json:"client_error"`
	ServerError int64  `json:"server_error"`
}

func deploymentsAutoscaleCmd(deps *Deps) *cobra.Command {
	var project string
	var cpu int
	var reset bool
	cmd := &cobra.Command{
		Use:   "autoscale <app>",
		Short: "Set the CPU load at which an app gets another replica",
		Long: `Sets the average CPU load, in percent, above which the autoscaler adds a replica. It
removes one below half of it. The app is not redeployed, and the number of replicas stays
between min_replicas and max_replicas: with one fixed replica the target has no effect.
--default goes back to the platform's thresholds. A memory threshold is left alone.

The next "heroctl deploy" takes the thresholds from hero.toml again. To keep a target,
write it there as well; the command prints the lines.`,
		Example: "  heroctl deployments autoscale my-app --cpu 70 --project my-project\n  heroctl deployments autoscale my-app --default --project my-project",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("cpu") == reset {
				return errors.New("give either --cpu PERCENT or --default")
			}
			var target *int
			if !reset {
				target = &cpu
			}
			p, err := resolveProject(cmd.Context(), deps, project)
			if err != nil {
				return err
			}
			a, err := deps.Client.SetAutoscale(cmd.Context(), p.ID, args[0], target)
			if err != nil {
				return fmt.Errorf("set autoscaling: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, autoscaleJSON{AppName: args[0], Project: project, TargetCPUPercent: a.TargetCPUPercent, ScaleDownPercent: a.ScaleDownPercent})
			}
			out := cmd.OutOrStdout()
			if a.TargetCPUPercent == nil || a.ScaleDownPercent == nil {
				_, _ = fmt.Fprintf(out, "%s scales by the platform's thresholds again.\n", args[0])
				return nil
			}
			_, _ = fmt.Fprintf(out, "%s gets a replica above %d%% CPU and loses one below %d%%, within min_replicas and max_replicas.\n\n"+
				"To keep this on the next deploy, add to hero.toml:\n\n[labels]\n\"hero-scale-cpu-up\"   = \"%d\"\n\"hero-scale-cpu-down\" = \"%d\"\n",
				args[0], *a.TargetCPUPercent, *a.ScaleDownPercent, *a.TargetCPUPercent, *a.ScaleDownPercent)
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	cmd.Flags().IntVar(&cpu, "cpu", 0, "Target CPU load in percent (20 to 95)")
	cmd.Flags().BoolVar(&reset, "default", false, "Go back to the platform's thresholds")
	return withJSON(cmd, "one object: app_name, project, target_cpu_percent and scale_down_percent (both null with --default).")
}

type autoscaleJSON struct {
	AppName          string `json:"app_name"`
	Project          string `json:"project"`
	TargetCPUPercent *int   `json:"target_cpu_percent"`
	ScaleDownPercent *int   `json:"scale_down_percent"`
}
