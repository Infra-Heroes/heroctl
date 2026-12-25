package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/managed"
	"github.com/Infra-Heroes/heroctl/internal/toml"
)

// labelCustomDomains is the label custom_domains of hero.toml is sent as.
const labelCustomDomains = "hero-custom-domains"

// planChange is one thing a deploy would do. From and To are nil where there is nothing
// to show: something new has no From, and the value of a variable is never shown.
type planChange struct {
	Op   string  `json:"op"` // add, change or remove
	What string  `json:"what"`
	From *string `json:"from"`
	To   *string `json:"to"`
}

// deployPlan is what deploy --dry-run found out.
type deployPlan struct {
	AppName string `json:"app_name"`
	Project string `json:"project"`
	// Action is create for an app that does not exist yet, else update.
	Action  string       `json:"action"`
	Changes []planChange `json:"changes"`
	Notes   []string     `json:"notes"`
	// Problems are what the deploy would stop on.
	Problems []string  `json:"problems"`
	Cost     *planCost `json:"cost"`
}

// planCost is the price per month while it runs, with the fewest and the most replicas.
// From is nil for a new app.
type planCost struct {
	FromMin *int64 `json:"from_min_micro_eur_month"`
	FromMax *int64 `json:"from_max_micro_eur_month"`
	ToMin   int64  `json:"to_min_micro_eur_month"`
	ToMax   int64  `json:"to_max_micro_eur_month"`
}

func (p *deployPlan) add(what, to string) {
	p.Changes = append(p.Changes, planChange{Op: "add", What: what, To: strOrNil(to)})
}

func (p *deployPlan) remove(what, from string) {
	p.Changes = append(p.Changes, planChange{Op: "remove", What: what, From: strOrNil(from)})
}

// compare records a setting that differs; a new app has no "from".
func (p *deployPlan) compare(what, from, to string) {
	switch {
	case p.Action == "create":
		p.add(what, to)
	case from != to:
		p.Changes = append(p.Changes, planChange{Op: "change", What: what, From: &from, To: &to})
	}
}

func (p *deployPlan) note(format string, a ...any) {
	p.Notes = append(p.Notes, fmt.Sprintf(format, a...))
}

func (p *deployPlan) problem(format string, a ...any) {
	p.Problems = append(p.Problems, fmt.Sprintf(format, a...))
}

// planState is what the platform has now, read once.
type planState struct {
	app         *client.DeploymentDetail // nil when the app does not exist
	deployments []client.Deployment
	volumes     []client.Volume
}

// runDryRun shows what a deploy would change. It only reads.
func runDryRun(cmd *cobra.Command, deps *Deps, o deployOptions, cfg *toml.HeroConfig, rules []client.EgressRule) error {
	ctx := cmd.Context()
	org, err := deps.Client.GetOrg(ctx)
	if err != nil {
		return fmt.Errorf("get org: %w", err)
	}
	project, err := resolveProject(ctx, deps, o.projectName)
	if err != nil {
		return err
	}
	state, err := readPlanState(ctx, deps, project.ID, cfg.App.Name)
	if err != nil {
		return err
	}
	image := o.imageRef
	if image == "" {
		image = builtImage(ctx, org.Name, project.Name)
	}
	p := &deployPlan{AppName: cfg.App.Name, Project: project.Name, Action: "create", Changes: []planChange{}, Notes: []string{}, Problems: []string{}}
	if state.app != nil {
		p.Action = "update"
	}
	if err := checkAgainstProject(ctx, deps, "hero.toml", o.projectName, cfg); err != nil {
		for line := range strings.SplitSeq(err.Error(), "\n") {
			p.problem("%s", line)
		}
	}
	existing, err := p.databases(cfg, state)
	if err != nil {
		return err
	}
	p.settings(cfg, state, deployRequest(cfg, image, nil, o.stage), o.imageRef == "")
	attachedGB := p.volumes(cfg, state)
	if o.stage {
		p.note("with --stage the version waits beside production until it is promoted; jobs are left alone")
	} else {
		p.jobs(cfg, state)
	}
	if err := p.network(ctx, deps, project, cfg.Network, rules); err != nil {
		return err
	}
	p.Cost = planCosts(ctx, deps, project.ID, cfg, state, existing, attachedGB)

	if jsonMode(cmd) {
		if err := writeJSON(cmd, p); err != nil {
			return err
		}
	} else {
		printPlan(cmd.OutOrStdout(), p)
	}
	if n := len(p.Problems); n > 0 {
		return fmt.Errorf("the deploy would fail: %d problem(s), see above", n)
	}
	return nil
}

func readPlanState(ctx context.Context, deps *Deps, projectID, app string) (*planState, error) {
	s := &planState{}
	d, err := deps.Client.GetDeploymentDetail(ctx, projectID, app)
	var status *client.StatusError
	switch {
	case err == nil:
		s.app = d
	case errors.As(err, &status) && status.Code == http.StatusNotFound:
	default:
		return nil, fmt.Errorf("get deployment: %w", err)
	}
	if s.deployments, err = deps.Client.ListDeployments(ctx, projectID); err != nil {
		return nil, fmt.Errorf("list deployments: %w", err)
	}
	if s.volumes, err = deps.Client.ListVolumes(ctx, projectID); err != nil {
		return nil, fmt.Errorf("list volumes: %w", err)
	}
	return s, nil
}

// databases plans the [[databases]] and hands the app their URLs, as the deploy does. It
// returns the ones that exist already.
func (p *deployPlan) databases(cfg *toml.HeroConfig, s *planState) ([]toml.DatabaseConfig, error) {
	specs, err := databaseSpecs(cfg)
	if err != nil {
		return nil, err
	}
	var existing []toml.DatabaseConfig
	newest := newestPerApp(s.deployments)
	for i, spec := range specs {
		n := managed.NamesFor(cfg.App.Name, spec.Name)
		at := slices.IndexFunc(newest, func(d client.Deployment) bool { return d.AppName == n.Deployment })
		switch {
		case at >= 0 && newest[at].Labels[managed.LabelEngine] == "":
			p.problem("database %q: a deployment called %q exists in this project and is not a managed database", spec.Name, n.Deployment)
		case at >= 0:
			existing = append(existing, cfg.Databases[i])
			if newest[at].Status == "stopped" {
				p.note("database %s is stopped and would be started", n.Deployment)
			}
		case slices.ContainsFunc(s.volumes, func(v client.Volume) bool { return v.Name == n.Volume }):
			p.problem("database %q: the volume %q exists without its deployment, so its password is not known any more", spec.Name, n.Volume)
		default:
			p.add("database "+n.Deployment, fmt.Sprintf("%s, %d GB", managed.Engines[spec.Engine].Image(spec.Version), spec.SizeGB))
		}
		if cfg.Env == nil {
			cfg.Env = map[string]string{}
		}
		cfg.Env[spec.Env] = "secret:" + n.URLKey
	}
	return existing, nil
}

// settings compares what the app is with what would be submitted.
func (p *deployPlan) settings(cfg *toml.HeroConfig, s *planState, req client.CreateDeploymentRequest, built bool) {
	var cur client.Deployment
	var sleeps *bool
	if s.app != nil {
		cur, sleeps = s.app.Deployment, s.app.ScaleToZero
		if v := s.app.Serving.Deployment; v != nil {
			if v.ID != cur.ID {
				p.note("the newest attempt is not the version that serves; variables, labels and replicas are compared with that attempt")
			}
			cur.Image, cur.CPU, cur.MemoryMB, cur.Port = v.Image, v.CPU, v.MemoryMB, v.Port
			cur.HealthPath, cur.HealthCheckType = v.HealthPath, v.HealthCheckType
		}
		if cur.Status == "stopped" && s.app.Serving.Deployment == nil {
			p.note("the app is stopped; the deploy starts it")
		}
	}
	p.compare("image", cur.Image, req.Image)
	if built && s.app != nil && cur.Image == req.Image {
		p.note("the image is built again under the same tag, from what is in this directory")
	}
	p.compare("cpu", vcpuText(int(cur.CPU)), vcpuText(req.CPU))
	p.compare("memory", mbText(int(cur.MemoryMB)), mbText(req.MemoryMB))
	p.compare("replicas", replicaText(int(cur.MinReplicas), int(cur.MaxReplicas)), replicaText(req.MinReplicas, req.MaxReplicas))
	if !cfg.Deploy.Worker {
		p.compare("port", strconv.Itoa(int(cur.Port)), strconv.Itoa(req.Port))
	}
	p.compare("health check", healthText(cur.HealthCheckType, cur.HealthPath), healthText(req.HealthCheckType, req.HealthPath))
	p.compare("visibility", scopeText(cur.ServiceScope), scopeText(req.ServiceScope))
	// Older APIs do not say whether the app may sleep.
	if s.app == nil || sleeps != nil {
		p.compare("scale to zero", switchText(sleeps != nil && *sleeps), switchText(req.ScaleToZero))
	}
	p.env(cur.Env, req.Env)
	p.labels(cur.Labels, req.Labels)
}

// env compares the variables by name; no value is ever shown.
func (p *deployPlan) env(cur, want map[string]string) {
	unknown := 0
	for _, k := range sortedKeys(want) {
		have, ok := cur[k]
		switch {
		case !ok:
			p.add("variable "+k, "")
		case have == maskedValue:
			unknown++
		case have != want[k]:
			p.Changes = append(p.Changes, planChange{Op: "change", What: "variable " + k})
		}
	}
	for _, k := range sortedKeys(cur) {
		if _, ok := want[k]; !ok {
			p.remove("variable "+k, "")
		}
	}
	if unknown > 0 {
		p.note("%d variable(s) could not be compared: the platform does not show their values", unknown)
	}
}

// labels compares the labels. A deploy without any keeps the ones the app has.
func (p *deployPlan) labels(cur, want map[string]string) {
	if len(want) == 0 {
		if cur[labelCustomDomains] != "" {
			p.note("hero.toml has no labels and no custom domains, so the app keeps its own: %s (custom_domains = [] removes them)", cur[labelCustomDomains])
		}
		return
	}
	name := func(k string) string {
		if k == labelCustomDomains {
			return "custom domains"
		}
		return "label " + k
	}
	for _, k := range sortedKeys(want) {
		if k == labelCustomDomains && want[k] == "" { // custom_domains = []
			if cur[k] != "" {
				p.remove(name(k), cur[k])
			}
			continue
		}
		if have, ok := cur[k]; !ok {
			p.add(name(k), want[k])
		} else {
			p.compare(name(k), have, want[k])
		}
	}
	for _, k := range sortedKeys(cur) {
		if _, ok := want[k]; !ok {
			p.remove(name(k), cur[k])
		}
	}
}

// volumes plans the [[volumes]]; missing ones are found by checkAgainstProject. It
// returns the size of what the app has attached now.
func (p *deployPlan) volumes(cfg *toml.HeroConfig, s *planState) (attachedGB int) {
	owner := map[string]string{}
	for _, d := range s.deployments {
		owner[d.ID] = d.AppName
	}
	wanted := map[string]string{}
	for _, v := range cfg.Volumes {
		wanted[v.Name] = v.Mount
	}
	for _, v := range s.volumes {
		mount, want := wanted[v.Name]
		holder := ""
		if v.AttachedDeploymentID != nil {
			holder = owner[*v.AttachedDeploymentID]
		}
		mine := holder != "" && holder == cfg.App.Name
		if mine {
			attachedGB += v.SizeGB
		}
		switch {
		case want && mine && v.MountPath != nil:
			p.compare("volume "+v.Name, *v.MountPath, mount)
		case want && holder != "" && !mine:
			p.problem("volume %s is attached to %s", v.Name, holder)
		case want && !mine:
			p.add("volume "+v.Name, mount)
		case mine:
			p.Changes = append(p.Changes, planChange{Op: "remove", What: "volume " + v.Name, From: v.MountPath})
			p.note("volume %s is not mounted any more; it and its data stay until you destroy it", v.Name)
		}
	}
	if len(cfg.Volumes) > 0 && s.app != nil {
		p.note("the app has volumes, so the running version stops before the new one starts: a short downtime")
	}
	return attachedGB
}

// jobs plans the [[jobs]].
func (p *deployPlan) jobs(cfg *toml.HeroConfig, s *planState) {
	have := map[string]client.Deployment{}
	for _, d := range jobsOf(s.deployments, cfg.App.Name) {
		have[d.AppName] = d
	}
	when := func(schedule, zone string) string { return schedule + " " + firstNonEmpty(zone, "UTC") }
	for _, j := range cfg.Jobs {
		name := j.AppName(cfg.App.Name)
		d, ok := have[name]
		delete(have, name)
		to := when(j.Schedule, j.Timezone)
		if !ok {
			p.add("job "+j.Name, to)
		} else if from := when(d.Labels[labelJobSchedule], d.Labels[labelJobTimezone]); from != to {
			p.compare("job "+j.Name, from, to)
		}
	}
	for _, d := range newestPerApp(s.deployments) {
		if _, gone := have[d.AppName]; gone {
			p.remove("job "+d.Labels[labelJobName], when(d.Labels[labelJobSchedule], d.Labels[labelJobTimezone]))
		}
	}
}

// network plans the project's outbound list.
func (p *deployPlan) network(ctx context.Context, deps *Deps, project *client.Project, n *toml.NetworkConfig, rules []client.EgressRule) error {
	if n == nil {
		return nil
	}
	cur, err := deps.Client.GetProjectEgress(ctx, project.ID)
	if err != nil {
		return fmt.Errorf("get network: %w", err)
	}
	from, to := networkText(cur.Mode, cur.Rules), networkText(n.Mode, rules)
	if from != to {
		p.Changes = append(p.Changes, planChange{Op: "change", What: "network of the project", From: &from, To: &to})
		p.note("the network list applies to every app in project %s", project.Name)
	}
	return nil
}

func networkText(mode string, rules []client.EgressRule) string {
	out := []string{mode}
	for _, r := range rules {
		out = append(out, formatRule(r))
	}
	return strings.Join(out, " ")
}

// planCosts prices the app as it is and as it would be, databases and volumes included;
// nil when the price cannot be read, which is no reason to show no plan.
func planCosts(ctx context.Context, deps *Deps, projectID string, cfg *toml.HeroConfig, s *planState, existing []toml.DatabaseConfig, attachedGB int) *planCost {
	ctx, cancel := context.WithTimeout(ctx, publicPricingTimeout)
	defer cancel()
	price := func(c *toml.HeroConfig, gb int) (costPrices, bool) {
		shape, err := costOf(c, gb)
		if err != nil {
			return costPrices{}, false
		}
		got, err := priceOf(ctx, deps, shape)
		return got, err == nil && got.Min.MonthlyMicroEUR > 0
	}
	gb, _, err := volumeSizes(ctx, deps, projectID, cfg)
	if err != nil {
		return nil
	}
	to, ok := price(cfg, gb)
	if !ok {
		return nil
	}
	out := &planCost{ToMin: to.Min.MonthlyMicroEUR, ToMax: to.Max.MonthlyMicroEUR}
	if s.app == nil {
		return out
	}
	now := *cfg
	now.Databases = existing
	now.Deploy.CPU, now.Deploy.MemoryMB = int(s.app.CPU), int(s.app.MemoryMB)
	now.Deploy.MinReplicas, now.Deploy.MaxReplicas = int(s.app.MinReplicas), int(s.app.MaxReplicas)
	if from, ok := price(&now, attachedGB); ok {
		out.FromMin, out.FromMax = &from.Min.MonthlyMicroEUR, &from.Max.MonthlyMicroEUR
	}
	return out
}
