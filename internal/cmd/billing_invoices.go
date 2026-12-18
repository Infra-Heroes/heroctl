package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func billingInvoicesCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "invoices",
		Short: "List the invoices and download them as PDF",
		Long: `Lists the invoices of the organisation, newest first. Every top-up is invoiced; a
payment from a moment ago may not have its invoice yet (see "heroctl balance payments").`,
		Example: "  heroctl billing invoices\n  heroctl billing invoices download 2026-0001",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			payments, err := deps.Client.ListPayments(cmd.Context())
			if err != nil {
				return fmt.Errorf("list invoices: %w", err)
			}
			items := make([]invoiceJSON, 0, len(payments))
			for _, p := range payments {
				if p.InvoiceNumber != "" {
					items = append(items, newInvoiceJSON(p))
				}
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, items)
			}
			out := cmd.OutOrStdout()
			if len(items) == 0 {
				_, _ = fmt.Fprintln(out, "No invoices yet.")
				return nil
			}
			w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "INVOICE\tDATE\tAMOUNT (EUR)\tVAT\tREFUNDED\tPAYMENT")
			for _, i := range items {
				vat := "-"
				switch {
				case i.VATReverseCharge:
					vat = "reverse charge"
				case i.VATRate != nil:
					vat = *i.VATRate + "%"
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", i.InvoiceNumber, localDate(derefOr(i.InvoicedAt, "-")),
					derefOr(i.AmountEUR, "-"), vat, derefOr(i.RefundedEUR, "-"), i.PaymentID)
			}
			return w.Flush()
		},
	}
	cmd.AddCommand(billingInvoicesDownloadCmd(deps))
	return withJSON(cmd, "an array, one object per invoice: invoice_number, invoiced_at, amount_eur (gross, a decimal string), vat_rate,\n"+
		"vat_reverse_charge, refunded_eur (null: not refunded) and payment_id.")
}

func billingInvoicesDownloadCmd(deps *Deps) *cobra.Command {
	var output string
	var creditNote, force bool
	cmd := &cobra.Command{
		Use:   "download <invoice>",
		Short: "Save an invoice as PDF",
		Long: `Saves the invoice with this number, or of this payment (tr_...), as a PDF: by default
<invoice>.pdf in the current directory. A file that exists is kept unless --force is
given. With --credit-note it saves the credit note of a refunded payment instead.`,
		Example: "  heroctl billing invoices download 2026-0001\n  heroctl billing invoices download 2026-0001 --output invoices/december.pdf",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			payments, err := deps.Client.ListPayments(cmd.Context())
			if err != nil {
				return fmt.Errorf("list invoices: %w", err)
			}
			p, err := findInvoice(payments, args[0])
			if err != nil {
				return err
			}
			get, suffix := deps.Client.GetInvoicePDF, ""
			if creditNote {
				get, suffix = deps.Client.GetCreditNotePDF, "-credit-note"
			}
			if output == "" {
				output = documentName(p.InvoiceNumber) + suffix + ".pdf"
			}
			if err := checkNewFile(output, force); err != nil {
				return err
			}
			b, err := get(cmd.Context(), p.MollieID)
			if err != nil {
				return fmt.Errorf("download invoice: %w", err)
			}
			if err := saveDocument(output, b, force); err != nil {
				return err
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, invoiceSavedJSON{InvoiceNumber: p.InvoiceNumber, PaymentID: p.MollieID, CreditNote: creditNote,
					savedFileJSON: savedFileJSON{File: output, Bytes: len(b)}})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Wrote %s\n", output)
			return nil
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "", "File to write (default: <invoice>.pdf)")
	cmd.Flags().BoolVar(&creditNote, "credit-note", false, "Save the credit note of a refund instead")
	cmd.Flags().BoolVar(&force, "force", false, "Overwrite the file if it exists")
	return withJSON(cmd, "one object: invoice_number, payment_id, credit_note, file and bytes.")
}

// findInvoice looks an invoice up by its number or by the payment it belongs to.
func findInvoice(payments []client.Payment, want string) (client.Payment, error) {
	for _, p := range payments {
		if p.MollieID != want && (p.InvoiceNumber == "" || !strings.EqualFold(p.InvoiceNumber, want)) {
			continue
		}
		if p.InvoiceNumber == "" {
			return p, fmt.Errorf("payment %s has no invoice yet (status: %s)", want, p.Status)
		}
		return p, nil
	}
	return client.Payment{}, fmt.Errorf("no invoice %q; see: heroctl billing invoices", want)
}

// documentName makes a file name of an invoice number, whose format is the payment
// provider's: nothing in it may lead out of the directory.
func documentName(s string) string {
	name := strings.Map(func(r rune) rune {
		if r == '-' || r == '_' || r == '.' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return r
		}
		return '-'
	}, s)
	if name = strings.TrimLeft(name, "."); name == "" {
		return "invoice"
	}
	return name
}

// checkNewFile refuses a file that exists, before anything is downloaded.
func checkNewFile(path string, force bool) error {
	if force {
		return nil
	}
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%s exists already (use --force to overwrite it)", path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// saveDocument writes a billing document for the user alone.
func saveDocument(path string, b []byte, force bool) error {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600) // #nosec G304 -- the user names the destination
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	return errors.Join(err, f.Close())
}

func derefOr(s *string, fallback string) string {
	if s == nil {
		return fallback
	}
	return *s
}

type invoiceJSON struct {
	InvoiceNumber    string  `json:"invoice_number"`
	InvoicedAt       *string `json:"invoiced_at"`
	AmountEUR        *string `json:"amount_eur"`
	VATRate          *string `json:"vat_rate"`
	VATReverseCharge bool    `json:"vat_reverse_charge"`
	RefundedEUR      *string `json:"refunded_eur"`
	PaymentID        string  `json:"payment_id"`
}

func newInvoiceJSON(p client.Payment) invoiceJSON {
	return invoiceJSON{InvoiceNumber: p.InvoiceNumber, InvoicedAt: strOrNil(p.InvoicedAt), AmountEUR: strOrNil(p.AmountEUR),
		VATRate: strOrNil(p.VATRate), VATReverseCharge: p.VATReverseCharge, RefundedEUR: strOrNil(p.RefundedEUR), PaymentID: p.MollieID}
}

type savedFileJSON struct {
	File  string `json:"file"`
	Bytes int    `json:"bytes"`
}

type invoiceSavedJSON struct {
	InvoiceNumber string `json:"invoice_number"`
	PaymentID     string `json:"payment_id"`
	CreditNote    bool   `json:"credit_note"`
	savedFileJSON
}
