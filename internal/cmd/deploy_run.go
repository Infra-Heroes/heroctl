package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/build"
	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/managed"
	"github.com/Infra-Heroes/heroctl/internal/toml"
)

// deployOptions are the flags of heroctl deploy.
type deployOptions struct {
	projectName, imageRef, preview, ttl string
	stage, yes                          bool
	// dryRun only shows what the deploy would change.
	dryRun bool
	// timeout is how long to wait for the deployment to become ready.
	timeout time.Duration
}

// runDeploy reads hero.toml, builds and pushes the image (unless --image
// names one), provisions databases, and deploys, waiting until the app is
// healthy.
func runDeploy(cmd *cobra.Command, deps *Deps, o deployOptions) error {
	ctx := cmd.Context()
	// With --json everything a person reads goes to stderr; stdout is the result.
	out := progressOut(cmd)
	// Before anything is built or submitted: a wait that cannot be met is not
	// worth a deployment.
	if err := parseWaitTimeout(o.timeout); err != nil {
		return err
	}
	heroCfg, netRules, err := loadDeployConfig(cmd.ErrOrStderr(), o)
	if err != nil {
		return err
	}
	if o.dryRun {
		return runDryRun(cmd, deps, o, heroCfg, netRules)
	}
	// A deploy with volumes stops the running version first and needs a yes. If
	// nobody can be asked, say so now, before anything is built or submitted.
	if len(heroCfg.Volumes) > 0 {
		if err := confirmRefusal(cmd, o.yes, volumesNoTerminal(o.projectName), volumesRetry(o.projectName)); err != nil {
			return err
		}
	}

	// 2. Get org (needed for image namespace).
	org, err := deps.Client.GetOrg(ctx)
	if err != nil {
		return fmt.Errorf("get org: %w", err)
	}

	// 3. Find project by name.
	project, err := resolveProject(ctx, deps, o.projectName)
	if err != nil {
		return err
	}
	// Before the build: an app that starts under the new list never runs
	// without it, and a list the platform refuses stops the deploy early.
	if err := applyNetwork(ctx, deps, cmd.ErrOrStderr(), project.ID, project.Name, heroCfg.Network, netRules); err != nil {
		return err
	}

	image, err := deployImage(ctx, out, deps, o.imageRef, org.Name, project.Name)
	if err != nil {
		return err
	}
	if err := provisionDatabases(ctx, out, deps, project.ID, heroCfg); err != nil {
		return err
	}
	volumeAttachments, err := resolveVolumes(ctx, out, deps, project.ID, heroCfg, o.projectName)
	if err != nil {
		return err
	}
	if ok, err := confirmVolumes(cmd, volumeAttachments, o); err != nil || !ok {
		return err
	}

	// 10. Create deployment.
	if line := deployCostLine(ctx, deps, project.ID, heroCfg); line != "" {
		_, _ = fmt.Fprintln(out, line)
	}
	_, _ = fmt.Fprintf(out, "Deploying to project %q (ID: %s)...\n", project.Name, project.ID)
	deployment, err := deps.Client.CreateDeployment(ctx, project.ID, deployRequest(heroCfg, image, volumeAttachments, o.stage))
	if err != nil {
		return deploymentError(err, o.projectName)
	}
	if o.stage {
		printStaged(out, heroCfg.App.Name, o.projectName, deployment.NextURL)
		if jsonMode(cmd) {
			target := waitTarget{ID: deployment.ID, ProjectID: project.ID, Project: o.projectName, App: heroCfg.App.Name}
			return writeJSON(cmd, newDeployResult(target, deployment, heroCfg, image, o, outcomeSubmitted, waitEnd{}, nil))
		}
		return nil
	}

	return waitHealthy(cmd, deps, project, heroCfg, deployment, image, o)
}

// deployRequest is what a deploy of cfg submits.
func deployRequest(cfg *toml.HeroConfig, image string, volumes []client.VolumeAttachment, staged bool) client.CreateDeploymentRequest {
	scope := "public"
	if cfg.Deploy.Private {
		scope = "internal"
	}
	return client.CreateDeploymentRequest{
		AppName:         cfg.App.Name,
		Image:           image,
		CPU:             cfg.Deploy.CPU,
		MemoryMB:        cfg.Deploy.MemoryMB,
		Port:            cfg.Deploy.Port,
		Env:             cfg.Env,
		Labels:          cfg.Labels,
		HealthPath:      cfg.Deploy.HealthPath,
		ScaleToZero:     cfg.Deploy.ScaleToZero,
		ServiceScope:    scope,
		HealthCheckType: firstNonEmpty(cfg.Deploy.HealthCheckType, "http"),
		HealthCheckPort: cfg.Deploy.HealthCheckPort,
		Volumes:         volumes,
		MinReplicas:     cfg.Deploy.MinReplicas,
		MaxReplicas:     cfg.Deploy.MaxReplicas,
		VerifyDomains:   cfg.App.VerifyDomains,
		Staged:          staged,
	}
}

// loadDeployConfig parses and checks hero.toml and applies --preview and
// --ttl to it.
func loadDeployConfig(w io.Writer, o deployOptions) (*toml.HeroConfig, []client.EgressRule, error) {
	if strings.ContainsAny(o.imageRef, " \t\r\n") {
		return nil, nil, fmt.Errorf("--image %q must not contain whitespace", o.imageRef)
	}

	// 1. Read and check hero.toml: the same checks as "heroctl validate".
	f, err := os.Open("hero.toml")
	if err != nil {
		return nil, nil, fmt.Errorf("hero.toml not found in current directory: %w", err)
	}
	heroCfg, netRules, err := checkHeroFile(w, "hero.toml", f)
	_ = f.Close()
	if err != nil {
		return nil, nil, err
	}
	if o.stage && o.preview != "" {
		return nil, nil, fmt.Errorf("--stage and --preview do not go together: a preview is a separate app already")
	}
	if o.ttl != "" && o.preview == "" {
		return nil, nil, fmt.Errorf("--ttl applies to a preview only (--preview NAME)")
	}
	if o.preview != "" {
		notes, err := applyPreview(heroCfg, o.preview)
		if err != nil {
			return nil, nil, err
		}
		if o.ttl != "" {
			until, err := previewExpiry(o.ttl, time.Now())
			if err != nil {
				return nil, nil, err
			}
			heroCfg.Labels[labelExpiresAt] = strconv.FormatInt(until.Unix(), 10)
			fmt.Fprintf(os.Stderr, "Preview: stops automatically at %s\n", until.Local().Format("2006-01-02 15:04"))
		}
		for _, n := range notes {
			fmt.Fprintf(os.Stderr, "Preview: %s\n", n)
		}
	}
	if o.preview != "" && heroCfg.Network != nil {
		// A preview shares the project with the real app; it must not
		// rewrite the project's outbound list.
		fmt.Fprintf(os.Stderr, "Preview: [network] is left out; the project's list stays as it is\n")
		heroCfg.Network = nil
	}

	if len(heroCfg.App.CustomDomains) > 0 {
		if heroCfg.Labels == nil {
			heroCfg.Labels = make(map[string]string)
		}
		heroCfg.Labels[labelCustomDomains] = strings.Join(heroCfg.App.CustomDomains, ",")
		for _, d := range heroCfg.App.CustomDomains {
			if isApex(d) {
				_, _ = fmt.Fprintf(w, "Warning: %s is a bare domain; it cannot be a CNAME to %s. Use a subdomain such as www.%s.\n", d, IngressHost, d)
			}
		}
	}

	return heroCfg, netRules, nil
}

// registryHost is where images are pushed: hero-api proxies /v2/, so it is the API's
// host, not the registry behind it.
func registryHost() string {
	serverURL := firstNonEmpty(os.Getenv("HERO_API_URL"), build.ServerURL)
	return strings.TrimPrefix(strings.TrimPrefix(serverURL, "https://"), "http://")
}

// builtImage is the reference an image built here gets,
// {registry}/{org}/{project}:{tag}: the tag is the short git commit, or the time outside
// of a repository.
func builtImage(ctx context.Context, orgName, projectName string) string {
	tag := strconv.FormatInt(time.Now().Unix(), 10)
	if out, err := exec.CommandContext(ctx, "git", "rev-parse", "--short", "HEAD").Output(); err == nil {
		tag = strings.TrimSpace(string(out))
	}
	return fmt.Sprintf("%s/%s/%s:%s", registryHost(), orgName, projectName, tag)
}

// deployImage builds, logs in and pushes the image of the current
// directory, or returns imageRef when one is given.
func deployImage(ctx context.Context, out io.Writer, deps *Deps, imageRef, orgName, projectName string) (string, error) {
	// With --image nothing is built or pushed: the deployment runs an image that
	// already exists, either one pushed earlier (by CI, say) or a public one.
	image := imageRef
	if imageRef == "" {
		// Detect container engine
		engine, err := detectContainerEngine()
		if err != nil {
			return "", err
		}

		// Build, log in, push.
		image = builtImage(ctx, orgName, projectName)
		registry := registryHost()
		login := func() error {
			creds, err := deps.Client.RegistryCredentials(ctx)
			if err != nil {
				return fmt.Errorf("get registry credentials: %w", err)
			}
			_, _ = fmt.Fprintf(out, "Logging into registry %s with %s...\n", registry, engine)
			// Password via stdin so it never appears in the process list.
			if err := runEngine(ctx, out, engine, creds.Password, "login", registry,
				"--username", creds.Username, "--password-stdin"); err != nil {
				return fmt.Errorf("docker login: %w", err)
			}
			return nil
		}
		if err := buildLoginPush(ctx, out, engine, image, login); err != nil {
			return "", err
		}
	} else {
		_, _ = fmt.Fprintf(out, "Deploying image %s without building.\n", image)
	}

	return image, nil
}

// databaseSpecs are the checked [[databases]] of hero.toml, in their order.
func databaseSpecs(cfg *toml.HeroConfig) ([]managed.Spec, error) {
	specs := make([]managed.Spec, len(cfg.Databases))
	for i, d := range cfg.Databases {
		specs[i] = managed.Spec{Name: d.Name, Engine: d.Engine, Version: d.VersionString(), SizeGB: d.SizeGB, Env: d.Env}
	}
	specs, err := managed.Validate(cfg.App.Name, specs)
	if err != nil {
		return nil, fmt.Errorf("hero.toml: %w", err)
	}
	for _, sp := range specs {
		if _, taken := cfg.Env[sp.Env]; taken {
			return nil, fmt.Errorf("hero.toml: [env] already sets %s, which database %q would receive its URL as; rename one of them (database env = \"...\")", sp.Env, sp.Name)
		}
	}
	return specs, nil
}

// provisionDatabases makes sure the managed databases declared in hero.toml
// exist and are healthy, and hands the app their connection URLs. A database
// that already exists is left alone.
func provisionDatabases(ctx context.Context, out io.Writer, deps *Deps, projectID string, heroCfg *toml.HeroConfig) error {
	// 7b. Managed databases declared in hero.toml: make sure they exist and are
	// healthy, and hand the app their connection URLs. A database that already
	// exists is left alone, so an app deploy never restarts it.
	if len(heroCfg.Databases) > 0 {
		specs, err := databaseSpecs(heroCfg)
		if err != nil {
			return err
		}
		results, err := managed.Provision(ctx, deps.Client, projectID, heroCfg.App.Name, specs, managed.Options{
			Out: func(format string, a ...any) { _, _ = fmt.Fprintf(out, format, a...) },
		})
		if err != nil {
			return err
		}
		for _, r := range results {
			heroCfg.Env[r.EnvVar] = r.EnvValue
		}
	}

	return nil
}

// resolveVolumes turns the volume names of hero.toml into attachments.
func resolveVolumes(ctx context.Context, out io.Writer, deps *Deps, projectID string, heroCfg *toml.HeroConfig, projectName string) ([]client.VolumeAttachment, error) {
	var volumeAttachments []client.VolumeAttachment
	// 8. Resolve volume names → IDs.
	if len(heroCfg.Volumes) > 0 {
		allVolumes, err := deps.Client.ListVolumes(ctx, projectID)
		if err != nil {
			return nil, fmt.Errorf("list volumes: %w", err)
		}
		volumeIndex := make(map[string]client.Volume, len(allVolumes))
		for _, v := range allVolumes {
			volumeIndex[v.Name] = v
		}
		for _, vc := range heroCfg.Volumes {
			v, ok := volumeIndex[vc.Name]
			if !ok {
				return nil, fmt.Errorf("volume %q not found; create it first with: heroctl volumes create %s --size <gb> --project %s",
					vc.Name, vc.Name, projectName)
			}
			if v.Status == "attached" {
				_, _ = fmt.Fprintf(out, "Warning: volume %q is currently attached to another deployment; the API will enforce this.\n", vc.Name)
			}
			volumeAttachments = append(volumeAttachments, client.VolumeAttachment{
				VolumeID:  v.ID,
				MountPath: vc.Mount,
			})
		}
	}

	return volumeAttachments, nil
}

// volumesNoTerminal is the refusal of a deploy with volumes that nobody can
// confirm: it names the retry.
func volumesNoTerminal(projectName string) error {
	return fmt.Errorf("this app has volumes attached, so deploying stops the running version first, which causes brief downtime; that needs confirmation and there is no terminal to ask on. To deploy anyway, run: heroctl deploy --project %s --yes", projectName)
}

// volumesRetry is the deploy command with --yes, named by the --json refusal.
func volumesRetry(projectName string) string {
	return fmt.Sprintf("heroctl deploy --project %s --yes", projectName)
}

// confirmVolumes asks before a deploy with volumes, which stops the running
// version first; it reports whether to go on. The question goes to stderr.
func confirmVolumes(cmd *cobra.Command, volumeAttachments []client.VolumeAttachment, o deployOptions) (bool, error) {
	// 9. Confirm before deploying with volumes: the server must stop the
	// running allocation first, causing brief downtime.
	if len(volumeAttachments) == 0 {
		return true, nil
	}
	prompt := "Warning: this app has volumes attached.\n" +
		"If an active deployment exists it will be stopped before the new one starts, causing brief downtime.\n" +
		"Continue?"
	return confirmDestructiveWith(cmd, o.yes, prompt, volumesNoTerminal(o.projectName), volumesRetry(o.projectName))
}
