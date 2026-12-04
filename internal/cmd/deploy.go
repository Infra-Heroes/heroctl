package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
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

var lookPathFunc = exec.LookPath

// runEngine runs the container engine with args, feeding stdin when non-empty.
// A variable so tests can record the calls instead of running docker.
var runEngine = func(ctx context.Context, engine, stdin string, args ...string) error {
	c := exec.CommandContext(ctx, engine, args...) // #nosec G204 G702 -- the container engine the user chose, arguments as argv, no shell
	if stdin != "" {
		c.Stdin = strings.NewReader(stdin)
	}
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	return c.Run()
}

// buildLoginPush builds the image, then logs in, then pushes.
//
// The order matters: registry credentials from hero-api live five minutes.
// Logging in before the build meant a slow, uncached build (seen at ~8 min on
// a loaded CI host) pushed with an expired token and failed with
// "authentication required" after everything else had succeeded.
func buildLoginPush(ctx context.Context, engine, image string, login func() error) error {
	fmt.Printf("Building %s...\n", image)
	if err := runEngine(ctx, engine, "", "build", "--platform", "linux/amd64", "-t", image, "."); err != nil {
		return fmt.Errorf("docker build: %w", err)
	}
	if err := login(); err != nil {
		return err
	}
	fmt.Printf("Pushing %s...\n", image)
	if err := runEngine(ctx, engine, "", "push", image); err != nil {
		return fmt.Errorf("docker push: %w", err)
	}
	return nil
}

func detectContainerEngine() (string, error) {
	if _, err := lookPathFunc("docker"); err == nil {
		return "docker", nil
	}
	if _, err := lookPathFunc("podman"); err == nil {
		return "podman", nil
	}
	return "", fmt.Errorf("neither docker nor podman found in PATH")
}

const deployTimeout = 5 * time.Minute

// deployPollInterval is how often a deploy asks whether the VM is healthy yet.
const deployPollInterval = time.Second

func deployCmd(deps *Deps) *cobra.Command {
	var projectName, imageRef, preview, ttl string
	var stage bool
	var yes bool

	cmd := &cobra.Command{
		Use:   "deploy",
		Short: "Build, push, and deploy the current directory via hero.toml",
		Long: `deploy reads hero.toml from the current directory, builds and pushes a
Docker image to the hero registry, then submits a new deployment to hero-api.

The project must already exist (create with: heroctl projects create <name>).

With --image the build and the push are skipped and the deployment runs the
given image as it is, so no Docker is needed on this machine. The image must be
one the platform can pull without credentials: a public image, or one in the
hero registry. hero.toml still decides the size, port, environment and volumes.

  heroctl deploy --project p --image docker.io/library/nginx:1.31

With --preview the app is deployed under another name, <app>-<name>, next to the
real one: for the duration of a pull request. See "heroctl preview --help".

  heroctl deploy --project p --preview pr-12`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if strings.ContainsAny(imageRef, " \t\r\n") {
				return fmt.Errorf("--image %q must not contain whitespace", imageRef)
			}

			// 1. Parse hero.toml.
			f, err := os.Open("hero.toml")
			if err != nil {
				return fmt.Errorf("hero.toml not found in current directory: %w", err)
			}
			heroCfg, err := toml.Parse(f)
			_ = f.Close()
			if err != nil {
				return err
			}
			for _, w := range heroCfg.Warnings {
				fmt.Fprintf(os.Stderr, "Warning: hero.toml: %s\n", w)
			}
			if err := validateAppName(heroCfg.App.Name); err != nil {
				return fmt.Errorf("hero.toml: %w", err)
			}
			if stage && preview != "" {
				return fmt.Errorf("--stage and --preview do not go together: a preview is a separate app already")
			}
			if ttl != "" && preview == "" {
				return fmt.Errorf("--ttl applies to a preview only (--preview NAME)")
			}
			if preview != "" {
				notes, err := applyPreview(heroCfg, preview)
				if err != nil {
					return err
				}
				if ttl != "" {
					until, err := previewExpiry(ttl, time.Now())
					if err != nil {
						return err
					}
					heroCfg.Labels[labelExpiresAt] = strconv.FormatInt(until.Unix(), 10)
					fmt.Fprintf(os.Stderr, "Preview: stops automatically at %s\n", until.Local().Format("2006-01-02 15:04"))
				}
				for _, n := range notes {
					fmt.Fprintf(os.Stderr, "Preview: %s\n", n)
				}
			}
			if err := validateEnv(heroCfg.Env); err != nil {
				return fmt.Errorf("hero.toml [env]: %w", err)
			}
			if err := validateLabels(heroCfg.Labels); err != nil {
				return fmt.Errorf("hero.toml [labels]: %w", err)
			}
			netRules, err := networkRules(heroCfg.Network)
			if err != nil {
				return err
			}
			if preview != "" && heroCfg.Network != nil {
				// A preview shares the project with the real app; it must not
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
						_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s is a bare domain; it cannot be a CNAME to %s. Use a subdomain such as www.%s.\n", d, IngressHost, d)
					}
				}
			}

			// 2. Get org (needed for image namespace).
			org, err := deps.Client.GetOrg(ctx)
			if err != nil {
				return fmt.Errorf("get org: %w", err)
			}

			// 3. Find project by name.
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			// Before the build: an app that starts under the new list never runs
			// without it, and a list the platform refuses stops the deploy early.
			if err := applyNetwork(ctx, deps, cmd.ErrOrStderr(), project.ID, project.Name, heroCfg.Network, netRules); err != nil {
				return err
			}

			// With --image nothing is built or pushed: the deployment runs an image that
			// already exists, either one pushed earlier (by CI, say) or a public one.
			image := imageRef
			if imageRef == "" {
				// Detect container engine
				engine, err := detectContainerEngine()
				if err != nil {
					return err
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

				// 5-7. Build, log in, push: {registry}/{orgName}/{projectName}:{imageTag}
				image = fmt.Sprintf("%s/%s/%s:%s", registry, org.Name, project.Name, imageTag)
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
					return err
				}
			} else {
				fmt.Printf("Deploying image %s without building.\n", image)
			}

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
				results, err := managed.Provision(ctx, deps.Client, project.ID, heroCfg.App.Name, specs, managed.Options{
					Out: func(format string, a ...any) { fmt.Printf(format, a...) },
				})
				if err != nil {
					return err
				}
				for _, r := range results {
					heroCfg.Env[r.EnvVar] = r.EnvValue
				}
			}

			// 8. Resolve volume names → IDs.
			var volumeAttachments []client.VolumeAttachment
			if len(heroCfg.Volumes) > 0 {
				allVolumes, err := deps.Client.ListVolumes(ctx, project.ID)
				if err != nil {
					return fmt.Errorf("list volumes: %w", err)
				}
				volumeIndex := make(map[string]client.Volume, len(allVolumes))
				for _, v := range allVolumes {
					volumeIndex[v.Name] = v
				}
				for _, vc := range heroCfg.Volumes {
					v, ok := volumeIndex[vc.Name]
					if !ok {
						return fmt.Errorf("volume %q not found; create it first with: heroctl volumes create %s --size <gb> --project %s",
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
					return nil
				}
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
				Staged:          stage,
			})
			if err != nil {
				return deploymentError(err, projectName)
			}
			if stage {
				printStaged(heroCfg.App.Name, projectName, deployment.NextURL)
				return nil
			}

			if heroCfg.Deploy.Worker {
				fmt.Printf("Worker %q submitted. Waiting for it to start", heroCfg.App.Name)
			} else {
				fmt.Printf("Deployment %q submitted. Waiting for VM to start and become healthy", heroCfg.App.Name)
			}

			deadline := time.Now().Add(deployTimeout)
			for polls := 0; time.Now().Before(deadline); polls++ {
				// A microVM is usually healthy within a few seconds. Asking only every
				// five, and not before the first five have passed, added up to five
				// seconds to every deploy for nothing; the status call is cheap.
				time.Sleep(deployPollInterval)
				status, err := deps.Client.GetDeploymentStatus(ctx, project.ID, heroCfg.App.Name)
				if err != nil {
					// Transient error, keep trying.
					fmt.Print(".")
					continue
				}
				if status.NomadStatus == "dead" {
					fmt.Println()
					return fmt.Errorf("deployment failed: app crashed on startup; check logs with: heroctl logs %s --project %s", heroCfg.App.Name, projectName)
				}
				switch status.RolloutOutcome(deployment.ID) {
				case "ready":
					fmt.Println(" ready!")
					if deployment.Hostname != "" {
						fmt.Printf("URL: https://%s\n", deployment.Hostname)
					}
					return deployJobs(ctx, deps, project, heroCfg, image)
				case "reverted":
					fmt.Println()
					return fmt.Errorf("deployment failed: the new version never became healthy, so the platform went back to the previous one, which still serves. "+
						"Look at the new version's output with: heroctl logs %s --project %s, and its history with: heroctl deployments events %s --project %s",
						heroCfg.App.Name, projectName, heroCfg.App.Name, projectName)
				}
				if polls%5 == 4 {
					fmt.Print(".")
				}
			}
			fmt.Println()
			if heroCfg.Deploy.Worker {
				return fmt.Errorf("timed out after %s waiting for the worker to start. Look at its output with: heroctl logs %s --project %s",
					deployTimeout, heroCfg.App.Name, projectName)
			}
			return fmt.Errorf("timed out after %s waiting for deployment to become healthy. "+
				"Usually the app listens on another port than %d ([deploy] port) or does not answer %s with a 2xx ([deploy] health_path). "+
				"Look at the app's output with: heroctl logs %s --project %s",
				deployTimeout, heroCfg.Deploy.Port, heroCfg.Deploy.HealthPath, heroCfg.App.Name, projectName)
		},
	}

	cmd.Flags().StringVar(&projectName, "project", "", "Project name to deploy to (required)")
	cmd.Flags().BoolVar(&stage, "stage", false, "Start the new version beside production on <app>--next.<domain>; production changes only on 'heroctl deployments promote'")
	cmd.Flags().StringVar(&ttl, "ttl", "", "With --preview: stop the preview after this long, e.g. 72h or 7d (it keeps its data until deleted)")
	cmd.Flags().StringVar(&preview, "preview", "", "Deploy as a preview named <app>-<name> (for example pr-12): no custom domains or volumes, own databases, scale to zero")
	cmd.Flags().StringVar(&imageRef, "image", "", "Deploy this existing image instead of building one (no Docker needed)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip confirmation prompt (for CI/non-interactive use)")
	_ = cmd.MarkFlagRequired("project")

	return cmd
}

// deploymentError turns a CreateDeployment failure into a message that names
// the way out. The API's exact wording is not pinned down here, so these match
// on substrings, the same heuristic the vm-cap case has always used.
func deploymentError(err error, projectName string) error {
	var domainErr *client.DomainVerificationError
	if errors.As(err, &domainErr) {
		return domainErr // names the TXT records to add; wrapping it would bury them
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "vm cap"):
		return fmt.Errorf("%s; stop or delete an existing deployment first with: heroctl deployments list --project %s", err, projectName)
	case strings.Contains(msg, "balance"):
		// hero-api answers a rejected deployment with "insufficient balance".
		// This used to match on "credit", which stopped appearing when billing
		// moved to euros — so the one error a new customer is most likely to
		// hit came back with no way out named.
		return fmt.Errorf("%s; check your balance with: heroctl balance, then: heroctl balance topup <amount>", err)
	default:
		return fmt.Errorf("create deployment: %w", err)
	}
}
