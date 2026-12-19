package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// topMinInterval keeps top from asking faster than the platform measures.
const topMinInterval = 2 * time.Second

// clearScreen moves to the top left corner and clears what is below.
const clearScreen = "\x1b[H\x1b[2J"

func topCmd(deps *Deps) *cobra.Command {
	var projectName, sortBy string
	var interval time.Duration
	var once bool
	cmd := &cobra.Command{
		Use:   "top",
		Short: "Show live what your apps use of their CPU and memory",
		Long: `Shows what every running app uses of the CPU and memory it was given, the busiest
first, and refreshes until you press Ctrl-C. It covers all your projects; --project
limits it to one.

CPU is the average over the app's instances, as the autoscaler sees it; memory is the sum
of them, next to what they were given. With --once, with --json and without a terminal it
prints one table and ends.

The course over time, and the network: heroctl deployments metrics <app>`,
		Example: "  heroctl top\n  heroctl top --project my-project --sort memory\n  heroctl top --once",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if sortBy != "cpu" && sortBy != "memory" && sortBy != "name" {
				return fmt.Errorf("--sort %q: use cpu, memory or name", sortBy)
			}
			if interval < topMinInterval {
				return fmt.Errorf("--interval must be at least %s", topMinInterval)
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			projects, err := topProjects(ctx, deps, projectName)
			if err != nil {
				return err
			}
			read := func() ([]topRow, error) { return readTop(ctx, deps, projects, sortBy) }
			switch {
			case jsonMode(cmd):
				rows, failed := read()
				out := topJSON{Apps: rows}
				if failed != nil {
					out.Error = failed.Error()
				}
				if err := writeJSON(cmd, out); err != nil {
					return err
				}
				return failed
			case once || !interactive():
				rows, failed := read()
				if err := printTop(cmd.OutOrStdout(), rows); err != nil {
					return err
				}
				return failed
			}
			return watchTop(ctx, cmd.OutOrStdout(), interval, read)
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Only this project (default: all of them)")
	cmd.Flags().StringVar(&sortBy, "sort", "cpu", "Order by cpu, memory or name")
	cmd.Flags().DurationVar(&interval, "interval", 5*time.Second, "How often to refresh, at least 2s")
	cmd.Flags().BoolVar(&once, "once", false, "Print one table and end")
	// Without --project top is about everything, whatever project the workspace names.
	cmd.Annotations = map[string]string{initNoWorkspaceProject: "true"}
	return withJSON(cmd, `one object: apps, and error (only when a project could not be read). Each app: project,
app_name, instances, vcpu and memory_mb (what one instance was given), cpu_percent (average
over the instances) and memory_bytes (their sum); both are null without a measurement.`)
}

// topRow is one running app.
type topRow struct {
	Project     string   `json:"project"`
	AppName     string   `json:"app_name"`
	Instances   int      `json:"instances"`
	VCPU        int32    `json:"vcpu"`
	MemoryMB    int32    `json:"memory_mb"`
	CPUPercent  *float64 `json:"cpu_percent"`
	MemoryBytes *float64 `json:"memory_bytes"`
}

type topJSON struct {
	Apps  []topRow `json:"apps"`
	Error string   `json:"error,omitempty"`
}

// memoryShare is the part of its memory an app uses, in percent; -1 if not known.
func (r topRow) memoryShare() float64 {
	if r.MemoryBytes == nil || r.MemoryMB <= 0 || r.Instances <= 0 {
		return -1
	}
	return *r.MemoryBytes / (float64(r.MemoryMB) * 1024 * 1024 * float64(r.Instances)) * 100
}

func topProjects(ctx context.Context, deps *Deps, name string) ([]client.Project, error) {
	if name != "" {
		p, err := resolveProject(ctx, deps, name)
		if err != nil {
			return nil, err
		}
		return []client.Project{*p}, nil
	}
	projects, err := deps.Client.ListProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	return projects, nil
}

func readTop(ctx context.Context, deps *Deps, projects []client.Project, sortBy string) ([]topRow, error) {
	got := eachProject(ctx, projects, func(ctx context.Context, p client.Project) ([]client.AppUsage, error) {
		return deps.Client.ListCurrentUsage(ctx, p.ID)
	})
	rows := []topRow{}
	for _, g := range got {
		for _, u := range g.Rows {
			if u.Allocations == 0 {
				continue
			}
			r := topRow{Project: g.Project.Name, AppName: u.AppName, Instances: u.Allocations, VCPU: u.VCPU, MemoryMB: u.MemoryMB, MemoryBytes: u.MemoryBytes}
			if u.CPUPercent != nil {
				avg := *u.CPUPercent / float64(u.Allocations)
				r.CPUPercent = &avg
			}
			rows = append(rows, r)
		}
	}
	key := func(r topRow) float64 {
		switch {
		case sortBy == "memory":
			return r.memoryShare()
		case sortBy == "cpu" && r.CPUPercent != nil:
			return *r.CPUPercent
		}
		return -1
	}
	// Stable over the projects' and apps' names, so rows do not jump without a reason.
	sort.SliceStable(rows, func(i, j int) bool { return key(rows[i]) > key(rows[j]) })
	return rows, projectErrors(got)
}

func printTop(w io.Writer, rows []topRow) error {
	if len(rows) == 0 {
		_, _ = fmt.Fprintln(w, "No app is running.")
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "PROJECT\tAPP\tINSTANCES\tCPU\t\tMEMORY\t\tOF")
	for _, r := range rows {
		cpu, cpuBar, mem, memBar := "-", "", "-", ""
		if r.CPUPercent != nil {
			cpu, cpuBar = formatMetric(*r.CPUPercent, "percent"), usageBar(*r.CPUPercent)
		}
		if share := r.memoryShare(); share >= 0 {
			mem, memBar = humanBytes(*r.MemoryBytes), usageBar(share)
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\t%s\t%s\t%s\n", r.Project, r.AppName, r.Instances, cpu, cpuBar, mem, memBar,
			humanBytes(float64(r.MemoryMB)*1024*1024*float64(r.Instances)))
	}
	return tw.Flush()
}

// usageBar draws a percentage as ten blocks.
func usageBar(percent float64) string {
	const width = 10
	n := min(max(int(percent/100*width+0.5), 0), width)
	return strings.Repeat("M-bM-^VM-^H", n) + strings.Repeat("M-bM-^VM-^Q", width-n)
}

// watchTop redraws the table until ctx ends. A reading that fails is shown and tried
// again: a short network problem must not end it.
func watchTop(ctx context.Context, w io.Writer, interval time.Duration, read func() ([]topRow, error)) error {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		rows, err := read()
		if ctx.Err() != nil {
			return nil
		}
		var denied *client.StatusError
		if len(rows) == 0 && errors.As(err, &denied) && (denied.Code == 401 || denied.Code == 403) {
			return err
		}
		var b strings.Builder
		_, _ = fmt.Fprintf(&b, "%sheroctl top  %s  every %s, Ctrl-C ends\n\n", clearScreen, time.Now().Format("15:04:05"), interval)
		_ = printTop(&b, rows)
		if err != nil {
			_, _ = fmt.Fprintf(&b, "\n%v\n", err)
		}
		_, _ = io.WriteString(w, b.String())
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}
