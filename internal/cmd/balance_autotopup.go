package cmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

const autoTopupJSONHelp = "one object: configured (false before the first setup, then everything else is null or false), enabled, payment_method,\n" +
	"amount_eur and threshold_eur (decimal strings), schedule (none, weekly or monthly), next_run_at, last_charge_at and last_error."

func balanceAutoTopupCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auto-topup",
		Short: "Top up the balance automatically",
		Long: `Tops the balance up by itself: when it falls below a threshold, every week or month, or
both. Without a subcommand it shows the settings.

  1. heroctl balance auto-topup setup 25
     opens a checkout for a first payment of 25 euros. It lands on the balance and leaves
     the payment method for the charges after it. You complete it in the browser.
  2. heroctl balance auto-topup set --threshold 10
     from then on charges that amount whenever the balance falls below 10 euros.

"off" pauses the charges and keeps the payment method, "remove" deletes both. Only an
owner or admin can change these settings.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := deps.Client.GetAutoTopup(cmd.Context())
			if err != nil {
				return fmt.Errorf("get auto top-up: %w", err)
			}
			return printAutoTopup(cmd, a)
		},
	}
	cmd.AddCommand(autoTopupSetupCmd(deps), autoTopupSetCmd(deps), autoTopupOffCmd(deps), autoTopupRemoveCmd(deps))
	return withJSON(cmd, autoTopupJSONHelp)
}

func autoTopupSetupCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "setup <amount>",
		Short: "Open the checkout of the first payment, which stores the payment method",
		Long: `Opens a checkout for a first payment. The amount lands on the balance like any top-up, and
the payment method stays for the automatic charges. Nothing is charged until you complete
the checkout in the browser, and nothing automatically until "auto-topup set".`,
		Example: "  heroctl balance auto-topup setup 25",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			amount, err := normalizeEuroAmount(args[0])
			if err != nil {
				return err
			}
			c, err := deps.Client.SetupAutoTopup(cmd.Context(), amount)
			if err != nil {
				if strings.Contains(err.Error(), "billing profile") {
					return errors.New("billing details are required before topping up.\nSet them with: heroctl billing set --help")
				}
				return fmt.Errorf("set up auto top-up: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, checkoutJSON{PaymentID: c.PaymentID, AmountEUR: c.AmountEUR, CheckoutURL: c.CheckoutURL})
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "First payment:  %s EUR\n\nComplete it here:\n%s\n\n", c.AmountEUR, c.CheckoutURL)
			_, _ = fmt.Fprintln(out, "Then switch the automatic top-up on, for example below 10 euros:\n  heroctl balance auto-topup set --threshold 10")
			return nil
		},
	}
	return withJSON(cmd, "one object: payment_id, amount_eur and checkout_url, where the payment is completed. Nothing is opened and nothing\n"+
		"is waited for.")
}

func autoTopupSetCmd(deps *Deps) *cobra.Command {
	var amount, threshold, schedule string
	cmd := &cobra.Command{
		Use:   "set [--amount EUR] [--threshold EUR] [--schedule weekly|monthly|none]",
		Short: "Switch the automatic top-up on or change it",
		Long: `Switches the automatic top-up on, or changes it. What you leave out stays as it is. It
needs a payment method (auto-topup setup) and a threshold, a schedule or both;
--threshold none removes the threshold.`,
		Example: "  heroctl balance auto-topup set --threshold 10\n  heroctl balance auto-topup set --amount 50 --schedule monthly --threshold none",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			f := cmd.Flags()
			if !f.Changed("amount") && !f.Changed("threshold") && !f.Changed("schedule") {
				return errors.New("set --amount, --threshold or --schedule")
			}
			var err error
			if f.Changed("amount") {
				if amount, err = normalizeEuroAmount(amount); err != nil {
					return fmt.Errorf("--amount: %w", err)
				}
			}
			if f.Changed("threshold") && threshold != "none" {
				if threshold, err = normalizeEuroAmount(threshold); err != nil {
					return fmt.Errorf("--threshold: %w", err)
				}
			}
			if f.Changed("schedule") && schedule != "none" && schedule != "weekly" && schedule != "monthly" {
				return fmt.Errorf("--schedule %q must be none, weekly or monthly", schedule)
			}
			return changeAutoTopup(cmd, deps, func(s *client.AutoTopupSettings) {
				s.Enabled = true
				if f.Changed("amount") {
					s.AmountEUR = amount
				}
				if f.Changed("threshold") {
					if s.ThresholdEUR = &threshold; threshold == "none" {
						s.ThresholdEUR = nil
					}
				}
				if f.Changed("schedule") {
					s.Schedule = schedule
				}
			})
		},
	}
	cmd.Flags().StringVar(&amount, "amount", "", "Euros to charge each time")
	cmd.Flags().StringVar(&threshold, "threshold", "", "Charge when the balance falls below this many euros; none removes it")
	cmd.Flags().StringVar(&schedule, "schedule", "", "Charge regularly: weekly, monthly or none")
	return withJSON(cmd, "the settings as saved, "+autoTopupJSONHelp)
}

func autoTopupOffCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "off",
		Short: "Pause the automatic top-up; the payment method stays",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return changeAutoTopup(cmd, deps, func(s *client.AutoTopupSettings) { s.Enabled = false })
		},
	}
	return withJSON(cmd, "the settings as saved, "+autoTopupJSONHelp)
}

func autoTopupRemoveCmd(deps *Deps) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "remove [--yes]",
		Short: "Switch the automatic top-up off and delete the payment method",
		Long: "Switches the automatic top-up off and revokes the stored payment method, so that nothing can be charged any more. Using it\n" +
			"again needs a new setup with a first payment.\n\n" + confirmHelp("what is deleted"),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ok, err := confirmDestructive(cmd, yes, "remove", "Switch the automatic top-up off and delete the stored payment method?",
				"heroctl balance auto-topup remove --yes")
			if err != nil || !ok {
				return err
			}
			if err := deps.Client.DeleteAutoTopup(cmd.Context()); err != nil {
				return fmt.Errorf("remove auto top-up: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, removedJSON{Removed: true})
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "The automatic top-up is off and the payment method is deleted.")
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip the confirmation (for scripts)")
	return withJSON(cmd, "one object: removed (true). Without --yes it refuses, before anything is sent.")
}

// changeAutoTopup reads the settings, applies change and saves them: the API replaces
// them as a whole.
func changeAutoTopup(cmd *cobra.Command, deps *Deps, change func(*client.AutoTopupSettings)) error {
	cur, err := deps.Client.GetAutoTopup(cmd.Context())
	if err != nil {
		return fmt.Errorf("get auto top-up: %w", err)
	}
	if !cur.Configured {
		return errors.New("there is no payment method yet; store one with a first payment: heroctl balance auto-topup setup <amount>")
	}
	s := client.AutoTopupSettings{Enabled: cur.Enabled, AmountEUR: cur.AmountEUR, ThresholdEUR: cur.ThresholdEUR, Schedule: cur.Schedule}
	change(&s)
	if s.Enabled && !cur.HasMandate {
		return errors.New("there is no payment method: the first payment is not completed, or the method was removed; open a new checkout with: heroctl balance auto-topup setup <amount>")
	}
	if s.Enabled && s.ThresholdEUR == nil && (s.Schedule == "" || s.Schedule == "none") {
		return errors.New("set a --threshold, a --schedule or both; to stop the charges use: heroctl balance auto-topup off")
	}
	saved, err := deps.Client.UpdateAutoTopup(cmd.Context(), s)
	if err != nil {
		return fmt.Errorf("save auto top-up: %w", err)
	}
	return printAutoTopup(cmd, saved)
}

func printAutoTopup(cmd *cobra.Command, a *client.AutoTopup) error {
	if jsonMode(cmd) {
		return writeJSON(cmd, autoTopupJSON{Configured: a.Configured, Enabled: a.Enabled, PaymentMethod: strOrNil(a.PaymentMethod),
			AmountEUR: strOrNil(a.AmountEUR), ThresholdEUR: a.ThresholdEUR, Schedule: strOrNil(a.Schedule), NextRunAt: a.NextRunAt,
			LastChargeAt: a.LastChargeAt, LastError: strOrNil(a.LastError)})
	}
	out := cmd.OutOrStdout()
	if !a.Configured {
		_, _ = fmt.Fprintln(out, "Automatic top-up: not set up. Start with: heroctl balance auto-topup setup <amount>")
		return nil
	}
	state := "off"
	if a.Enabled {
		state = "on"
	}
	method := a.PaymentMethod
	if !a.HasMandate {
		method = "none; store one with: heroctl balance auto-topup setup <amount>"
	}
	_, _ = fmt.Fprintf(out, "Automatic top-up:  %s\nPayment method:    %s\nAmount:            %s EUR\n", state, method, a.AmountEUR)
	if a.ThresholdEUR != nil {
		_, _ = fmt.Fprintf(out, "When below:        %s EUR\n", *a.ThresholdEUR)
	}
	if a.Schedule != "" && a.Schedule != "none" {
		_, _ = fmt.Fprintf(out, "Schedule:          %s\n", a.Schedule)
	}
	if a.NextRunAt != nil && a.Enabled {
		_, _ = fmt.Fprintf(out, "Next charge:       %s\n", localDate(*a.NextRunAt))
	}
	if a.LastChargeAt != nil {
		_, _ = fmt.Fprintf(out, "Last charge:       %s\n", localDate(*a.LastChargeAt))
	}
	if a.LastError != "" {
		_, _ = fmt.Fprintf(out, "Last error:        %s\n", a.LastError)
	}
	return nil
}

type autoTopupJSON struct {
	Configured    bool    `json:"configured"`
	Enabled       bool    `json:"enabled"`
	PaymentMethod *string `json:"payment_method"`
	AmountEUR     *string `json:"amount_eur"`
	ThresholdEUR  *string `json:"threshold_eur"`
	Schedule      *string `json:"schedule"`
	NextRunAt     *string `json:"next_run_at"`
	LastChargeAt  *string `json:"last_charge_at"`
	LastError     *string `json:"last_error"`
}

type removedJSON struct {
	Removed bool `json:"removed"`
}
