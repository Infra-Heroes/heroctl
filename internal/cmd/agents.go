package cmd

import (
	"fmt"
	"strconv"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

func agentsCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agents",
		Short: "Set limits for the AI agents of your organisation",
		Long: `Set limits for the AI agents of your organisation.

An agent is named by its agent tokens (heroctl tokens create --agent NAME).
What the agent's tokens create counts as the agent's.

heroctl agents kill NAME is the emergency stop: every token of the agent stops
working and every VM it created is stopped.

heroctl agents approval NAME on makes its deploy, promote, rollback, stop and
deletes wait for a person (heroctl approvals).`,
	}
	cmd.AddCommand(agentsBudgetCmd(deps), agentsKillCmd(deps), agentsUnblockCmd(deps), agentsApprovalCmd(deps))
	return cmd
}

func agentsBudgetCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "budget",
		Short: "What an agent may spend in a day and how many VMs it may run",
		Long: `What an agent may spend in a day (UTC) and how many VMs it may run at once.

At its VM limit an agent cannot start another VM. Once it has spent its day,
new VMs are refused and the ones it runs are stopped (their data stays). Only
an owner or admin sets budgets, and never with an agent token.`,
	}
	cmd.AddCommand(agentsBudgetListCmd(deps), agentsBudgetSetCmd(deps), agentsBudgetRmCmd(deps))
	return cmd
}

func agentsBudgetListCmd(deps *Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the agent budgets with today's spend",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			budgets, err := deps.Client.ListAgentBudgets(cmd.Context())
			if err != nil {
				return fmt.Errorf("list agent budgets: %w", err)
			}
			out := cmd.OutOrStdout()
			if len(budgets) == 0 {
				_, _ = fmt.Fprintln(out, "No agent budgets. Set one with: heroctl agents budget set NAME --daily 5")
				return nil
			}
			w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "AGENT\tSPENT TODAY\tDAILY LIMIT\tRUNNING VMS\tMAX VMS")
			for _, b := range budgets {
				daily, vms := "-", "-"
				if b.DailyLimitEUR != nil {
					daily = fmt.Sprintf("%.2f EUR", *b.DailyLimitEUR)
				}
				if b.MaxVMs != nil {
					vms = strconv.Itoa(*b.MaxVMs)
				}
				_, _ = fmt.Fprintf(w, "%s\t%.2f EUR\t%s\t%d\t%s\n", b.Agent, b.SpentTodayEUR, daily, b.RunningVMs, vms)
			}
			return w.Flush()
		},
	}
}

func agentsBudgetSetCmd(deps *Deps) *cobra.Command {
	var daily float64
	var maxVMs int
	cmd := &cobra.Command{
		Use:   "set <agent> [--daily EUR] [--max-vms N]",
		Short: "Set an agent's daily limit, VM limit or both",
		Long: `Set an agent's daily limit, VM limit or both. A limit left out is removed:
the command sets the whole budget, not one field of it.`,
		Example: `  heroctl agents budget set claude-code --daily 5 --max-vms 2
  heroctl agents budget set cursor --max-vms 1`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var dailyPtr *float64
			var vmsPtr *int
			if cmd.Flags().Changed("daily") {
				if daily <= 0 {
					return fmt.Errorf("--daily must be above 0")
				}
				dailyPtr = &daily
			}
			if cmd.Flags().Changed("max-vms") {
				if maxVMs < 0 {
					return fmt.Errorf("--max-vms cannot be negative")
				}
				vmsPtr = &maxVMs
			}
			if dailyPtr == nil && vmsPtr == nil {
				return fmt.Errorf("set --daily, --max-vms or both")
			}
			b, err := deps.Client.SetAgentBudget(cmd.Context(), args[0], dailyPtr, vmsPtr)
			if err != nil {
				return fmt.Errorf("set agent budget: %w", err)
			}
			daily, vms := "no daily limit", "no VM limit"
			if b.DailyLimitEUR != nil {
				daily = fmt.Sprintf("%.2f EUR a day", *b.DailyLimitEUR)
			}
			if b.MaxVMs != nil {
				vms = fmt.Sprintf("at most %d VMs", *b.MaxVMs)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Agent %s: %s, %s.\n", b.Agent, daily, vms)
			return nil
		},
	}
	cmd.Flags().Float64Var(&daily, "daily", 0, "Limit in EUR per day (UTC)")
	cmd.Flags().IntVar(&maxVMs, "max-vms", 0, "Most VMs the agent may run at once (0: none)")
	return cmd
}

func agentsBudgetRmCmd(deps *Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "rm <agent>",
		Short: "Remove an agent's budget",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := deps.Client.DeleteAgentBudget(cmd.Context(), args[0]); err != nil {
				return fmt.Errorf("remove agent budget: %w", err)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Agent %s has no budget any more.\n", args[0])
			return nil
		},
	}
}

func agentsKillCmd(deps *Deps) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "kill <agent> [--yes]",
		Short: "Emergency stop: revoke every token of an agent and stop its VMs",
		Long: `Emergency stop for one AI agent of your organisation.

Every token of the agent stops working at once, whoever in the organisation
handed it out, and every VM the agent created is stopped. Stopped, not
deleted: disks and data stay and a person can start the VMs again. Only an
owner or admin can do this, and not with an agent token.

An agent that signs in through a connector (claude-ai, the Claude login) has
no token: its logins are blocked until "heroctl agents unblock".`,
		Example: `  heroctl agents kill claude-code
  heroctl agents kill claude-code --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			agent := args[0]
			ok, err := confirmDestructive(cmd, yes, "kill",
				fmt.Sprintf("Revoke every token of agent %s and stop all of its VMs?", agent),
				fmt.Sprintf("heroctl agents kill %s --yes", agent))
			if err != nil || !ok {
				return err
			}
			k, err := deps.Client.KillAgent(cmd.Context(), agent)
			if err != nil {
				return fmt.Errorf("kill agent: %w", err)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Agent %s stopped: %d tokens revoked, %d VMs stopped.\n",
				k.Agent, k.RevokedTokens, k.StoppedVMs)
			if k.Blocked {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Its logins are blocked until: heroctl agents unblock %s\n", k.Agent)
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip the confirmation (for scripts)")
	return cmd
}

func agentsUnblockCmd(deps *Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "unblock <agent>",
		Short: "Allow a connector agent again after an emergency stop",
		Long: `Lifts the emergency stop of an agent that signs in through a connector,
such as claude-ai (the Claude login). The VMs the stop stopped stay stopped.
Only an owner or admin can do this.`,
		Example: "  heroctl agents unblock claude-ai",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			u, err := deps.Client.UnblockAgent(cmd.Context(), args[0])
			if err != nil {
				return fmt.Errorf("unblock agent: %w", err)
			}
			if !u.Unblocked {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Agent %s was not blocked.\n", u.Agent)
				return nil
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Agent %s may sign in again.\n", u.Agent)
			return nil
		},
	}
}
