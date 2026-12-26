package cmd

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// noWorkspaceProject keeps the project of the active workspace out of --project: where
// a missing --project means the whole organisation, a filled-in one would change what
// the command is about.
func noWorkspaceProject(cmd *cobra.Command) *cobra.Command {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[initNoWorkspaceProject] = "true"
	return cmd
}

const budgetJSONHelp = "one object: scope (org or project), project (null for the organisation), limit_micro_eur and percent (null without a\n" +
	"budget), spent_micro_eur (this calendar month, UTC) and warn_at_percent. Amounts are micro-euro (1 EUR = 1000000)."

func budgetCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "budget",
		Short: "Set a monthly budget for the organisation or a project",
		Long: `A monthly budget for the whole organisation, or for one project with --project.

When the spending of the calendar month (UTC) reaches a share of it, a mail goes out.
A budget warns; it never stops an app. To limit what an AI agent may spend, which does
stop it, see "heroctl agents budget".

The project of an active workspace is not used here: without --project these commands
are always about the organisation.`,
	}
	cmd.AddCommand(budgetShowCmd(deps), budgetSetCmd(deps), budgetRmCmd(deps))
	return cmd
}

func budgetShowCmd(deps *Deps) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:     "show [--project <project>]",
		Short:   "Show the budget and what was spent this month",
		Example: "  heroctl budget show\n  heroctl budget show --project my-project",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if project == "" {
				b, err := deps.Client.GetOrgBudget(cmd.Context())
				if err != nil {
					return fmt.Errorf("get budget: %w", err)
				}
				return printBudget(cmd, orgBudgetJSON(b))
			}
			p, err := resolveProject(cmd.Context(), deps, project)
			if err != nil {
				return err
			}
			b, err := deps.Client.GetProjectBudget(cmd.Context(), p.ID)
			if err != nil {
				return fmt.Errorf("get project budget: %w", err)
			}
			return printBudget(cmd, projectBudgetJSON(p.Name, b))
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Project (default: the whole organisation)")
	return noWorkspaceProject(withJSON(cmd, budgetJSONHelp))
}

func budgetSetCmd(deps *Deps) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "set <euro> [--project <project>]",
		Short: "Set the monthly budget",
		Long: `Sets the monthly budget in euros, for the whole organisation or for one project. It
replaces the one before. Only an owner or admin sets the organisation's budget.`,
		Example: "  heroctl budget set 50\n  heroctl budget set 12.50 --project my-project",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			eur, err := budgetAmount(args[0])
			if err != nil {
				return err
			}
			if project == "" {
				b, err := deps.Client.SetOrgBudget(cmd.Context(), eur)
				if err != nil {
					return fmt.Errorf("set budget: %w", err)
				}
				return printBudget(cmd, orgBudgetJSON(b))
			}
			p, err := resolveProject(cmd.Context(), deps, project)
			if err != nil {
				return err
			}
			b, err := deps.Client.SetProjectBudget(cmd.Context(), p.ID, eur)
			if err != nil {
				return fmt.Errorf("set project budget: %w", err)
			}
			return printBudget(cmd, projectBudgetJSON(p.Name, b))
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Project (default: the whole organisation)")
	return noWorkspaceProject(withJSON(cmd, "the budget as saved, "+budgetJSONHelp))
}

func budgetRmCmd(deps *Deps) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "rm [--project <project>]",
		Short: "Remove the monthly budget",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			what, res := "The organisation", budgetRemovedJSON{Scope: "org", Removed: true}
			// The amount is read first: once removed, nobody could look it up again.
			var was *int64
			if project == "" {
				if b, err := deps.Client.GetOrgBudget(cmd.Context()); err == nil && b.LimitMicroEUR > 0 {
					was = &b.LimitMicroEUR
				}
				if _, err := deps.Client.SetOrgBudget(cmd.Context(), 0); err != nil {
					return fmt.Errorf("remove budget: %w", err)
				}
			} else {
				p, err := resolveProject(cmd.Context(), deps, project)
				if err != nil {
					return err
				}
				if b, err := deps.Client.GetProjectBudget(cmd.Context(), p.ID); err == nil {
					was = b.LimitMicroEUR
				}
				if err := deps.Client.DeleteProjectBudget(cmd.Context(), p.ID); err != nil {
					return fmt.Errorf("remove project budget: %w", err)
				}
				what, res.Scope, res.Project = "Project "+p.Name, "project", &p.Name
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, res)
			}
			if was == nil {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s has no budget.\n", what)
				return nil
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s has no budget any more. It was %s EUR.\n", what, formatEuro(*was))
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Project (default: the whole organisation)")
	return noWorkspaceProject(withJSON(cmd, "one object: scope (org or project), project (null for the organisation), removed (true). A project without a budget is\n"+
		"an error."))
}

// budgetAmount reads the euros of a budget. The upper bound is the server's.
func budgetAmount(s string) (float64, error) {
	text, err := normalizeEuroAmount(s)
	if err != nil {
		return 0, err
	}
	eur, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return 0, fmt.Errorf("amount %q: %w", s, err)
	}
	if eur == 0 {
		return 0, fmt.Errorf("a budget must be above 0; remove it with: heroctl budget rm")
	}
	return eur, nil
}

type budgetJSON struct {
	Scope         string  `json:"scope"`
	Project       *string `json:"project"`
	LimitMicroEUR *int64  `json:"limit_micro_eur"`
	SpentMicroEUR int64   `json:"spent_micro_eur"`
	Percent       *int    `json:"percent"`
	WarnAtPercent []int   `json:"warn_at_percent"`
}

type budgetRemovedJSON struct {
	Scope   string  `json:"scope"`
	Project *string `json:"project"`
	Removed bool    `json:"removed"`
}

func orgBudgetJSON(b *client.OrgBudget) budgetJSON {
	out := budgetJSON{Scope: "org", SpentMicroEUR: b.SpentMicroEUR, WarnAtPercent: append([]int{}, b.NoticeAt...)}
	if b.LimitMicroEUR > 0 {
		out.LimitMicroEUR, out.Percent = &b.LimitMicroEUR, &b.Percent
	}
	return out
}

func projectBudgetJSON(name string, b *client.ProjectBudget) budgetJSON {
	return budgetJSON{Scope: "project", Project: &name, LimitMicroEUR: b.LimitMicroEUR, SpentMicroEUR: b.SpentMicroEUR,
		Percent: b.Percent, WarnAtPercent: append([]int{}, b.WarnAt...)}
}

func printBudget(cmd *cobra.Command, b budgetJSON) error {
	if jsonMode(cmd) {
		return writeJSON(cmd, b)
	}
	out := cmd.OutOrStdout()
	who, flag := "the organisation", ""
	if b.Project != nil {
		who, flag = "project "+*b.Project, " --project "+*b.Project
	}
	_, _ = fmt.Fprintf(out, "Budget of %s, this month (UTC)\n", who)
	if b.LimitMicroEUR == nil {
		_, _ = fmt.Fprintf(out, "Spent:   %s EUR\nBudget:  none. Set one with: heroctl budget set <euro>%s\n", formatEuro(b.SpentMicroEUR), flag)
		return nil
	}
	percent := 0
	if b.Percent != nil {
		percent = *b.Percent
	}
	_, _ = fmt.Fprintf(out, "Spent:   %s EUR (%d%%)\nBudget:  %s EUR\n", formatEuro(b.SpentMicroEUR), percent, formatEuro(*b.LimitMicroEUR))
	if len(b.WarnAtPercent) > 0 {
		at := make([]string, len(b.WarnAtPercent))
		for i, p := range b.WarnAtPercent {
			at[i] = fmt.Sprintf("%d%%", p)
		}
		_, _ = fmt.Fprintf(out, "Mail at: %s. A budget warns, it stops nothing.\n", strings.Join(at, ", "))
	}
	return nil
}
