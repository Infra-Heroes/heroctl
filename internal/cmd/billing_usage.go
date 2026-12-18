package cmd

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// usageOptions are the flags of heroctl billing usage.
type usageOptions struct {
	month, from, to, granularity string
	by                           []string
	csv, short, force            bool
	pdf                          string
}

func billingUsageCmd(deps *Deps) *cobra.Command {
	var o usageOptions
	cmd := &cobra.Command{
		Use:   "usage",
		Short: "Show what was spent, by project and app",
		Long: `Shows what the organisation was charged, from the same entries the balance is debited
from. By default: this month (UTC), one line per project and app, the most expensive
first.

  --month 2026-11                      a whole month
  --from 2026-12-01 --to 2026-12-07    whole days, the last one included; at most 93
  --by                                 project, deployment (the app), usage_type, resource,
                                       line_type, agent or label:KEY; several separated
                                       by commas. Storage belongs to a project and has no app.
  --granularity                        month, day or hour: one line per group and period

--csv prints the report as CSV, with one line per deployment of an app instead of one
per app. --pdf writes the monthly report as a PDF, the one that
is mailed; it needs --month and takes no other choice but --short.`,
		Example: "  heroctl billing usage\n  heroctl billing usage --month 2026-11 --by usage_type\n" +
			"  heroctl billing usage --from 2026-12-01 --to 2026-12-07 --granularity day\n" +
			"  heroctl billing usage --month 2026-11 --pdf usage-2026-11.pdf",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			q, err := o.query()
			if err != nil {
				return err
			}
			switch {
			case o.csv && jsonMode(cmd):
				return errors.New("--csv and --json do not go together")
			case o.pdf != "":
				return o.writePDF(cmd, deps)
			case o.csv:
				b, err := deps.Client.GetUsageCSV(cmd.Context(), q)
				if err != nil {
					return fmt.Errorf("get usage: %w", err)
				}
				_, err = cmd.OutOrStdout().Write(b)
				return err
			}
			r, err := deps.Client.GetUsage(cmd.Context(), q)
			if err != nil {
				return fmt.Errorf("get usage: %w", err)
			}
			r.Rows = mergeUsage(r.Rows)
			if jsonMode(cmd) {
				return writeJSON(cmd, newUsageJSON(r))
			}
			return printUsage(cmd, r)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.month, "month", "", "A whole month, YYYY-MM (default: this month so far)")
	f.StringVar(&o.from, "from", "", "First day, YYYY-MM-DD (UTC)")
	f.StringVar(&o.to, "to", "", "Last day, YYYY-MM-DD (UTC), included")
	f.StringSliceVar(&o.by, "by", []string{"project", "deployment"}, "What to group by")
	f.StringVar(&o.granularity, "granularity", "month", "One line per month, day or hour")
	f.BoolVar(&o.csv, "csv", false, "Print CSV")
	f.StringVar(&o.pdf, "pdf", "", "Write the monthly report to this PDF file (needs --month)")
	f.BoolVar(&o.short, "short", false, "With --pdf: the one-page version")
	f.BoolVar(&o.force, "force", false, "With --pdf: overwrite the file")
	return withJSON(cmd, "one object: from, to, granularity, group_by, total_micro_eur, settled_micro_eur (already debited), unsettled_micro_eur\n"+
		"and rows: period_start, period_end, project, app, usage_type, resource_kind, resource_id, line_type, agent, labels (null when not\n"+
		"grouped by it), usage_amount and unit (null when a row mixes usage types) and cost_micro_eur. Amounts are micro-euro\n"+
		"(1 EUR = 1000000). With --pdf: file and bytes.")
}

// query checks the flags and turns days into the half-open period the API takes.
func (o usageOptions) query() (client.UsageQuery, error) {
	q := client.UsageQuery{Granularity: o.granularity, GroupBy: o.by}
	if (o.short || o.force) && o.pdf == "" {
		return q, errors.New("--short and --force belong to --pdf")
	}
	if o.pdf != "" && (o.month == "" || o.csv) {
		return q, errors.New("--pdf needs --month YYYY-MM and does not go with --csv")
	}
	if o.month != "" {
		if o.from != "" || o.to != "" {
			return q, errors.New("give --month or --from and --to, not both")
		}
		m, err := time.Parse("2006-01", o.month)
		if err != nil {
			return q, fmt.Errorf("--month %q must be YYYY-MM", o.month)
		}
		q.From, q.To = m, m.AddDate(0, 1, 0)
		return q, nil
	}
	if o.from != "" {
		d, err := time.Parse("2006-01-02", o.from)
		if err != nil {
			return q, fmt.Errorf("--from %q must be YYYY-MM-DD", o.from)
		}
		q.From = d
	}
	if o.to != "" {
		d, err := time.Parse("2006-01-02", o.to)
		if err != nil {
			return q, fmt.Errorf("--to %q must be YYYY-MM-DD", o.to)
		}
		q.To = d.AddDate(0, 0, 1)
	}
	return q, nil
}

func (o usageOptions) writePDF(cmd *cobra.Command, deps *Deps) error {
	if err := checkNewFile(o.pdf, o.force); err != nil {
		return err
	}
	b, err := deps.Client.GetUsageReportPDF(cmd.Context(), o.month, o.short)
	if err != nil {
		return fmt.Errorf("get usage report: %w", err)
	}
	if err := saveDocument(o.pdf, b, o.force); err != nil {
		return err
	}
	if jsonMode(cmd) {
		return writeJSON(cmd, savedFileJSON{File: o.pdf, Bytes: len(b)})
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Wrote %s\n", o.pdf)
	return nil
}

// mergeUsage adds up the rows that differ only in what is not shown: the API groups an
// app by deployment, and every new version is a deployment of its own.
func mergeUsage(rows []client.UsageRow) []client.UsageRow {
	out := make([]client.UsageRow, 0, len(rows))
	at := map[string]int{}
	for _, r := range rows {
		agent := "-"
		if r.Agent != nil {
			agent = "=" + *r.Agent
		}
		// fmt prints a map in the order of its keys.
		key := fmt.Sprintf("%q %q %q %q %q %q %q %q %q", r.PeriodStart, r.ProjectName, r.AppName, r.UsageType, r.ResourceKind,
			r.ResourceID, r.LineType, agent, r.Labels)
		i, seen := at[key]
		if !seen {
			at[key] = len(out)
			out = append(out, r)
			continue
		}
		m := &out[i]
		m.CostMicroEUR += r.CostMicroEUR
		if m.UsageAmount == nil || r.UsageAmount == nil || m.Unit != r.Unit {
			m.UsageAmount, m.Unit = nil, ""
			continue
		}
		sum := *m.UsageAmount + *r.UsageAmount
		m.UsageAmount = &sum
	}
	return out
}

// usageColumns are the table columns of the groups, by the API's name of the group.
var usageColumns = map[string]struct {
	title string
	value func(client.UsageRow) string
}{
	"project":    {"PROJECT", func(r client.UsageRow) string { return r.ProjectName }},
	"deployment": {"APP", func(r client.UsageRow) string { return r.AppName }},
	"usage_type": {"USAGE", func(r client.UsageRow) string { return r.UsageType }},
	"line_type":  {"KIND", func(r client.UsageRow) string { return r.LineType }},
	"resource":   {"RESOURCE", func(r client.UsageRow) string { return strings.TrimSpace(r.ResourceKind + " " + r.ResourceID) }},
	"agent": {"AGENT", func(r client.UsageRow) string {
		if r.Agent == nil {
			return ""
		}
		return *r.Agent
	}},
}

func printUsage(cmd *cobra.Command, r *client.UsageReport) error {
	out := cmd.OutOrStdout()
	if len(r.Rows) == 0 {
		_, _ = fmt.Fprintf(out, "Nothing was charged from %s to %s (UTC).\n", utcDay(r.From, 0), utcDay(r.To, -time.Second))
		return nil
	}
	rows := append([]client.UsageRow{}, r.Rows...)
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].PeriodStart != rows[j].PeriodStart {
			return rows[i].PeriodStart < rows[j].PeriodStart
		}
		return rows[i].CostMicroEUR > rows[j].CostMicroEUR
	})
	_, _ = fmt.Fprintf(out, "Usage from %s to %s (UTC)\n\n", utcDay(r.From, 0), utcDay(r.To, -time.Second))
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	titles := []string{"PERIOD"}
	for _, g := range r.GroupBy {
		if c, ok := usageColumns[g]; ok {
			titles = append(titles, c.title)
		} else {
			titles = append(titles, strings.ToUpper(strings.TrimPrefix(g, "label:")))
		}
	}
	_, _ = fmt.Fprintln(w, strings.Join(append(titles, "AMOUNT", "COST (EUR)"), "\t"))
	for _, row := range rows {
		cells := []string{usagePeriod(row.PeriodStart, r.Granularity)}
		for _, g := range r.GroupBy {
			v := row.Labels[strings.TrimPrefix(g, "label:")]
			if c, ok := usageColumns[g]; ok {
				v = c.value(row)
			}
			cells = append(cells, dashIfEmpty(v))
		}
		amount := "-"
		if row.UsageAmount != nil {
			amount = strings.TrimSpace(fmt.Sprintf("%.2f %s", *row.UsageAmount, row.Unit))
		}
		_, _ = fmt.Fprintln(w, strings.Join(append(cells, amount, formatEuroMicro(row.CostMicroEUR)), "\t"))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "\nTotal: %s EUR", formatEuro(r.Totals.CostMicroEUR))
	if r.Totals.UnsettledMicroEUR != 0 {
		_, _ = fmt.Fprintf(out, " (%s EUR not yet taken from the balance)", formatEuro(r.Totals.UnsettledMicroEUR))
	}
	_, _ = fmt.Fprintln(out)
	return nil
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// utcDay is the day of an RFC 3339 time, shifted by d: the end of a period is the
// midnight after its last day.
func utcDay(ts string, d time.Duration) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return ts
	}
	return t.Add(d).UTC().Format("2006-01-02")
}

func usagePeriod(ts, granularity string) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return ts
	}
	layout := map[string]string{"hour": "2006-01-02 15:04", "month": "2006-01"}[granularity]
	if layout == "" {
		layout = "2006-01-02"
	}
	return t.UTC().Format(layout)
}

type usageJSON struct {
	From              string         `json:"from"`
	To                string         `json:"to"`
	Granularity       string         `json:"granularity"`
	GroupBy           []string       `json:"group_by"`
	TotalMicroEUR     int64          `json:"total_micro_eur"`
	SettledMicroEUR   int64          `json:"settled_micro_eur"`
	UnsettledMicroEUR int64          `json:"unsettled_micro_eur"`
	Rows              []usageRowJSON `json:"rows"`
}

type usageRowJSON struct {
	PeriodStart  string            `json:"period_start"`
	PeriodEnd    string            `json:"period_end"`
	Project      *string           `json:"project"`
	App          *string           `json:"app"`
	UsageType    *string           `json:"usage_type"`
	ResourceKind *string           `json:"resource_kind"`
	ResourceID   *string           `json:"resource_id"`
	LineType     *string           `json:"line_type"`
	Agent        *string           `json:"agent"`
	Labels       map[string]string `json:"labels"`
	UsageAmount  *float64          `json:"usage_amount"`
	Unit         *string           `json:"unit"`
	CostMicroEUR int64             `json:"cost_micro_eur"`
}

func newUsageJSON(r *client.UsageReport) usageJSON {
	out := usageJSON{From: r.From, To: r.To, Granularity: r.Granularity, GroupBy: append([]string{}, r.GroupBy...),
		TotalMicroEUR: r.Totals.CostMicroEUR, SettledMicroEUR: r.Totals.SettledMicroEUR, UnsettledMicroEUR: r.Totals.UnsettledMicroEUR,
		Rows: make([]usageRowJSON, 0, len(r.Rows))}
	for _, x := range r.Rows {
		out.Rows = append(out.Rows, usageRowJSON{PeriodStart: x.PeriodStart, PeriodEnd: x.PeriodEnd, Project: strOrNil(x.ProjectName),
			App: strOrNil(x.AppName), UsageType: strOrNil(x.UsageType), ResourceKind: strOrNil(x.ResourceKind), ResourceID: strOrNil(x.ResourceID),
			LineType: strOrNil(x.LineType), Agent: x.Agent, Labels: x.Labels, UsageAmount: x.UsageAmount, Unit: strOrNil(x.Unit),
			CostMicroEUR: x.CostMicroEUR})
	}
	return out
}
