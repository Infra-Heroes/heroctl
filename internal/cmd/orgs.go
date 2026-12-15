package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

func orgsCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "orgs",
		Short: "Show org info and prepaid balance",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()

			org, err := deps.Client.GetOrg(ctx)
			if err != nil {
				return fmt.Errorf("get org: %w", err)
			}

			balance, err := deps.Client.GetBalance(ctx, org.ID)
			if err != nil {
				return fmt.Errorf("get balance: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, newOrgJSON(org, balance))
			}

			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Name:     %s\n", org.Name)
			_, _ = fmt.Fprintf(out, "VM cap:   %d\n", org.VmCap)
			if balance.SpendableMicroEUR == nil {
				_, _ = fmt.Fprintf(out, "Balance:  %s EUR\n", formatEuro(balance.MicroEUR))
			} else {
				_, _ = fmt.Fprintf(out, "Billing:  %s\n", balance.BillingMode)
				_, _ = fmt.Fprintf(out, "Paid:     %s EUR\n", formatEuro(balance.MicroEUR))
				_, _ = fmt.Fprintf(out, "Promo:    %s EUR\n", formatEuro(balance.PromotionalMicroEUR))
				if balance.BillingMode != "internal" {
					_, _ = fmt.Fprintf(out, "Usable:   %s EUR\n", formatEuro(*balance.SpendableMicroEUR))
				}
			}
			return nil
		},
	}

	cmd.AddCommand(orgsSetLimitsCmd(deps), orgsListCmd(deps), orgsSwitchCmd(deps))
	return withJSON(cmd, "one object: org_id, zitadel_id, name, vm_cap, running_vms, max_projects, created_at, billing_mode,\n"+
		"balance_micro_eur (what was paid), promotional_credit_micro_eur and spendable_credit_micro_eur, in micro-euro\n"+
		"(1 EUR = 1000000); a value the API does not report is null.")
}

func orgsSetLimitsCmd(deps *Deps) *cobra.Command {
	var (
		orgID       string
		maxProjects int32
		vmCap       int32
		maxCPU      int32
		maxMemoryMB int32
	)

	cmd := &cobra.Command{
		Use:   "set-limits",
		Short: "Update org limits (platform admins only)",
		Long: `Update per-org limits. Requires owner/admin membership in the
InfraHeroes instance org. Omitted flags are left unchanged.

Without --org the caller's own org is targeted.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()

			if orgID == "" {
				org, err := deps.Client.GetOrg(ctx)
				if err != nil {
					return fmt.Errorf("get org: %w", err)
				}
				orgID = org.ID
			}

			var mp, vc, mc, mm *int32
			if cmd.Flags().Changed("max-projects") {
				mp = &maxProjects
			}
			if cmd.Flags().Changed("vm-cap") {
				vc = &vmCap
			}
			if cmd.Flags().Changed("max-cpu") {
				mc = &maxCPU
			}
			if cmd.Flags().Changed("max-memory-mb") {
				mm = &maxMemoryMB
			}
			if mp == nil && vc == nil && mc == nil && mm == nil {
				return fmt.Errorf("at least one of --max-projects, --vm-cap, --max-cpu, --max-memory-mb is required")
			}

			limits, err := deps.Client.UpdateOrgLimits(ctx, orgID, mp, vc, mc, mm)
			if err != nil {
				return fmt.Errorf("update org limits: %w", err)
			}

			if jsonMode(cmd) {
				return writeJSON(cmd, orgLimitsJSON{OrgID: limits.ID, Name: limits.Name, MaxProjects: limits.MaxProjects, VMCap: limits.VmCap,
					MaxCPU: limits.MaxCpu, MaxMemoryMB: limits.MaxMemoryMb})
			}

			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Org:            %s (%s)\n", limits.Name, limits.ID)
			_, _ = fmt.Fprintf(out, "Max projects:   %d\n", limits.MaxProjects)
			_, _ = fmt.Fprintf(out, "VM cap:         %d\n", limits.VmCap)
			_, _ = fmt.Fprintf(out, "Max CPU:        %d\n", limits.MaxCpu)
			_, _ = fmt.Fprintf(out, "Max memory MB:  %d\n", limits.MaxMemoryMb)
			return nil
		},
	}

	cmd.Flags().StringVar(&orgID, "org", "", "Target org ID (defaults to the caller's org)")
	cmd.Flags().Int32Var(&maxProjects, "max-projects", 0, "Maximum number of projects")
	cmd.Flags().Int32Var(&vmCap, "vm-cap", 0, "Maximum number of running VMs")
	cmd.Flags().Int32Var(&maxCPU, "max-cpu", 0, "Maximum CPU cores per deployment")
	cmd.Flags().Int32Var(&maxMemoryMB, "max-memory-mb", 0, "Maximum memory (MB) per deployment")

	return withJSON(cmd, "one object, the limits now in force: org_id, name, max_projects, vm_cap, max_cpu, max_memory_mb.")
}
