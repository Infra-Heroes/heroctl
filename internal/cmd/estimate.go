package cmd

import (
	"bytes"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func estimateCmd(deps *Deps) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "estimate [file]",
		Short: "Show what the app of a hero.toml costs, before you deploy it",
		Long: `Shows what the app described by a hero.toml costs per hour and per month (730 hours)
while it runs: the app with its replicas, its databases and their storage. With
min_replicas and max_replicas it shows both ends. Nothing is deployed.

The prices and the formula are the platform's, the same the bill is made with.
Scheduled jobs are not counted: they cost only while they run. The size of a volume
is not in hero.toml; with --project the volumes the project has are counted too.

"heroctl deploy" prints the same estimate before it submits.`,
		Example: "  heroctl estimate\n  heroctl estimate staging/hero.toml --project my-project",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			file := "hero.toml"
			if len(args) > 0 {
				file = args[0]
			}
			raw, err := os.ReadFile(file) // #nosec G304 -- reading the file the user named is the command
			if err != nil {
				return fmt.Errorf("read hero.toml: %w", err)
			}
			cfg, _, err := checkHeroFile(cmd.ErrOrStderr(), file, bytes.NewReader(raw))
			if err != nil {
				return err
			}
			gb, uncounted := 0, make([]string, 0, len(cfg.Volumes))
			if project == "" {
				for _, v := range cfg.Volumes {
					uncounted = append(uncounted, v.Name)
				}
			} else if len(cfg.Volumes) > 0 {
				p, err := resolveProject(cmd.Context(), deps, project)
				if err != nil {
					return err
				}
				var missing []string
				if gb, missing, err = volumeSizes(cmd.Context(), deps, p.ID, cfg); err != nil {
					return err
				}
				uncounted = append(uncounted, missing...)
			}
			cost, err := costOf(cfg, gb)
			if err != nil {
				return fmt.Errorf("%s: %w", file, err)
			}
			prices, err := priceOf(cmd.Context(), deps, cost)
			if err != nil {
				return fmt.Errorf("estimate cost: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, estimateJSON{
					File: file, AppName: cfg.App.Name, ScaleToZero: cfg.Deploy.ScaleToZero, UncountedVolumes: uncounted,
					Min: newEstimateEnd(cost.MinReplicas, cost.Min, prices.Min), Max: newEstimateEnd(cost.MaxReplicas, cost.Max, prices.Max),
				})
			}
			out := cmd.OutOrStdout()
			size, replicas := cost.Min.String(), fmt.Sprint(cost.MinReplicas)
			if cost.Max != cost.Min {
				size, replicas = size+" to "+cost.Max.String(), fmt.Sprintf("%d to %d", cost.MinReplicas, cost.MaxReplicas)
			}
			_, _ = fmt.Fprintf(out, "App:        %s\nReplicas:   %s\nSize:       %s\n", cfg.App.Name, replicas, size)
			_, _ = fmt.Fprintf(out, "Per hour:   %s\nPer month:  %s\n",
				euroRange(prices.Min.HourlyMicroEUR, prices.Max.HourlyMicroEUR, formatEuroMicro),
				euroRange(prices.Min.MonthlyMicroEUR, prices.Max.MonthlyMicroEUR, formatEuro))
			if cfg.Deploy.ScaleToZero {
				_, _ = fmt.Fprintln(out, "\nscale_to_zero: that is the cost while awake; asleep only the storage costs.")
			}
			if len(cfg.Jobs) > 0 {
				_, _ = fmt.Fprintln(out, "\nScheduled jobs are not counted; they cost while they run.")
			}
			if len(uncounted) > 0 {
				why := "give --project to count them"
				if project != "" {
					why = "the project has none of that name"
				}
				_, _ = fmt.Fprintf(out, "\nVolumes not counted: %s (%s).\n", strings.Join(uncounted, ", "), why)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Project whose volumes are counted too")
	return withJSON(cmd, "one object: file, app_name, scale_to_zero, uncounted_volumes (names whose size is not known), and min and max, the\n"+
		"cost with the fewest and the most replicas: replicas, vcpu, memory_mb, storage_gb (databases included), hourly_micro_eur,\n"+
		"monthly_micro_eur. Amounts are micro-euro (1 EUR = 1000000).")
}

type estimateJSON struct {
	File             string          `json:"file"`
	AppName          string          `json:"app_name"`
	ScaleToZero      bool            `json:"scale_to_zero"`
	UncountedVolumes []string        `json:"uncounted_volumes"`
	Min              estimateEndJSON `json:"min"`
	Max              estimateEndJSON `json:"max"`
}

type estimateEndJSON struct {
	Replicas        int   `json:"replicas"`
	VCPU            int   `json:"vcpu"`
	MemoryMB        int   `json:"memory_mb"`
	StorageGB       int   `json:"storage_gb"`
	HourlyMicroEUR  int64 `json:"hourly_micro_eur"`
	MonthlyMicroEUR int64 `json:"monthly_micro_eur"`
}

func newEstimateEnd(replicas int, s costShape, e client.CostEstimate) estimateEndJSON {
	return estimateEndJSON{Replicas: replicas, VCPU: s.VCPU, MemoryMB: s.MemoryMB, StorageGB: s.StorageGB,
		HourlyMicroEUR: e.HourlyMicroEUR, MonthlyMicroEUR: e.MonthlyMicroEUR}
}
