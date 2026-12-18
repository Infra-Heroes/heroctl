package cmd

import (
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// ── alerts ───────────────────────────────────────────────────────────────────

const mib = 1024 * 1024

func deploymentsAlertsCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "alerts",
		Short: "Rules that notify you when a deployment is under strain or down",
		Long: `An alert watches one value of a deployment and notifies you when it stays past
a threshold for a while, or when the deployment has no healthy instance.

  heroctl deployments alerts list my-app --project my-project
  heroctl deployments alerts set my-app --project my-project --metric cpu_percent --threshold 80 --for 300
  heroctl deployments alerts set my-app --project my-project --metric memory_bytes --threshold 400
  heroctl deployments alerts set my-app --project my-project --metric unavailable
  heroctl deployments alerts set my-app --project my-project --metric unavailable --channel ops
  heroctl deployments alerts delete my-app <id> --project my-project

Metrics: cpu_percent (a percentage), memory_bytes (give the threshold in
megabytes), unavailable (no healthy instance; no threshold).

Alerts are mailed to owners and admins and posted to all alert channels of the
organisation (heroctl notifications). --channel limits a rule to the named
channels; --channel none sends it by email only.`,
	}
	cmd.AddCommand(alertsListCmd(deps), alertsSetCmd(deps), alertsDeleteCmd(deps))
	return cmd
}

func alertsListCmd(deps *Deps) *cobra.Command {
	var projectName string
	cmd := &cobra.Command{
		Use:   "list <app>",
		Short: "List the alert rules of a deployment",
		Long:  longWithJSON("List the alert rules of a deployment.", alertJSONHelp(`an array (empty: []), one object per rule: `)),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			alerts, err := deps.Client.ListDeploymentAlerts(ctx, project.ID, args[0])
			if err != nil {
				return fmt.Errorf("list alerts: %w", err)
			}
			if jsonMode(cmd) {
				rows := make([]alertJSON, 0, len(alerts))
				for _, a := range alerts {
					rows = append(rows, newAlertJSON(a, args[0]))
				}
				return writeJSON(cmd, rows)
			}
			out := cmd.OutOrStdout()
			if len(alerts) == 0 {
				_, _ = fmt.Fprintf(out, "%s has no alerts. Add one with: heroctl deployments alerts set %s --project %s --metric cpu_percent --threshold 80\n", args[0], args[0], projectName)
				return nil
			}
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "ID\tMETRIC\tTHRESHOLD\tFOR\tENABLED\tSTATE")
			for _, a := range alerts {
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%t\t%s\n", shortID(a.ID), a.Metric, alertThreshold(a), forDuration(a.ForSeconds), a.Enabled, dash(a.State))
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	return markJSON(cmd)
}

// alertJSONHelp is the part of the help of alerts list and set that names the fields
// of an alert; lead says what the result is.
func alertJSONHelp(lead string) string {
	return lead + `alert_id, app_name, metric,
unit, threshold (as the API gives it: memory in bytes), for_seconds, enabled, state,
breached_since (null when not breached), channels (an array of channel IDs; null
when the rule goes to all channels, [] for email only).`
}

func alertThreshold(a client.DeploymentAlert) string {
	switch a.Metric {
	case "cpu_percent":
		return fmt.Sprintf("%.0f %%", a.Threshold)
	case "memory_bytes":
		return fmt.Sprintf("%.0f MB", a.Threshold/mib)
	}
	return "-"
}

func forDuration(seconds int32) string {
	if seconds <= 0 {
		return "-"
	}
	if seconds%60 == 0 {
		return fmt.Sprintf("%d min", seconds/60)
	}
	return fmt.Sprintf("%d s", seconds)
}

func alertsSetCmd(deps *Deps) *cobra.Command {
	var projectName, metric string
	var threshold float64
	var forSeconds int
	var off bool
	var channelNames []string
	cmd := &cobra.Command{
		Use:   "set <app>",
		Short: "Create or change the alert for one metric",
		Long:  longWithJSON("Create or change the alert for one metric.", alertJSONHelp("one object: ")+" It also has project."),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			req, err := buildAlertRequest(metric, threshold, cmd.Flags().Changed("threshold"),
				forSeconds, cmd.Flags().Changed("for"), off, cmd.Flags().Changed("off"))
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("channel") {
				ids, err := channelIDs(ctx, deps, channelNames)
				if err != nil {
					return err
				}
				req.Channels = &ids
			}
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			got, err := deps.Client.PutDeploymentAlert(ctx, project.ID, args[0], req)
			if err != nil {
				return fmt.Errorf("save alert: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, alertSavedJSON{alertJSON: newAlertJSON(*got, args[0]), Project: projectName})
			}
			state := "on"
			if !got.Enabled {
				state = "off"
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Alert %s saved for %q (%s, %s).\n", got.Metric, args[0], alertThreshold(*got), state)
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	cmd.Flags().StringVar(&metric, "metric", "", "cpu_percent, memory_bytes or unavailable (required)")
	_ = cmd.MarkFlagRequired("metric")
	cmd.Flags().Float64Var(&threshold, "threshold", 0, "cpu_percent: 1-100; memory_bytes: megabytes")
	cmd.Flags().IntVar(&forSeconds, "for", 0, "Seconds the value must stay past the threshold before you are notified")
	cmd.Flags().BoolVar(&off, "off", false, "Switch the alert off, keeping it")
	cmd.Flags().StringSliceVar(&channelNames, "channel", nil, "Send only to these alert channels (repeatable); none: email only")
	return markJSON(cmd)
}

// buildAlertRequest turns the flags into what the API takes. The memory
// threshold is asked for in megabytes, which is what a person thinks in, and
// sent in bytes, which is what the API measures in.
func buildAlertRequest(metric string, threshold float64, hasThreshold bool, forSeconds int, hasFor, off, hasOff bool) (client.DeploymentAlertRequest, error) {
	req := client.DeploymentAlertRequest{Metric: metric}
	switch metric {
	case "cpu_percent":
		if !hasThreshold || threshold <= 0 || threshold > 100 {
			return req, fmt.Errorf("--threshold for cpu_percent must be between 1 and 100")
		}
		req.Threshold = threshold
	case "memory_bytes":
		if !hasThreshold || threshold <= 0 {
			return req, fmt.Errorf("--threshold for memory_bytes is the number of megabytes and must be above 0")
		}
		req.Threshold = threshold * mib
	case "unavailable":
		if hasThreshold {
			return req, fmt.Errorf("unavailable has no threshold: it fires when no instance is healthy")
		}
	default:
		return req, fmt.Errorf("unknown metric %q: use cpu_percent, memory_bytes or unavailable", metric)
	}
	if hasFor {
		if forSeconds < 0 {
			return req, fmt.Errorf("--for cannot be negative")
		}
		v := int32(forSeconds) // #nosec G115 -- a duration in seconds, far below int32
		req.ForSeconds = &v
	}
	if hasOff {
		enabled := !off
		req.Enabled = &enabled
	}
	return req, nil
}

func alertsDeleteCmd(deps *Deps) *cobra.Command {
	var projectName string
	cmd := &cobra.Command{
		Use:   "delete <app> <id>",
		Short: "Remove an alert rule; the id is the one from the list, or its last characters",
		Long: longWithJSON("Remove an alert rule; the id is the one from the list, or its last characters.",
			"one object: alert_id (the full ID of the rule that matched), app_name, project, deleted (true)."),
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			alerts, err := deps.Client.ListDeploymentAlerts(ctx, project.ID, args[0])
			if err != nil {
				return fmt.Errorf("list alerts: %w", err)
			}
			ids := make([]string, len(alerts))
			for i, a := range alerts {
				ids[i] = a.ID
			}
			id, err := matchEnd(ids, args[1], "alert")
			if err != nil {
				return err
			}
			if err := deps.Client.DeleteDeploymentAlert(ctx, project.ID, args[0], id); err != nil {
				return fmt.Errorf("delete alert: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, alertDeletedJSON{AlertID: id, AppName: args[0], Project: projectName, Deleted: true})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Alert %s removed.\n", shortID(id))
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	return markJSON(cmd)
}

// matchEnd finds the one id that ends with want (or equals it): ids are
// time-ordered, so the end is what tells them apart.
func matchEnd(ids []string, want, what string) (string, error) {
	want = strings.ToLower(want)
	if len(want) < minRevisionSuffix {
		return "", fmt.Errorf("%s id %q is too short: give at least %d characters from the end of it", what, want, minRevisionSuffix)
	}
	var found []string
	for _, id := range ids {
		if id == want || strings.HasSuffix(id, want) {
			found = append(found, id)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("no %s ends with %q", what, want)
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("%d %ss end with %q; give more of the id", len(found), what, want)
}

// ── environment ──────────────────────────────────────────────────────────────

// maskedValue is what the server shows for a variable of a deployment that
// predates stored references: the key is known, the value is not.
const maskedValue = "***"
