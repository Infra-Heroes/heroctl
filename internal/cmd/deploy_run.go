package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Infra-Heroes/heroctl/internal/build"
	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/managed"
	"github.com/Infra-Heroes/heroctl/internal/toml"
	"github.com/spf13/cobra"
)

// deployOptions are the flags of heroctl deploy.
type deployOptions struct {
	projectName, imageRef, preview, ttl string
	stage, yes                          bool
	// timeout is how long to wait for the deployment to become ready.
	timeout time.Duration
}

// runDeploy reads hero.toml, builds and pushes the image (unless --image
// names one), provisions databases, and deploys, waiting until the app is
// healthy.
func runDeploy(cmd *cobra.Command, deps *Deps, o deployOptions) error {
	ctx := cmd.Context()
	// Before anything is built or submitted: a wait that cannot be met is not
	// worth a deployment.
	if err := parseWaitTimeout(o.timeout); err != nil {
		return err
	}
	heroCfg, netRules, err := loadDeployConfig(cmd.ErrOrStderr(), o)
	if err != nil {
		return err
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

	image, err := deployImage(ctx, deps, o.imageRef, org.Name, project.Name)
	if err != nil {
		return err
	}
	if err := provisionDatabases(ctx, deps, project.ID, heroCfg); err != nil {
		return err
	}
	volumeAttachments, err := resolveVolumes(ctx, deps, project.ID, heroCfg, o.projectName)
	if err != nil {
		return err
	}
	if !confirmVolumes(volumeAttachments, o.yes) {
		return nil
	}

	// 10. Create deployment.
	scope := "public"
	if heroCfg.Deploy.Private {
		scope = "internal"
	}
	healthCheckType := heroCfg.Deploy.HealthCheckType
	if healthCheckType == "" {
		healthCheckType = "http"
	}
	fmt.Printf("Deploying to project %q (ID: %s)...\n", project.Name, project.ID)
	deployment, err := deps.Client.CreateDeployment(ctx, project.ID, client.CreateDeploymentRequest{
		AppName:         heroCfg.App.Name,
		Image:           image,
		CPU:             heroCfg.Deploy.CPU,
		MemoryMB:        heroCfg.Deploy.MemoryMB,
		Port:            heroCfg.Deploy.Port,
		Env:             heroCfg.Env,
		Labels:          heroCfg.Labels,
		HealthPath:      heroCfg.Deploy.HealthPath,
		ScaleToZero:     heroCfg.Deploy.ScaleToZero,
		ServiceScope:    scope,
		HealthCheckType: healthCheckType,
		HealthCheckPort: heroCfg.Deploy.HealthCheckPort,
		Volumes:         volumeAttachments,
		MinReplicas:     heroCfg.Deploy.MinReplicas,
		MaxReplicas:     heroCfg.Deploy.MaxReplicas,
		VerifyDomains:   heroCfg.App.VerifyDomains,
		Staged:          o.stage,
	})
	if err != nil {
		return deploymentError(err, o.projectName)
	}
	if o.stage {
		printStaged(heroCfg.App.Name, o.projectName, deployment.NextURL)
		return nil
	}

	return waitHealthy(ctx, cmd.OutOrStdout(), deps, project, heroCfg, deployment, image, o)
}

// loadDeployConfig parses and checks hero.toml and applies --preview and
// --ttl to it.
func loadDeployConfig(w io.Writer, o deployOptions) (*toml.HeroConfig, []client.EgressRule, error) {
	if strings.ContainsAny(o.imageRef, " \t\r\n") {
		return nil, nil, fmt.Errorf("--image %q must not contain whitespace", o.imageRef)
	}

	// 1. Parse hero.toml.
	f, err := os.Open("hero.toml")
	if err != nil {
		return nil, nil, fmt.Errorf("hero.toml not found in current directory: %w", err)
	}
	heroCfg, err := toml.Parse(f)
	_ = f.Close()
	if err != nil {
		return nil, nil, err
	}
	for _, w := range heroCfg.Warnings {
		fmt.Fprintf(os.Stderr, "Warning: hero.toml: %s\n", w)
	}
	if err := validateAppName(heroCfg.App.Name); err != nil {
		return nil, nil, fmt.Errorf("hero.toml: %w", err)
	}
	if o.stage && o.preview != "" {
		return nil, nil, fmt.Errorf("--stage and --preview do not go together: a o.preview is a separate app already")
	}
	if o.ttl != "" && o.preview == "" {
		return nil, nil, fmt.Errorf("--ttl applies to a o.preview only (--preview NAME)")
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
	if err := validateEnv(heroCfg.Env); err != nil {
		return nil, nil, fmt.Errorf("hero.toml [env]: %w", err)
	}
	if err := validateLabels(heroCfg.Labels); err != nil {
		return nil, nil, fmt.Errorf("hero.toml [labels]: %w", err)
	}
	netRules, err := networkRules(heroCfg.Network)
	if err != nil {
		return nil, nil, err
	}
	if o.preview != "" && heroCfg.Network != nil {
		// A o.preview shares the project with the real app; it must not
		// rewrite the project's outbound list.
		fmt.Fprintf(os.Stderr, "Preview: [network] is left out; the project's list stays as it is\n")
		heroCfg.Network = nil
	}

	if len(heroCfg.App.CustomDomains) > 0 {
		if heroCfg.Labels == nil {
			heroCfg.Labels = make(map[string]string)
		}
		heroCfg.Labels["hero-custom-domains"] = strings.Join(heroCfg.App.CustomDomains, ",")
		for _, d := range heroCfg.App.CustomDomains {
			if isApex(d) {
				_, _ = fmt.Fprintf(w, "Warning: %s is a bare domain; it cannot be a CNAME to %s. Use a subdomain such as www.%s.\n", d, IngressHost, d)
			}
		}
	}

	return heroCfg, netRules, nil
}

// deployImage builds, logs in and pushes the image of the current
// directory, or returns imageRef when one is given.
func deployImage(ctx context.Context, deps *Deps, imageRef, orgName, projectName string) (string, error) {
	// With --image nothing is built or pushed: the deployment runs an image that
	// already exists, either one pushed earlier (by CI, say) or a public one.
	image := imageRef
	if imageRef == "" {
		// Detect container engine
		engine, err := detectContainerEngine()
		if err != nil {
			return "", err
		}

		// hero-api proxies /v2/, so push to the API host, not the backend registry.
		serverURL := build.ServerURL
		if envURL := os.Getenv("HERO_API_URL"); envURL != "" {
			serverURL = envURL
		}
		registry := strings.TrimPrefix(strings.TrimPrefix(serverURL, "https://"), "http://")

		// 4. Determine the image tag: short git SHA if available, otherwise timestamp.
		var imageTag string
		if gitOut, err := exec.CommandContext(ctx, "git", "rev-parse", "--short", "HEAD").Output(); err == nil {
			imageTag = strings.TrimSpace(string(gitOut))
		} else {
			imageTag = fmt.Sprintf("%d", time.Now().Unix())
		}

		// 5-7. Build, log in, push: {registry}/{orgName}/{o.projectName}:{imageTag}
		image = fmt.Sprintf("%s/%s/%s:%s", registry, orgName, projectName, imageTag)
		login := func() error {
			creds, err := deps.Client.RegistryCredentials(ctx)
			if err != nil {
				return fmt.Errorf("get registry credentials: %w", err)
			}
			fmt.Printf("Logging into registry %s with %s...\n", registry, engine)
			// Password via stdin so it never appears in the process list.
			if err := runEngine(ctx, engine, creds.Password, "login", registry,
				"--username", creds.Username, "--password-stdin"); err != nil {
				return fmt.Errorf("docker login: %w", err)
			}
			return nil
		}
		if err := buildLoginPush(ctx, engine, image, login); err != nil {
			return "", err
		}
	} else {
		fmt.Printf("Deploying image %s without building.\n", image)
	}

	return image, nil
}

// provisionDatabases makes sure the managed databases declared in hero.toml
// exist and are healthy, and hands the app their connection URLs. A database
// that already exists is left alone.
func provisionDatabases(ctx context.Context, deps *Deps, projectID string, heroCfg *toml.HeroConfig) error {
	// 7b. Managed databases declared in hero.toml: make sure they exist and are
	// healthy, and hand the app their connection URLs. A database that already
	// exists is left alone, so an app deploy never restarts it.
	if len(heroCfg.Databases) > 0 {
		specs := make([]managed.Spec, len(heroCfg.Databases))
		for i, d := range heroCfg.Databases {
			specs[i] = managed.Spec{Name: d.Name, Engine: d.Engine, Version: d.VersionString(), SizeGB: d.SizeGB, Env: d.Env}
		}
		specs, err := managed.Validate(heroCfg.App.Name, specs)
		if err != nil {
			return fmt.Errorf("hero.toml: %w", err)
		}
		for _, sp := range specs {
			if _, taken := heroCfg.Env[sp.Env]; taken {
				return fmt.Errorf("hero.toml: [env] already sets %s, which database %q would receive its URL as; rename one of them (database env = \"...\")", sp.Env, sp.Name)
			}
		}
		results, err := managed.Provision(ctx, deps.Client, projectID, heroCfg.App.Name, specs, managed.Options{
			Out: func(format string, a ...any) { fmt.Printf(format, a...) },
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
func resolveVolumes(ctx context.Context, deps *Deps, projectID string, heroCfg *toml.HeroConfig, projectName string) ([]client.VolumeAttachment, error) {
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
				fmt.Printf("Warning: volume %q is currently attached to another deployment; the API will enforce this.\n", vc.Name)
			}
			volumeAttachments = append(volumeAttachments, client.VolumeAttachment{
				VolumeID:  v.ID,
				MountPath: vc.Mount,
			})
		}
	}

	return volumeAttachments, nil
}

// confirmVolumes asks before a deploy with volumes, which stops the running
// version first; it reports whether to go on.
func confirmVolumes(volumeAttachments []client.VolumeAttachment, yes bool) bool {
	// 9. Confirm before deploying with volumes: the server must stop the
	// running allocation first, causing brief downtime.
	if len(volumeAttachments) > 0 && !yes {
		fmt.Println("Warning: this app has volumes attached.")
		fmt.Println("If an active deployment exists it will be stopped before the new one starts, causing brief downtime.")
		fmt.Print("Continue? [y/N] ")
		scanner := bufio.NewScanner(os.Stdin)
		scanner.Scan()
		if answer := strings.TrimSpace(strings.ToLower(scanner.Text())); answer != "y" && answer != "yes" {
			fmt.Println("Aborted.")
			return false
		}
	}

	return true
}

// waitHealthy prints the deployment's ID and waits until that deployment is
// ready, then goes on with the app's jobs.
//
// The ID is the handle on this deployment: with it the wait can be taken up again
// from another shell (heroctl deployments wait) without submitting anything, and
// it names this attempt even if the app is deployed again in the meantime.
func waitHealthy(ctx context.Context, out io.Writer, deps *Deps, project *client.Project, heroCfg *toml.HeroConfig, deployment *client.DeploymentCreated, image string, o deployOptions) error {
	if deployment.ID == "" {
		return fmt.Errorf("deployment %q was submitted, but the API returned no deployment ID to wait for; look at it with: heroctl deployments get %s --project %s",
			heroCfg.App.Name, heroCfg.App.Name, o.projectName)
	}
	if heroCfg.Deploy.Worker {
		_, _ = fmt.Fprintf(out, "Worker %q submitted (deployment ID: %s). Waiting for it to start.\n", heroCfg.App.Name, deployment.ID)
	} else {
		_, _ = fmt.Fprintf(out, "Deployment %q submitted (deployment ID: %s). Waiting for the VM to start and the app to become healthy.\n", heroCfg.App.Name, deployment.ID)
	}

	// Ctrl-C ends the wait, not the deployment: it is on the platform now.
	// Only from here on, so the build and the push stop the way they always did.
	waitCtx, stopWaiting := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stopWaiting()
	target := waitTarget{
		ID: deployment.ID, ProjectID: project.ID, Project: o.projectName,
		App: heroCfg.App.Name, Worker: heroCfg.Deploy.Worker,
	}
	if !heroCfg.Deploy.Worker && heroCfg.Deploy.HealthCheckType != "tcp" && heroCfg.Deploy.HealthCheckType != "none" {
		target.Hint = fmt.Sprintf("Usually the app listens on another port than %d ([deploy] port) or does not answer %s with a 2xx ([deploy] health_path)",
			heroCfg.Deploy.Port, heroCfg.Deploy.HealthPath)
	}

	err := waitForReady(waitCtx, deps, out, target, o.timeout)
	if errors.Is(err, errNoStatusRoute) {
		// A hero-api from before the status by ID. Here the app name is known and
		// the deployment was just submitted, so the app-name status can stand in.
		_, _ = fmt.Fprintln(out, "This hero-api cannot report a deployment by ID yet; waiting on the app's status instead.")
		err = waitByAppName(waitCtx, out, deps, target, deployment.ID, o.timeout)
	}
	if err != nil {
		return err
	}
	if deployment.Hostname != "" {
		_, _ = fmt.Fprintf(out, "URL: https://%s\n", deployment.Hostname)
	}
	return deployJobs(ctx, deps, project, heroCfg, image)
}

// waitByAppName is the wait for a hero-api that cannot answer by deployment ID: it
// polls the status of the app and reads it with RolloutOutcome, which tells the
// new version from the previous one the platform may have gone back to.
func waitByAppName(ctx context.Context, out io.Writer, deps *Deps, t waitTarget, deploymentID string, timeout time.Duration) error {
	// The resume command needs the route this server lacks, so say so next to it.
	noResume := func(err error) error {
		return fmt.Errorf("%w. (Resuming with heroctl deployments wait needs a hero-api that reports a deployment by ID.)", err)
	}
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var lastErr error
	for {
		status, err := deps.Client.GetDeploymentStatus(wctx, t.ProjectID, t.App)
		switch {
		case err != nil:
			// Transient error, keep trying.
			lastErr = err
		case status.NomadStatus == "dead":
			return fmt.Errorf("deployment failed: app crashed on startup; check logs with: %s", t.logsCommand())
		default:
			switch status.RolloutOutcome(deploymentID) {
			case "ready":
				_, _ = fmt.Fprintln(out, "ready")
				return nil
			case "reverted":
				return fmt.Errorf("deployment %s failed: the new version never became healthy, so the platform went back to the previous one, which still serves. "+
					"Look at the new version's output with: %s, and its history with: heroctl deployments events %s --project %s",
					deploymentID, t.logsCommand(), t.App, t.Project)
			}
		}
		select {
		case <-wctx.Done():
			return noResume(t.stopped(ctx, timeout, nil, lastErr))
		case <-time.After(waitPollInterval):
		}
	}
}
