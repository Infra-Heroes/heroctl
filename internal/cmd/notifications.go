package cmd

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// notificationsCmd manages where an organisation's alerts go besides email.
func notificationsCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "notifications",
		Aliases: []string{"channels"},
		Short:   "Alert channels: Slack, Teams, Discord or a signed webhook",
		Long: `Every alert of your deployments is mailed to the organisation's owners and
admins. A channel posts it to Slack, Microsoft Teams, Discord or your own https
endpoint as well. Only owners and admins can add, test or remove channels.

  heroctl notifications list
  heroctl notifications add ops --kind slack --url https://hooks.slack.com/services/...
  heroctl notifications test ops
  heroctl notifications delete ops

A webhook is signed: X-Hero-Signature is sha256=HMAC(key, "<X-Hero-Timestamp>.<body>").
The key is printed once, when the webhook is added.`,
	}
	cmd.AddCommand(notificationsListCmd(deps), notificationsAddCmd(deps), notificationsTestCmd(deps), notificationsDeleteCmd(deps))
	return cmd
}

func notificationsListCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the organisation's alert channels",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			list, err := deps.Client.ListNotificationChannels(cmd.Context())
			if err != nil {
				return fmt.Errorf("list channels: %w", err)
			}
			if jsonMode(cmd) {
				items := make([]channelJSON, 0, len(list))
				for _, c := range list {
					items = append(items, channelJSON{ChannelID: c.ID, Name: c.Name, Kind: c.Kind, Enabled: c.Enabled,
						LastSentAt: strOrNil(c.LastSentAt), LastError: strOrNil(c.LastError)})
				}
				return writeJSON(cmd, items)
			}
			if len(list) == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No alert channels; alerts go out by email. Add one with: heroctl notifications add <name> --kind slack --url <webhook-url>")
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "NAME\tKIND\tLAST DELIVERY")
			for _, c := range list {
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\n", c.Name, c.Kind, lastDelivery(c))
			}
			return tw.Flush()
		},
	}
	return withJSON(cmd, "an array, one object per channel: channel_id, name, kind, enabled, last_sent_at, last_error (null: none).\n"+
		"A channel's address and signing key are never in it.")
}

func lastDelivery(c client.NotificationChannel) string {
	switch {
	case c.LastError != "":
		return "failed: " + c.LastError
	case c.LastSentAt != "":
		return "ok " + c.LastSentAt
	}
	return "-"
}

func notificationsAddCmd(deps *Deps) *cobra.Command {
	var kind, url string
	cmd := &cobra.Command{
		Use:   "add <name>",
		Short: "Add an alert channel",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch kind {
			case "slack", "teams", "discord", "webhook":
			default:
				return fmt.Errorf("--kind must be slack, teams, discord or webhook")
			}
			if !strings.HasPrefix(url, "https://") {
				return fmt.Errorf("--url must start with https://")
			}
			if err := checkChannelName(args[0]); err != nil {
				return err
			}
			c, err := deps.Client.CreateNotificationChannel(cmd.Context(), args[0], kind, url)
			if err != nil {
				return fmt.Errorf("add channel: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, channelAddedJSON{ChannelID: c.ID, Name: c.Name, Kind: c.Kind, Enabled: c.Enabled, SigningKey: strOrNil(c.SigningKey)})
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Channel %q (%s) added. Check it with: heroctl notifications test %s\n", c.Name, c.Kind, c.Name)
			if c.SigningKey != "" {
				_, _ = fmt.Fprintf(out, "Signing key (shown only now): %s\n", c.SigningKey)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "", "slack, teams, discord or webhook (required)")
	cmd.Flags().StringVar(&url, "url", "", "The https URL to post to (required)")
	_ = cmd.MarkFlagRequired("kind")
	_ = cmd.MarkFlagRequired("url")
	return withJSON(cmd, "one object: channel_id, name, kind, enabled and signing_key (the secret that signs a webhook, shown only now;\n"+
		"null for the other kinds). The address given with --url is never repeated.")
}

func notificationsTestCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "test <name>",
		Short: "Send a test message to a channel",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkChannelName(args[0]); err != nil {
				return err
			}
			id, err := channelIDs(cmd.Context(), deps, args)
			if err != nil {
				return err
			}
			if err := deps.Client.TestNotificationChannel(cmd.Context(), id[0]); err != nil {
				return fmt.Errorf("test channel: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, channelTestedJSON{ChannelID: id[0], Name: args[0], Delivered: true})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Test message delivered to %q.\n", args[0])
			return nil
		},
	}
	return withJSON(cmd, "one object: channel_id, name, delivered (true; a message that did not arrive is an error).")
}

func notificationsDeleteCmd(deps *Deps) *cobra.Command {
	var yes func() bool
	cmd := &cobra.Command{
		Use:   "delete <name>",
		Short: "Remove an alert channel",
		Long: `Removes an alert channel. Alerts are no longer sent to it.

` + confirmHelp("the channel"),
		Example: `  heroctl notifications delete ops-slack
  heroctl notifications delete ops-slack --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkChannelName(args[0]); err != nil {
				return err
			}
			retry := fmt.Sprintf("heroctl notifications delete %s --yes", args[0])
			noTerminal := fmt.Errorf("deleting alert channel %q needs confirmation and there is no terminal to ask on; to delete it, run: %s", args[0], retry)
			if err := confirmRefusal(cmd, yes(), noTerminal, retry); err != nil {
				return err
			}
			id, err := channelIDs(cmd.Context(), deps, args)
			if err != nil {
				return err
			}
			ok, err := confirmDestructiveWith(cmd, yes(), fmt.Sprintf("Delete alert channel %q? Alerts are no longer sent to it.", args[0]), noTerminal, retry)
			if err != nil || !ok {
				return err
			}
			if err := deps.Client.DeleteNotificationChannel(cmd.Context(), id[0]); err != nil {
				return fmt.Errorf("delete channel: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, channelDeletedJSON{ChannelID: id[0], Name: args[0], Deleted: true})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Channel %q removed.\n", args[0])
			return nil
		},
	}
	yes = yesFlag(cmd, false)
	return withJSON(cmd, "one object: channel_id, name, deleted (true). Without --yes it refuses, before anything is sent.")
}

// noChannel is what an alert rule says instead of a channel's name: email only.
const noChannel = "none"

// checkChannelName refuses the reserved name where one channel is meant.
func checkChannelName(name string) error {
	if name == noChannel {
		return fmt.Errorf("%q is not a channel: the name is reserved for alert rules that only send email; see heroctl notifications list", name)
	}
	return nil
}

// channelIDs turns the channel names of an alert rule into ids. noChannel alone means
// no channel at all (email only) and gives an empty list.
func channelIDs(ctx context.Context, deps *Deps, names []string) ([]string, error) {
	if len(names) == 1 && names[0] == noChannel {
		return []string{}, nil
	}
	list, err := deps.Client.ListNotificationChannels(ctx)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	byName := make(map[string]string, len(list))
	for _, c := range list {
		byName[c.Name] = c.ID
	}
	ids := make([]string, 0, len(names))
	for _, n := range names {
		id, ok := byName[n]
		if !ok {
			return nil, fmt.Errorf("no alert channel named %q; see heroctl notifications list", n)
		}
		ids = append(ids, id)
	}
	return ids, nil
}
