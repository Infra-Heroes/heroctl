package cmd

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func networkCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "network",
		Short: "Show or control the outbound network of a project",
		Long: `Every app, database and sandbox of a project shares one outbound network.

  heroctl network show --project my-project
  heroctl network block-egress --project my-project   # nothing leaves the project
  heroctl network open-egress --project my-project

Blocking stops all connections from the project to the internet, for example
for an agent that runs code you do not trust. Traffic inside the project, the
platform's DNS and requests from the internet to public apps keep working.
To keep an app off the internet in the other direction, set private = true in
hero.toml.

The operator can block a project too; you cannot lift that block, and "show"
says so.`,
	}
	cmd.AddCommand(networkShowCmd(deps), networkSetCmd(deps, "block-egress", "blocked"), networkSetCmd(deps, "open-egress", "open"))
	return cmd
}

func networkShowCmd(deps *Deps) *cobra.Command {
	var projectName string
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Show whether the project can reach the internet",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			n, err := deps.Client.GetProjectNetwork(ctx, project.ID)
			if err != nil {
				return fmt.Errorf("get network: %w", err)
			}
			printNetwork(cmd.OutOrStdout(), n)
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	return cmd
}

func networkSetCmd(deps *Deps, use, egress string) *cobra.Command {
	var projectName string
	short := "Block all outbound traffic of the project"
	if egress == "open" {
		short = "Allow outbound traffic of the project again"
	}
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			n, err := deps.Client.SetProjectEgress(ctx, project.ID, egress)
			if err != nil {
				return fmt.Errorf("set egress: %w", err)
			}
			printNetwork(cmd.OutOrStdout(), n)
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	return cmd
}

func printNetwork(out io.Writer, n *client.ProjectNetwork) {
	_, _ = fmt.Fprintf(out, "Project:  %s\n", n.Project)
	_, _ = fmt.Fprintf(out, "Outbound: %s\n", n.EgressEffective)
	if n.BlockedByOperator {
		_, _ = fmt.Fprintln(out, "          blocked by the operator; contact support to lift it")
	} else if n.Egress != n.EgressEffective {
		_, _ = fmt.Fprintf(out, "          your setting: %s\n", n.Egress)
	}
}
