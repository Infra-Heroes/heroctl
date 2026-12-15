package cmd

import (
	"context"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/workspace"
)

// selectOrg points the client at the organisation from --org, HERO_ORG or the
// workspace, in that order. A name is looked up among the caller's orgs.
func selectOrg(ctx context.Context, c *client.Client, flag, saved string) error {
	org := flag
	if org == "" {
		org = os.Getenv("HERO_ORG")
	}
	if org == "" {
		c.SetOrg(saved)
		return nil
	}
	o, err := findOrg(ctx, c, org)
	if err != nil {
		return err
	}
	c.SetOrg(o.ZitadelID)
	return nil
}

// findOrg finds one of the caller's organisations by name, id or Zitadel id.
func findOrg(ctx context.Context, c *client.Client, want string) (client.MyOrg, error) {
	orgs, err := c.ListMyOrgs(ctx)
	if err != nil {
		return client.MyOrg{}, fmt.Errorf("list orgs: %w", err)
	}
	for _, o := range orgs {
		if strings.EqualFold(o.Name, want) || o.ID == want || o.ZitadelID == want {
			return o, nil
		}
	}
	return client.MyOrg{}, fmt.Errorf("you are not a member of an org %q (heroctl orgs list)", want)
}

func orgsListCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the orgs you belong to; * marks the one in use",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			orgs, err := deps.Client.ListMyOrgs(cmd.Context())
			if err != nil {
				return fmt.Errorf("list orgs: %w", err)
			}
			if jsonMode(cmd) {
				items := make([]myOrgJSON, 0, len(orgs))
				for _, o := range orgs {
					items = append(items, myOrgJSON{OrgID: o.ID, ZitadelID: o.ZitadelID, Name: o.Name, Role: o.Role, Current: o.Current})
				}
				return writeJSON(cmd, items)
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, " \tNAME\tROLE\tID")
			for _, o := range orgs {
				mark := " "
				if o.Current {
					mark = "*"
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", mark, o.Name, o.Role, o.ZitadelID)
			}
			return w.Flush()
		},
	}
	return withJSON(cmd, "an array, one object per org you belong to: org_id, zitadel_id, name, role, current (the one in use).\n"+
		"--org and HERO_ORG take a name, org_id or zitadel_id.")
}

func orgsSwitchCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "switch <org>",
		Short: "Use another of your orgs from now on (saved in the workspace)",
		Long: `Use another organisation you belong to for every following command of this
workspace. Give its name or id; "heroctl orgs switch -" goes back to the
login's own organisation. Works with a sign-in (heroctl login); an access token
belongs to one organisation.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var o client.MyOrg
			if args[0] != "-" {
				var err error
				if o, err = findOrg(cmd.Context(), deps.Client, args[0]); err != nil {
					return err
				}
			}
			if err := saveWorkspaceOrg(cmd, o); err != nil {
				return err
			}
			deps.Client.SetOrg(o.ZitadelID)
			if jsonMode(cmd) {
				return writeJSON(cmd, newOrgSwitched(o))
			}
			if o.Name == "" {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Back to your login's own org.")
			} else {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Now using org %s.\n", o.Name)
			}
			return nil
		},
	}
	return withJSON(cmd, "one object, the org used from now on: org_id, zitadel_id, name, role; all null after \"-\".")
}

// saveWorkspaceOrg stores the org in the active workspace.
func saveWorkspaceOrg(cmd *cobra.Command, o client.MyOrg) error {
	explicit := ""
	if f := cmd.Root().PersistentFlags().Lookup("workspace"); f != nil {
		explicit = f.Value.String()
	}
	if explicit == "" {
		explicit = os.Getenv("HERO_WORKSPACE")
	}
	f, err := workspace.Load()
	if err != nil {
		return err
	}
	name, ws, err := f.Active(explicit)
	if err != nil {
		return err
	}
	ws.Org, ws.OrgName = o.ZitadelID, o.Name
	f.Workspaces[name] = ws
	return f.Save()
}
