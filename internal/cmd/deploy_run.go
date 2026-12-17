package cmd

import (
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
	scope := "public"
	if heroCfg.Deploy.Private {
		scope = "internal"
	}
	healthCheckType := heroCfg.Deploy.HealthCheckType
	if healthCheckType == "" {
		healthCheckType = "http"
	}
	_, _ = fmt.Fprintf(out, "Deploying to project %q (ID: %s)...\n", project.Name, project.ID)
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
		printStaged(out, heroCfg.App.Name, o.projectName, deployment.NextURL)
		if jsonMode(cmd) {
			target := waitTarget{ID: deployment.ID, ProjectID: project.ID, Project: o.projectName, App: heroCfg.App.Name}
			return writeJSON(cmd, newDeployResult(target, deployment, heroCfg, image, o, outcomeSubmitted, waitEnd{}, nil))
		}
		return nil
	}

	return waitHealthy(cmd, deps, project, heroCfg, deployment, image, o)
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

// provisionDatabases makes sure the managed databases declared in hero.toml
// exist and are healthy, and hands the app their connection URLs. A database
// that already exists is left alone.
func provisionDatabases(ctx context.Context, out io.Writer, deps *Deps, projectID string, heroCfg *toml.HeroConfig) error {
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

// deployResult is the JSON result of `heroctl deploy`: the common wait fields and
// what was deployed.
type deployResult struct {
	waitFields
	// Image is the full image reference that was deployed.
	Image string `json:"image"`
	// URL is https://<hostname>; null when the app has no hostname (a private app).
	URL       *string `json:"url"`
	Submitted bool    `json:"submitted"`
	Staged    bool    `json:"staged"`
	// NextURL is where a staged version answers (--stage only).
	NextURL *string `json:"next_url"`
	Worker  bool    `json:"worker"`
}

func newDeployResult(t waitTarget, deployment *client.DeploymentCreated, heroCfg *toml.HeroConfig, image string, o deployOptions,
	outcome string, end waitEnd, err error) deployResult {
	fields := newWaitFields(t, deployment.Status, outcome, end, err)
	if fields.Outcome == outcomeReady {
		// Also when only the fallback status of an older API said so.
		fields.Ready = true
	}
	res := deployResult{
		waitFields: fields,
		Image:      image,
		Submitted:  true,
		Staged:     o.stage,
		NextURL:    strOrNil(deployment.NextURL),
		Worker:     heroCfg.Deploy.Worker,
	}
	if deployment.Hostname != "" {
		url := "https://" + deployment.Hostname
		res.URL = &url
	}
	return res
}

// waitHealthy prints the deployment's ID and waits until that deployment is
// ready, then goes on with the app's jobs.
//
// The ID is the handle on this deployment: with it the wait can be taken up again
// from another shell (heroctl deployments wait) without submitting anything, and
// it names this attempt even if the app is deployed again in the meantime.
//
// With --json it writes the result once the command is over, with an "error" field
// when it failed: from the submission on there is always a result to report.
func waitHealthy(cmd *cobra.Command, deps *Deps, project *client.Project, heroCfg *toml.HeroConfig, deployment *client.DeploymentCreated, image string, o deployOptions) error {
	ctx := cmd.Context()
	out := progressOut(cmd)
	target := waitTarget{
		ID: deployment.ID, ProjectID: project.ID, Project: o.projectName,
		App: heroCfg.App.Name, Worker: heroCfg.Deploy.Worker,
	}
	if !heroCfg.Deploy.Worker && heroCfg.Deploy.HealthCheckType != "tcp" && heroCfg.Deploy.HealthCheckType != "none" {
		target.Hint = fmt.Sprintf("Usually the app listens on another port than %d ([deploy] port) or does not answer %s with a 2xx ([deploy] health_path)",
			heroCfg.Deploy.Port, heroCfg.Deploy.HealthPath)
	}
	// finish writes the result in JSON mode and passes the error on.
	finish := func(end waitEnd, err error) error {
		if jsonMode(cmd) {
			if werr := writeJSON(cmd, newDeployResult(target, deployment, heroCfg, image, o, "", end, err)); werr != nil && err == nil {
				return werr
			}
		}
		return err
	}

	if deployment.ID == "" {
		return finish(waitEnd{}, fmt.Errorf("deployment %q was submitted, but the API returned no deployment ID to wait for; look at it with: heroctl deployments get %s --project %s",
			heroCfg.App.Name, heroCfg.App.Name, o.projectName))
	}
	if jsonMode(cmd) {
		// As soon as the ID is known, so that a caller that is cut off still has it.
		_, _ = fmt.Fprintf(out, "Deployment ID: %s. Resume the wait with: %s\n", deployment.ID, target.resumeCommand())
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

	end, err := waitForReady(waitCtx, deps, out, target, o.timeout)
	if errors.Is(err, errNoStatusRoute) {
		// A hero-api from before the status by ID. Here the app name is known and
		// the deployment was just submitted, so the app-name status can stand in.
		_, _ = fmt.Fprintln(out, "This hero-api cannot report a deployment by ID yet; waiting on the app's status instead.")
		var outcome string
		outcome, err = waitByAppName(waitCtx, out, deps, target, deployment.ID, o.timeout)
		end = waitEnd{Outcome: outcome}
	}
	if err != nil {
		return finish(end, err)
	}
	if deployment.Hostname != "" {
		_, _ = fmt.Fprintf(out, "URL: https://%s\n", deployment.Hostname)
	}
	return finish(end, deployJobs(ctx, out, deps, project, heroCfg, image))
}

// waitByAppName is the wait for a hero-api that cannot answer by deployment ID: it
// polls the status of the app and reads it with RolloutOutcome, which tells the
// new version from the previous one the platform may have gone back to. Besides the
// error it reports how the wait ended (an outcome constant).
func waitByAppName(ctx context.Context, out io.Writer, deps *Deps, t waitTarget, deploymentID string, timeout time.Duration) (string, error) {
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
			return outcomeNotReady, fmt.Errorf("deployment failed: app crashed on startup; check logs with: %s", t.logsCommand())
		default:
			switch status.RolloutOutcome(deploymentID) {
			case "ready":
				_, _ = fmt.Fprintln(out, "ready")
				return outcomeReady, nil
			case "reverted":
				return outcomeNotReady, fmt.Errorf("deployment %s failed: the new version never became healthy, so the platform went back to the previous one, which still serves. "+
					"Look at the new version's output with: %s, and its history with: heroctl deployments events %s --project %s",
					deploymentID, t.logsCommand(), t.App, t.Project)
			}
		}
		select {
		case <-wctx.Done():
			return stoppedOutcome(ctx), noResume(t.stopped(ctx, timeout, nil, lastErr))
		case <-time.After(waitPollInterval):
		}
	}
}
