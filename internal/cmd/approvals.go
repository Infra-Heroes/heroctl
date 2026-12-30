package cmd

import (
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// approvalsCmd is what an owner or admin does with the requests of agents
// that have to be approved, and what an agent reads to see whether its
// request was decided.
func approvalsCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "approvals",
		Short: "Approve or deny what your AI agents asked to do",
		Long: `Approve or deny what your AI agents asked to do.

An organisation can require a person for an agent's deploy, promote, rollback,
stop and deletes (heroctl agents approval NAME on). The agent's request is then
refused with an approval id. Once an owner or admin approves it, the agent
sends the same request again within 15 minutes with --approval ID (or the MCP
tool's approval_id), and it goes through once.`,
	}
	cmd.AddCommand(approvalsListCmd(deps), approvalsGetCmd(deps),
		approvalsDecideCmd(deps, "approve", "Approve a request; the agent may then send it again"),
		approvalsDecideCmd(deps, "deny", "Deny a request"))
	return cmd
}

func approvalsListCmd(deps *Deps) *cobra.Command {
	var status string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the requests that wait (or, with --status, others)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			list, err := deps.Client.ListApprovals(cmd.Context(), status)
			if err != nil {
				return fmt.Errorf("list approvals: %w", err)
			}
			if len(list) >= client.ApprovalsMax {
				// On stderr, so that --json stays one value on stdout.
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Only the newest %d are listed, the most the platform returns; there may be more.\n", client.ApprovalsMax)
			}
			if jsonMode(cmd) {
				items := make([]approvalJSON, 0, len(list))
				for _, a := range list {
					items = append(items, newApprovalJSON(a))
				}
				return writeJSON(cmd, items)
			}
			out := cmd.OutOrStdout()
			if len(list) == 0 {
				_, _ = fmt.Fprintln(out, "Nothing waits for approval.")
				return nil
			}
			w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "ID\tAGENT\tACTION\tREQUEST\tSTATUS\tEXPIRES")
			for _, a := range list {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s %s\t%s\t%s\n", a.ID, a.Agent, a.Action, a.Method, a.Path,
					a.Status, a.ExpiresAt.Local().Format(time.DateTime))
			}
			return w.Flush()
		},
	}
	cmd.Flags().StringVar(&status, "status", "pending", "pending, approved, denied, used, or empty for all")
	return withJSON(cmd, "an array, one object per approval, the newest 100 at most (a note on stderr says when there may be more): "+approvalFields)
}

func approvalsGetCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get <id>",
		Short: "Show one request and whether it was decided",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := deps.Client.GetApproval(cmd.Context(), args[0])
			if err != nil {
				return fmt.Errorf("get approval: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, newApprovalJSON(*a))
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s wants %s (%s %s) - %s\n", a.ID, a.Agent, a.Action, a.Method, a.Path, a.Status)
			return nil
		},
	}
	return withJSON(cmd, "one object: "+approvalFields)
}

func approvalsDecideCmd(deps *Deps, decision, short string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   decision + " <id>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := deps.Client.DecideApproval(cmd.Context(), args[0], decision)
			if err != nil {
				return fmt.Errorf("%s approval: %w", decision, err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, newApprovalJSON(*a))
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s (%s by %s)\n", a.ID, a.Status, a.Action, a.Agent)
			return nil
		},
	}
	return withJSON(cmd, "one object, the approval as decided: "+approvalFields)
}

// agentsApprovalCmd switches the approval requirement of one agent.
func agentsApprovalCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "approval <name> on|off",
		Short: "Require a person for the agent's deploy, rollback, stop and deletes",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var on bool
			switch args[1] {
			case "on":
				on = true
			case "off":
			default:
				return fmt.Errorf("say on or off, not %q", args[1])
			}
			if err := deps.Client.SetAgentApproval(cmd.Context(), args[0], on); err != nil {
				return fmt.Errorf("set approval: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, agentApprovalJSON{Agent: args[0], RequireApproval: on})
			}
			if on {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s now asks a person before deploy, promote, rollback, stop and deletes.\n", args[0])
			} else {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s no longer asks first.\n", args[0])
			}
			return nil
		},
	}
	return withJSON(cmd, "one object: agent, require_approval (the new setting).")
}

// approvalFields lists the keys of one approval in the --json help of the approvals commands.
const approvalFields = "approval_id, agent, action, method, path, status, requested_by, created_at, expires_at,\n" +
	"decided_by, decided_at and used_at (null until they happen)."
