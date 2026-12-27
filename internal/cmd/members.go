package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func membersCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "members",
		Short: "Manage org members and invitations",
	}
	cmd.AddCommand(
		membersListCmd(deps),
		membersInviteCmd(deps),
		membersRemoveCmd(deps),
		membersSetRoleCmd(deps),
		membersInvitationsCmd(deps),
		membersTransferOwnerCmd(deps),
	)
	return cmd
}

func membersListCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List org members",
		RunE: func(cmd *cobra.Command, args []string) error {
			members, err := deps.Client.ListOrgMembers(cmd.Context())
			if err != nil {
				return err
			}
			if jsonMode(cmd) {
				items := make([]orgMemberJSON, 0, len(members))
				for _, m := range members {
					items = append(items, orgMemberJSON{PrincipalID: m.PrincipalID, PrincipalType: m.PrincipalType, Email: strOrNil(m.Email),
						Role: m.Role, CreatedAt: strOrNil(m.CreatedAt)})
				}
				return writeJSON(cmd, items)
			}
			out := cmd.OutOrStdout()
			if len(members) == 0 {
				_, _ = fmt.Fprintln(out, "No members.")
				return nil
			}
			_, _ = fmt.Fprintf(out, "%-42s  %-30s  %-8s\n", "PRINCIPAL ID", "EMAIL", "ROLE")
			_, _ = fmt.Fprintln(out, strings.Repeat("-", 86))
			for _, m := range members {
				_, _ = fmt.Fprintf(out, "%-42s  %-30s  %-8s\n", m.PrincipalID, m.Email, m.Role)
			}
			return nil
		},
	}
	return withJSON(cmd, "an array, one object per member: principal_id, principal_type, email, role, created_at.")
}

func membersInviteCmd(deps *Deps) *cobra.Command {
	var (
		role         string
		projectFlags []string
	)
	cmd := &cobra.Command{
		Use:   "invite <email>",
		Short: "Invite a user to the org by email",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			email := args[0]

			var projectRoles []client.ProjectRoleEntry
			for _, pf := range projectFlags {
				parts := strings.SplitN(pf, ":", 2)
				if len(parts) != 2 {
					return fmt.Errorf("invalid --project flag %q: expected <project-id>:<role>", pf)
				}
				if parts[1] != "editor" && parts[1] != "viewer" {
					return fmt.Errorf("project role must be 'editor' or 'viewer', got %q", parts[1])
				}
				projectRoles = append(projectRoles, client.ProjectRoleEntry{
					ProjectID: parts[0],
					Role:      parts[1],
				})
			}

			inv, err := deps.Client.CreateInvitation(cmd.Context(), client.CreateInvitationRequest{
				Email:        email,
				OrgRole:      role,
				ProjectRoles: projectRoles,
			})
			if err != nil {
				return err
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, invitationCreatedJSON{InvitationID: inv.ID, Token: inv.Token, Email: inv.Email, OrgRole: inv.OrgRole,
					ExpiresAt: strOrNil(inv.ExpiresAt), EmailSent: inv.EmailSent})
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Invitation created.\n")
			_, _ = fmt.Fprintf(out, "  Token:      %s\n", inv.Token)
			_, _ = fmt.Fprintf(out, "  Email:      %s\n", inv.Email)
			_, _ = fmt.Fprintf(out, "  Role:       %s\n", inv.OrgRole)
			_, _ = fmt.Fprintf(out, "  Expires at: %s\n", inv.ExpiresAt)
			_, _ = fmt.Fprint(out, invitationNextSteps(inv))
			return nil
		},
	}
	cmd.Flags().StringVar(&role, "role", "member", "Org role to assign: 'admin' or 'member'")
	cmd.Flags().StringArrayVar(&projectFlags, "project", nil, "Project access as <project-id>:<editor|viewer> (repeatable)")
	return withJSON(cmd, "one object: invitation_id, token (the secret the invited person accepts with; shown only now), email, org_role,\n"+
		"expires_at and email_sent (false: nobody was mailed, pass the token on yourself).")
}

func membersRemoveCmd(deps *Deps) *cobra.Command {
	var yes func() bool
	cmd := &cobra.Command{
		Use:   "remove <principalID>",
		Short: "Remove a member from the org",
		Long: `Removes a member from the organisation. They lose access to it and its projects.

` + confirmHelp("the member"),
		Example: `  heroctl members remove <principal-id>
  heroctl members remove <principal-id> --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			retry := fmt.Sprintf("heroctl members remove %s --yes", args[0])
			noTerminal := fmt.Errorf("removing member %s needs confirmation and there is no terminal to ask on; to remove them, run: %s", args[0], retry)
			ok, err := confirmDestructiveWith(cmd, yes(), fmt.Sprintf("Remove member %s from the organisation? They lose access to it and its projects.", args[0]), noTerminal, retry)
			if err != nil || !ok {
				return err
			}
			if err := deps.Client.RemoveOrgMember(cmd.Context(), args[0]); err != nil {
				return err
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, memberRemovedJSON{PrincipalID: args[0], Removed: true})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Member %s removed.\n", args[0])
			return nil
		},
	}
	yes = yesFlag(cmd, false)
	return withJSON(cmd, "one object: principal_id, removed (true). Without --yes it refuses, before anything is sent.")
}

func membersSetRoleCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "set-role <principalID> <admin|member>",
		Short: "Change an org member's role",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[1] != "admin" && args[1] != "member" {
				return fmt.Errorf("role must be 'admin' or 'member'")
			}
			if err := deps.Client.UpdateMemberRole(cmd.Context(), args[0], args[1]); err != nil {
				return err
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, memberRoleJSON{PrincipalID: args[0], Role: args[1]})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Member %s role set to %s.\n", args[0], args[1])
			return nil
		},
	}
	return withJSON(cmd, "one object: principal_id, role (the new role).")
}

func membersInvitationsCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "invitations",
		Short: "Manage pending invitations",
	}
	cmd.AddCommand(membersInvitationsListCmd(deps), membersInvitationsRevokeCmd(deps))
	return cmd
}

func membersInvitationsListCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List pending invitations",
		RunE: func(cmd *cobra.Command, args []string) error {
			invs, err := deps.Client.ListInvitations(cmd.Context())
			if err != nil {
				return err
			}
			if jsonMode(cmd) {
				items := make([]invitationJSON, 0, len(invs))
				for _, inv := range invs {
					items = append(items, invitationJSON{InvitationID: inv.ID, Email: inv.Email, OrgRole: inv.OrgRole, InvitedBy: strOrNil(inv.InvitedBy),
						ExpiresAt: strOrNil(inv.ExpiresAt), CreatedAt: strOrNil(inv.CreatedAt)})
				}
				return writeJSON(cmd, items)
			}
			out := cmd.OutOrStdout()
			if len(invs) == 0 {
				_, _ = fmt.Fprintln(out, "No pending invitations.")
				return nil
			}
			_, _ = fmt.Fprintf(out, "%-36s  %-30s  %-8s  %s\n", "ID", "EMAIL", "ROLE", "EXPIRES")
			_, _ = fmt.Fprintln(out, strings.Repeat("-", 70))
			for _, inv := range invs {
				_, _ = fmt.Fprintf(out, "%-36s  %-30s  %-8s  %s\n", inv.ID, inv.Email, inv.OrgRole, expiryLabel(inv.ExpiresAt, time.Now()))
			}
			return nil
		},
	}
	return withJSON(cmd, "an array, one object per pending invitation: invitation_id, email, org_role, invited_by, expires_at, created_at.\n"+
		"The invitation tokens are not in it.")
}

func membersInvitationsRevokeCmd(deps *Deps) *cobra.Command {
	var yes func() bool
	cmd := &cobra.Command{
		Use:   "revoke <id>",
		Short: "Revoke a pending invitation",
		Long: `Revokes a pending invitation. Its token stops working.

` + confirmHelp("the invitation"),
		Example: `  heroctl members invitations revoke <invitation-id>
  heroctl members invitations revoke <invitation-id> --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			retry := fmt.Sprintf("heroctl members invitations revoke %s --yes", id)
			noTerminal := fmt.Errorf("revoking invitation %s needs confirmation and there is no terminal to ask on; to revoke it, run: %s", id, retry)
			ok, err := confirmDestructiveWith(cmd, yes(), fmt.Sprintf("Revoke invitation %s? Its token stops working.", id), noTerminal, retry)
			if err != nil || !ok {
				return err
			}
			if err := deps.Client.RevokeInvitation(cmd.Context(), id); err != nil {
				return err
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, invitationRevokedJSON{InvitationID: id, Revoked: true})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Invitation %s revoked.\n", id)
			return nil
		},
	}
	yes = yesFlag(cmd, false)
	return withJSON(cmd, "one object: invitation_id, revoked (true). Without --yes it refuses, before anything is sent.")
}

// acceptInviteCmd is a top-level command for accepting an invitation token.
// Requires a logged-in session.
func acceptInviteCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "accept-invite <token>",
		Short: "Accept an org membership invitation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			accepted, err := deps.Client.AcceptInvitation(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, invitationAcceptedJSON{OrgID: accepted.OrgID, OrgRole: accepted.OrgRole, Email: accepted.Email})
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Invitation accepted. You are now a member of the org.")
			return nil
		},
	}
	return withJSON(cmd, "one object: org_id (the org you joined), org_role, email (the invited address). The token is not repeated.")
}

// expiryLabel is the expiry of an invitation, marked once it has passed: the list keeps
// such invitations until somebody revokes them, but nobody can accept them.
func expiryLabel(expiresAt string, now time.Time) string {
	if at, err := time.Parse(time.RFC3339, expiresAt); err == nil && !at.After(now) {
		return expiresAt + " (expired)"
	}
	return expiresAt
}

// invitationNextSteps says what happens next: the invitation was mailed, or the token has to
// be passed on by hand (no mail server, or an older hero-api that does not report it).
func invitationNextSteps(inv *client.InvitationCreated) string {
	if inv.EmailSent {
		return fmt.Sprintf("\nThe invitation was mailed to %s. They accept it with:\n  heroctl accept-invite %s\n%s", inv.Email, inv.Token, needsAccount)
	}
	return fmt.Sprintf("\nNo mail was sent. Share this token with %s. They should run:\n  heroctl accept-invite %s\n%s", inv.Email, inv.Token, needsAccount)
}

// needsAccount: an invitation creates no account, and only the invited address can accept it.
const needsAccount = "\nThey need an account with this address. Without one they first request a signup code at\n" +
	"https://infra-heroes.de/signup and run: heroctl signup\n"

// resolveMember finds an org member by e-mail address or principal ID.
func resolveMember(cmd *cobra.Command, deps *Deps, who string) (*client.OrgMember, error) {
	members, err := deps.Client.ListOrgMembers(cmd.Context())
	if err != nil {
		return nil, err
	}
	for i := range members {
		if members[i].PrincipalID == who || strings.EqualFold(members[i].Email, who) {
			return &members[i], nil
		}
	}
	return nil, fmt.Errorf("%s is not a member of this organisation (heroctl members list)", who)
}

func membersTransferOwnerCmd(deps *Deps) *cobra.Command {
	var yes func() bool
	cmd := &cobra.Command{
		Use:   "transfer-owner <email|principalID>",
		Short: "Hand the organisation to another member; you stay on as an admin",
		Long: "Hand the organisation to another member. Only its owner can, the member must\n" +
			"already belong to the organisation, and you stay on as an admin. Only the new\n" +
			"owner can hand it back.\n\n" + confirmHelp("who gets the organisation"),
		Example: `  heroctl members transfer-owner anna@example.com
  heroctl members transfer-owner anna@example.com --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			retry := fmt.Sprintf("heroctl members transfer-owner %s --yes", args[0])
			noTerminal := fmt.Errorf("handing the organisation to %s needs confirmation and there is no terminal to ask on; to hand it over, run: %s", args[0], retry)
			if err := confirmRefusal(cmd, yes(), noTerminal, retry); err != nil {
				return err
			}
			m, err := resolveMember(cmd, deps, args[0])
			if err != nil {
				return err
			}
			prompt := fmt.Sprintf("Hand the organisation to %s? You stay on as an admin, and only the new owner can hand it back.", m.Email)
			ok, err := confirmDestructiveWith(cmd, yes(), prompt, noTerminal, retry)
			if err != nil || !ok {
				return err
			}
			if err := deps.Client.TransferOwnership(cmd.Context(), m.PrincipalID); err != nil {
				return err
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, ownerTransferredJSON{PrincipalID: m.PrincipalID, Email: m.Email, Role: "owner"})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s now owns the organisation; you are an admin.\n", m.Email)
			return nil
		},
	}
	yes = yesFlag(cmd, false)
	return withJSON(cmd, "one object: principal_id, email, role (\"owner\": the new owner; you are an admin now). Without --yes it refuses,\n"+
		"before anything is sent.")
}
