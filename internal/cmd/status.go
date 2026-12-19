package cmd

import (
	"context"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func statusCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show everything you run at a glance: apps, balance, maintenance",
		Long: `Shows the apps of all your projects in one table, with what needs a look marked, and
above it the balance, what everything costs per hour and how long the balance lasts.
Announced maintenance is shown as a warning. Nothing is changed.

The balance is left out when your login may not see it. A project that cannot be read is
named, and the exit status is 1 then.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := readStatus(cmd.Context(), deps)
			if err != nil {
				return err
			}
			failed := projectErrors(s.projects)
			if jsonMode(cmd) {
				if err := writeJSON(cmd, newStatusJSON(s, failed)); err != nil {
					return err
				}
				return failed
			}
			if err := printStatus(cmd.OutOrStdout(), s); err != nil {
				return err
			}
			return failed
		},
	}
	return withJSON(cmd, `one object: org_id, org, balance (null if your login may not see it, else
spendable_micro_eur, burn_micro_eur_hour, hours_left, grace_until), running and
attention (numbers of apps), apps and error (only when a project could not be read).
Each app: project, app_name, kind (app or sandbox), status, vcpu, memory_mb, replicas,
url, attention (true if it needs a look) and notes (what is wrong or waiting). Amounts
are micro-euro (1 EUR = 1000000); a value that is not known is null.`)
}

// platformStatus is what status shows.
type platformStatus struct {
	org      *client.Org
	balance  *client.Balance // nil when it may not be read
	projects []perProject[client.AppSummary]
}

func readStatus(ctx context.Context, deps *Deps) (*platformStatus, error) {
	org, err := deps.Client.GetOrg(ctx)
	if err != nil {
		return nil, fmt.Errorf("get org: %w", err)
	}
	projects, err := deps.Client.ListProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	s := &platformStatus{org: org}
	// A deploy token may not see the balance, which is no reason to show nothing.
	if b, err := deps.Client.GetBalance(ctx, org.ID); err == nil {
		s.balance = b
	}
	s.projects = eachProject(ctx, projects, func(ctx context.Context, p client.Project) ([]client.AppSummary, error) {
		return deps.Client.ListApps(ctx, p.ID)
	})
	return s, nil
}

// needsAttention says whether an app is in a state its owner did not ask for. Stopped is
// one they did.
func needsAttention(a client.AppSummary) bool {
	if a.LatestAttempt != nil && a.LatestAttempt.Status == "failed" {
		return true
	}
	return a.Status == "failed" || a.Status == "error" || a.Status == "crashed"
}

// statusNotes is the remark on an app: appNotes, which says of a stopped app that nothing
// serves, is about what is wrong or waiting.
func statusNotes(a client.AppSummary) string {
	if a.Status == "stopped" && a.LatestAttempt == nil && a.Staged == nil {
		return ""
	}
	return appNotes(a)
}

// appURL is the public address of an app, "" without one.
func appURL(d client.Deployment) string {
	if d.ServiceScope == "internal" {
		return ""
	}
	if own := appDomains(d); len(own) > 0 {
		return "https://" + own[0]
	}
	if d.Hostname == "" {
		return ""
	}
	return "https://" + d.Hostname
}

// spendable is what is left to spend, also from an API without the breakdown.
func spendable(b *client.Balance) int64 {
	if b.SpendableMicroEUR != nil {
		return *b.SpendableMicroEUR
	}
	return b.MicroEUR
}

func (s *platformStatus) counts() (running, attention, total int) {
	for _, p := range s.projects {
		for _, a := range p.Rows {
			total++
			if a.Status == "running" {
				running++
			}
			if needsAttention(a) {
				attention++
			}
		}
	}
	return running, attention, total
}

func printStatus(out io.Writer, s *platformStatus) error {
	_, _ = fmt.Fprintf(out, "Org:      %s\n", s.org.Name)
	if b := s.balance; b != nil {
		printStatusBalance(out, b, time.Now())
	}
	running, attention, total := s.counts()
	_, _ = fmt.Fprintf(out, "Apps:     %d running of %d", running, total)
	if attention > 0 {
		_, _ = fmt.Fprintf(out, ", %d need a look (!)", attention)
	}
	_, _ = fmt.Fprint(out, "\n\n")
	if total == 0 {
		_, _ = fmt.Fprintln(out, "Nothing is deployed yet. Start with: heroctl init")
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "\tPROJECT\tAPP\tSTATUS\tSIZE\tADDRESS\tNOTES")
	for _, p := range s.projects {
		for _, a := range p.Rows {
			mark := ""
			if needsAttention(a) {
				mark = "!"
			}
			size := fmt.Sprintf("%d vCPU, %d MB", a.CPU, a.MemoryMB)
			if a.Replicas > 1 {
				size = fmt.Sprintf("%d x %s", a.Replicas, size)
			}
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", mark, p.Project.Name, a.AppName, a.Status, size, dash(appURL(a.Deployment)), statusNotes(a))
		}
	}
	return tw.Flush()
}

func printStatusBalance(out io.Writer, b *client.Balance, now time.Time) {
	if b.BillingMode == "internal" {
		_, _ = fmt.Fprintln(out, "Balance:  not needed, usage is only metered")
	} else {
		_, _ = fmt.Fprintf(out, "Balance:  %s EUR", formatEuro(spendable(b)))
		if b.HoursLeft != nil {
			_, _ = fmt.Fprintf(out, ", lasts about %s", roughDuration(*b.HoursLeft))
		}
		_, _ = fmt.Fprintln(out)
	}
	if b.BurnMicroEURHour != nil {
		_, _ = fmt.Fprintf(out, "Cost:     %s EUR per hour\n", formatEuroMicro(*b.BurnMicroEURHour))
	}
	if b.GraceUntil == "" || b.BillingMode == "internal" || spendable(b) > 0 {
		return
	}
	if t, err := time.Parse(time.RFC3339, b.GraceUntil); err == nil && !t.After(now) {
		_, _ = fmt.Fprintln(out, "Warning:  the balance is used up and deployments are stopped. Top up with: heroctl balance topup <amount>")
		return
	}
	_, _ = fmt.Fprintf(out, "Warning:  the balance is used up, deployments stop after %s. Top up with: heroctl balance topup <amount>\n", localDate(b.GraceUntil))
}

type statusJSON struct {
	OrgID     string             `json:"org_id"`
	Org       string             `json:"org"`
	Balance   *statusBalanceJSON `json:"balance"`
	Running   int                `json:"running"`
	Attention int                `json:"attention"`
	Apps      []statusAppJSON    `json:"apps"`
	Error     string             `json:"error,omitempty"`
}

type statusBalanceJSON struct {
	SpendableMicroEUR int64    `json:"spendable_micro_eur"`
	BurnMicroEURHour  *int64   `json:"burn_micro_eur_hour"`
	HoursLeft         *float64 `json:"hours_left"`
	GraceUntil        *string  `json:"grace_until"`
}

type statusAppJSON struct {
	Project   string  `json:"project"`
	AppName   string  `json:"app_name"`
	Kind      string  `json:"kind"`
	Status    string  `json:"status"`
	VCPU      int32   `json:"vcpu"`
	MemoryMB  int32   `json:"memory_mb"`
	Replicas  int32   `json:"replicas"`
	URL       *string `json:"url"`
	Attention bool    `json:"attention"`
	Notes     *string `json:"notes"`
}

func newStatusJSON(s *platformStatus, failed error) statusJSON {
	running, attention, total := s.counts()
	out := statusJSON{OrgID: s.org.ID, Org: s.org.Name, Running: running, Attention: attention, Apps: make([]statusAppJSON, 0, total)}
	if b := s.balance; b != nil {
		out.Balance = &statusBalanceJSON{SpendableMicroEUR: spendable(b), BurnMicroEURHour: b.BurnMicroEURHour, HoursLeft: b.HoursLeft, GraceUntil: strOrNil(b.GraceUntil)}
	}
	for _, p := range s.projects {
		for _, a := range p.Rows {
			out.Apps = append(out.Apps, statusAppJSON{Project: p.Project.Name, AppName: a.AppName, Kind: firstNonEmpty(a.Kind, "app"), Status: a.Status,
				VCPU: a.CPU, MemoryMB: a.MemoryMB, Replicas: a.Replicas, URL: strOrNil(appURL(a.Deployment)), Attention: needsAttention(a), Notes: strOrNil(statusNotes(a))})
		}
	}
	if failed != nil {
		out.Error = failed.Error()
	}
	return out
}
