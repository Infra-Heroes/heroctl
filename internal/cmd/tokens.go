package cmd

import (
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func tokensCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tokens",
		Short: "Manage personal access tokens",
	}

	cmd.AddCommand(
		tokensCreateCmd(deps),
		tokensListCmd(deps),
		tokensDeleteCmd(deps),
		tokensRevokeAgentCmd(deps),
	)

	return cmd
}

func tokensCreateCmd(deps *Deps) *cobra.Command {
	var name string
	var scope string
	var expires int
	var project string
	var agent string

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new personal access token",
		Long: `Create a new personal access token.

With --agent it becomes an agent token for an AI agent: it lives a day unless
--expires says otherwise (30 at most), cannot have scope all, the audit log
names the agent next to you, and "heroctl tokens revoke-agent NAME" stops all
of that agent's tokens at once.`,
		Example: `  heroctl tokens create --name ci --scope deploy --project web
  heroctl tokens create --name claude --agent claude-code --scope read --project web`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()

			if scope != "deploy" && scope != "read" && scope != "all" {
				return fmt.Errorf("--scope must be deploy, read or all")
			}
			if expires < 0 || expires > 3650 {
				return fmt.Errorf("--expires must be between 1 and 3650 days, or 0 for no end date")
			}
			if agent != "" {
				if scope == "all" {
					return fmt.Errorf("an agent token cannot have scope all: use --scope read or deploy")
				}
				if expires > 30 {
					return fmt.Errorf("an agent token lives at most 30 days")
				}
			}
			opts := client.PATOptions{ExpiresInDays: expires, Agent: agent}
			if project != "" {
				p, err := resolveProject(ctx, deps, project)
				if err != nil {
					return err
				}
				opts.ProjectID = p.ID
			}

			pat, err := deps.Client.CreatePAT(ctx, name, scope, opts)
			if err != nil {
				return fmt.Errorf("create token: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, tokenCreatedJSON{TokenID: pat.ID, Name: pat.Name, Scope: pat.Scope, Token: pat.Token, CreatedAt: strOrNil(pat.CreatedAt),
					ExpiresAt: emptyToNil(pat.ExpiresAt), ProjectID: emptyToNil(pat.ProjectID), Project: strOrNil(project), Agent: emptyToNil(pat.Agent)})
			}

			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintln(out, "Token successfully created!")
			_, _ = fmt.Fprintf(out, "ID:      %s\n", pat.ID)
			_, _ = fmt.Fprintf(out, "Name:    %s\n", pat.Name)
			_, _ = fmt.Fprintf(out, "Scope:   %s\n", pat.Scope)
			if pat.Agent != nil {
				_, _ = fmt.Fprintf(out, "Agent:   %s (revoke all of its tokens: heroctl tokens revoke-agent %s)\n", *pat.Agent, *pat.Agent)
			}
			if project != "" {
				_, _ = fmt.Fprintf(out, "Project: %s (this token reaches no other project)\n", project)
			}
			_, _ = fmt.Fprintf(out, "Expires: %s\n", expiryText(pat.ExpiresAt))
			_, _ = fmt.Fprintln(out, "\nIMPORTANT: Copy this token now. It will not be shown again.")
			_, _ = fmt.Fprintf(out, "Token: %s\n", pat.Token)
			return nil
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "Name of the token (required)")
	cmd.Flags().StringVar(&scope, "scope", "deploy", "What the token may do: deploy (a pipeline), read (look, never change) or all")
	cmd.Flags().IntVar(&expires, "expires", 0, "Days until the token stops working (0: no end date)")
	cmd.Flags().StringVar(&project, "project", "", "Hold the token to this project; it reaches no other")
	cmd.Flags().StringVar(&agent, "agent", "", "Make it an agent token for this AI agent (lowercase name, e.g. claude-code)")
	_ = cmd.MarkFlagRequired("name")

	return withJSON(cmd, "one object: token_id, name, scope, token (the secret itself, shown only now), created_at, expires_at (null: never),\n"+
		"project_id and project (the name given with --project; null: the token reaches the whole org), agent (null: not an agent token).")
}

func tokensListCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List your personal access tokens",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()

			pats, err := deps.Client.ListPATs(ctx)
			if err != nil {
				return fmt.Errorf("list tokens: %w", err)
			}

			if len(pats) == 0 {
				if jsonMode(cmd) {
					return writeJSON(cmd, []tokenJSON{})
				}
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No personal access tokens found. Create one with: heroctl tokens create --name <name>")
				return nil
			}

			// Project names for the tokens held to one; best effort.
			names := map[string]string{}
			if projects, err := deps.Client.ListProjects(ctx); err == nil {
				for _, p := range projects {
					names[p.ID] = p.Name
				}
			}

			if jsonMode(cmd) {
				items := make([]tokenJSON, 0, len(pats))
				for _, pat := range pats {
					item := tokenJSON{TokenID: pat.ID, Name: pat.Name, Scope: pat.Scope, Agent: emptyToNil(pat.Agent), ProjectID: emptyToNil(pat.ProjectID),
						CreatedAt: strOrNil(pat.CreatedAt), LastUsedAt: strOrNil(pat.LastUsedAt), ExpiresAt: emptyToNil(pat.ExpiresAt), Expired: pat.Expired}
					if pat.ProjectID != nil {
						item.Project = strOrNil(names[*pat.ProjectID])
					}
					items = append(items, item)
				}
				return writeJSON(cmd, items)
			}

			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "ID\tNAME\tAGENT\tSCOPE\tPROJECT\tEXPIRES\tLAST USED")
			for _, pat := range pats {
				lastUsed := "never"
				if pat.LastUsedAt != "" {
					lastUsed = pat.LastUsedAt
				}
				project := "all"
				if pat.ProjectID != nil {
					project = names[*pat.ProjectID]
					if project == "" {
						project = "(deleted)"
					}
				}
				expiry := expiryText(pat.ExpiresAt)
				if pat.Expired {
					expiry = "EXPIRED"
				}
				agentName := "-"
				if pat.Agent != nil {
					agentName = *pat.Agent
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", pat.ID, pat.Name, agentName, pat.Scope, project, expiry, lastUsed)
			}
			return w.Flush()
		},
	}

	return withJSON(cmd, "an array, one object per token of yours: token_id, name, scope, agent, project_id and project (null: the token reaches\n"+
		"the whole org; project is also null for a project that is gone), created_at, last_used_at, expires_at (null: never), expired.\n"+
		"The tokens themselves are never in it.")
}

func tokensDeleteCmd(deps *Deps) *cobra.Command {
	var yes func() bool
	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete/revoke a personal access token by ID",
		Long: `Deletes a personal access token. Whatever uses it stops working at once. This cannot be undone.

` + confirmHelp("the token"),
		Example: `  heroctl tokens delete <token-id>
  heroctl tokens delete <token-id> --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			id := args[0]
			retry := fmt.Sprintf("heroctl tokens delete %s --yes", id)
			noTerminal := fmt.Errorf("deleting token %s needs confirmation and there is no terminal to ask on; to delete it, run: %s", id, retry)
			ok, err := confirmDestructiveWith(cmd, yes(), fmt.Sprintf("Delete token %s? Whatever uses it stops working at once; it cannot be undone.", id), noTerminal, retry)
			if err != nil || !ok {
				return err
			}

			if err := deps.Client.DeletePAT(ctx, id); err != nil {
				return fmt.Errorf("delete token: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, tokenDeletedJSON{TokenID: id, Deleted: true})
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Token %s deleted/revoked.\n", id)
			return nil
		},
	}
	yes = yesFlag(cmd, false)

	return withJSON(cmd, "one object: token_id, deleted (true). Without --yes it refuses, before anything is sent.")
}

func tokensRevokeAgentCmd(deps *Deps) *cobra.Command {
	var yes func() bool
	cmd := &cobra.Command{
		Use:   "revoke-agent <agent>",
		Short: "Revoke every token you handed to one AI agent",
		Long: `Revokes every token you handed to one AI agent. Anything that uses them stops working.

` + confirmHelp("the agent"),
		Example: `  heroctl tokens revoke-agent claude-code
  heroctl tokens revoke-agent claude-code --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			retry := fmt.Sprintf("heroctl tokens revoke-agent %s --yes", args[0])
			noTerminal := fmt.Errorf("revoking the tokens of agent %s needs confirmation and there is no terminal to ask on; to revoke them, run: %s", args[0], retry)
			ok, err := confirmDestructiveWith(cmd, yes(), fmt.Sprintf("Revoke every token you handed to agent %s? Anything that uses them stops working.", args[0]), noTerminal, retry)
			if err != nil || !ok {
				return err
			}
			n, err := deps.Client.RevokeAgentTokens(cmd.Context(), args[0])
			if err != nil {
				return fmt.Errorf("revoke agent tokens: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, agentTokensRevokedJSON{Agent: args[0], Revoked: n})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Revoked %d tokens of agent %s.\n", n, args[0])
			return nil
		},
	}
	yes = yesFlag(cmd, false)
	return withJSON(cmd, "one object: agent, revoked (how many tokens). Without --yes it refuses, before anything is sent.")
}

// expiryText: the date a token stops working, or that it does not.
func expiryText(at *string) string {
	if at == nil || *at == "" {
		return "never"
	}
	if len(*at) >= 10 {
		return (*at)[:10]
	}
	return *at
}
