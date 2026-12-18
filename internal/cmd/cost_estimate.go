package cmd

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/managed"
	"github.com/Infra-Heroes/heroctl/internal/toml"
)

// hoursPerMonth is the month the API estimates with (hero-api billing.go).
const hoursPerMonth = 730

// publicPricingTimeout bounds the one request of init, which must not wait for a
// price when it is offline.
const publicPricingTimeout = 3 * time.Second

// costShape is what an app reserves while it runs.
type costShape struct{ VCPU, MemoryMB, StorageGB int }

// heroCost is the size of a hero.toml: the app with its fewest and its most
// replicas, the databases next to it and the storage of both.
type heroCost struct {
	Min, Max costShape
	// MinReplicas and MaxReplicas are the replicas Min and Max are for.
	MinReplicas, MaxReplicas int
}

// costOf sums up cfg. volumeGB is the size of the attached volumes, which is not in
// the file.
func costOf(cfg *toml.HeroConfig, volumeGB int) (heroCost, error) {
	specs := make([]managed.Spec, len(cfg.Databases))
	for i, d := range cfg.Databases {
		specs[i] = managed.Spec{Name: d.Name, Engine: d.Engine, Version: d.VersionString(), SizeGB: d.SizeGB, Env: d.Env}
	}
	specs, err := managed.Validate(cfg.App.Name, specs)
	if err != nil {
		return heroCost{}, err
	}
	base := costShape{StorageGB: volumeGB}
	for _, s := range specs {
		eng := managed.Engines[s.Engine]
		base.VCPU += eng.CPU
		base.MemoryMB += eng.MemoryMB
		base.StorageGB += s.SizeGB
	}
	c := heroCost{MinReplicas: max(cfg.Deploy.MinReplicas, 1)}
	c.MaxReplicas = max(cfg.Deploy.MaxReplicas, c.MinReplicas)
	with := func(replicas int) costShape {
		return costShape{base.VCPU + replicas*cfg.Deploy.CPU, base.MemoryMB + replicas*cfg.Deploy.MemoryMB, base.StorageGB}
	}
	c.Min, c.Max = with(c.MinReplicas), with(c.MaxReplicas)
	return c, nil
}

// costPrices are the API's prices of a heroCost; Max equals Min for a fixed number
// of replicas.
type costPrices struct{ Min, Max client.CostEstimate }

// priceOf asks the API what c costs.
func priceOf(ctx context.Context, deps *Deps, c heroCost) (costPrices, error) {
	least, err := deps.Client.EstimateCost(ctx, c.Min.VCPU, c.Min.MemoryMB, c.Min.StorageGB)
	if err != nil {
		return costPrices{}, err
	}
	if c.Max == c.Min {
		return costPrices{*least, *least}, nil
	}
	most, err := deps.Client.EstimateCost(ctx, c.Max.VCPU, c.Max.MemoryMB, c.Max.StorageGB)
	if err != nil {
		return costPrices{}, err
	}
	return costPrices{*least, *most}, nil
}

// volumeSizes sums the size of the volumes cfg attaches. missing are those the
// project does not have.
func volumeSizes(ctx context.Context, deps *Deps, projectID string, cfg *toml.HeroConfig) (gb int, missing []string, err error) {
	if len(cfg.Volumes) == 0 {
		return 0, nil, nil
	}
	vols, err := deps.Client.ListVolumes(ctx, projectID)
	if err != nil {
		return 0, nil, fmt.Errorf("list volumes: %w", err)
	}
	size := make(map[string]int, len(vols))
	for _, v := range vols {
		size[v.Name] = v.SizeGB
	}
	for _, v := range cfg.Volumes {
		s, ok := size[v.Name]
		if !ok {
			missing = append(missing, v.Name)
		}
		gb += s
	}
	return gb, missing, nil
}

// euroRange is "10.22 EUR", or "10.22 to 20.44 EUR" when the two differ.
func euroRange(from, to int64, format func(int64) string) string {
	if from == to {
		return format(from) + " EUR"
	}
	return format(from) + " to " + format(to) + " EUR"
}

// sizeText is "1 vCPU, 512 MB, 5 GB storage".
func (s costShape) String() string {
	parts := []string{fmt.Sprintf("%d vCPU", s.VCPU), fmt.Sprintf("%d MB", s.MemoryMB)}
	if s.StorageGB > 0 {
		parts = append(parts, fmt.Sprintf("%d GB storage", s.StorageGB))
	}
	return strings.Join(parts, ", ")
}

// deployCostLine is the line deploy prints before it submits. It is a courtesy: when
// the price cannot be read it is empty, and the deploy goes on.
func deployCostLine(ctx context.Context, deps *Deps, projectID string, cfg *toml.HeroConfig) string {
	ctx, cancel := context.WithTimeout(ctx, publicPricingTimeout)
	defer cancel()
	gb, _, err := volumeSizes(ctx, deps, projectID, cfg)
	if err != nil {
		return ""
	}
	c, err := costOf(cfg, gb)
	if err != nil {
		return ""
	}
	p, err := priceOf(ctx, deps, c)
	if err != nil || p.Min.MonthlyMicroEUR <= 0 {
		return ""
	}
	line := fmt.Sprintf("Estimated cost: %s per month (%s per hour) while it runs",
		euroRange(p.Min.MonthlyMicroEUR, p.Max.MonthlyMicroEUR, formatEuro),
		euroRange(p.Min.HourlyMicroEUR, p.Max.HourlyMicroEUR, formatEuroMicro))
	if cfg.Deploy.ScaleToZero {
		line += "; asleep only its storage costs"
	}
	return line + "."
}

// initPricing reads the public rates; nil when they cannot be read. It needs no login
// and sends nothing about the app.
func initPricing(ctx context.Context, deps *Deps) *client.Pricing {
	if deps == nil || deps.ServerURL == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, publicPricingTimeout)
	defer cancel()
	p, err := client.New(deps.ServerURL, "", "", nil).GetPublicPricing(ctx)
	if err != nil || p.VCPUHourMicroEUR <= 0 {
		return nil
	}
	return p
}

// initCostLine prices the hero.toml init is about to write, or is empty. It works
// from the public rates, because init needs no login; volumes are not counted, as
// their size is chosen later.
func initCostLine(p *client.Pricing, heroToml string) string {
	if p == nil {
		return ""
	}
	cfg, err := toml.Parse(strings.NewReader(heroToml))
	if err != nil {
		return ""
	}
	c, err := costOf(cfg, 0)
	if err != nil {
		return ""
	}
	monthly := func(s costShape) int64 {
		return hoursPerMonth * (int64(s.VCPU)*p.VCPUHourMicroEUR + int64(s.MemoryMB)*p.GBRAMHourMicroEUR/1024 + int64(s.StorageGB)*p.GBDiskHourMicroEUR)
	}
	line := "about " + euroRange(monthly(c.Min), monthly(c.Max), formatEuro) + " per month"
	if cfg.Deploy.ScaleToZero {
		line += " if it never sleeps"
	}
	return line
}
