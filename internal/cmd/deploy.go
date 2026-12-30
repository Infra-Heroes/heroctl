package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

var lookPathFunc = exec.LookPath

// runEngine runs the container engine with args, feeding stdin when non-empty. The
// engine's stdout goes to out: stdout normally, stderr with --json.
// A variable so tests can record the calls instead of running docker.
var runEngine = func(ctx context.Context, out io.Writer, engine, stdin string, args ...string) error {
	c := exec.CommandContext(ctx, engine, args...) // #nosec G204 G702 -- the container engine the user chose, arguments as argv, no shell
	if stdin != "" {
		c.Stdin = strings.NewReader(stdin)
	}
	c.Stdout = out
	c.Stderr = os.Stderr
	return c.Run()
}

// buildLoginPush builds the image, then logs in, then pushes.
//
// The order matters: registry credentials from hero-api live five minutes.
// Logging in before the build meant a slow, uncached build (seen at ~8 min on
// a loaded CI host) pushed with an expired token and failed with
// "authentication required" after everything else had succeeded.
func buildLoginPush(ctx context.Context, out io.Writer, engine, image string, login func() error) error {
	_, _ = fmt.Fprintf(out, "Building %s...\n", image)
	if err := runEngine(ctx, out, engine, "", "build", "--platform", "linux/amd64", "-t", image, "."); err != nil {
		return fmt.Errorf("docker build: %w", err)
	}
	if err := login(); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "Pushing %s...\n", image)
	if err := runEngine(ctx, out, engine, "", "push", image); err != nil {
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
	return "", errNoContainerEngine
}

// errNoContainerEngine says what a first deploy needs and how to go on without it.
var errNoContainerEngine = errors.New("neither docker nor podman found in PATH: heroctl builds your image on this computer.\n" +
	"Install Docker (https://docs.docker.com/get-started/get-docker/) or Podman (https://podman.io), " +
	"or deploy an image that already exists: heroctl deploy --image <image>")

var errNoDockerfile = errors.New("no Dockerfile in this directory: heroctl builds the image from it.\n" +
	"Create one with 'heroctl init --existing', or deploy an image that already exists: heroctl deploy --image <image>")

// hasDockerfile reports whether the container engine finds something to build in dir:
// podman also takes a Containerfile.
func hasDockerfile(dir string) bool {
	for _, name := range []string{"Dockerfile", "Containerfile"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

func deployCmd(deps *Deps) *cobra.Command {
	var projectName, imageRef string
	var timeout time.Duration
	var stage, dryRun bool
	var yes bool

	cmd := &cobra.Command{
		Use:   "deploy",
		Short: "Build, push, and deploy the current directory via hero.toml",
		Long: `deploy reads hero.toml from the current directory, builds and pushes a
Docker image to the hero registry, then submits a new deployment to hero-api.

The project must already exist (create with: heroctl projects create <name>).

hero.toml is checked first, exactly as "heroctl validate" checks it: an unknown
key (a typo such as memroy_mb) or an invalid value (a port outside 1-65535, an
HTTP health_path without a leading "/") stops the deploy before anything is
built, pushed or submitted, and before it needs a login. Check a file without deploying: heroctl validate [file].

With --image the build and the push are skipped and the deployment runs the
given image as it is, so no Docker is needed on this machine. The image must be
one the platform can pull without credentials: a public image, or one in the
hero registry. hero.toml still decides the size, port, environment and volumes.

  heroctl deploy --project p --image docker.io/library/nginx:1.31

After the submission deploy prints the deployment's ID and waits until that
deployment is ready: its health check passes and it receives traffic (a worker:
it has started). It exits 0 then, and non-zero when the deployment fails, is
replaced by a newer deploy, or --timeout (default 5m) runs out. Ctrl-C or the
timeout ends the wait only; the deployment carries on, and the wait can be taken
up again, without deploying anything, with:

  heroctl deployments wait <deployment-id> --project p

A hero.toml with volumes stops the running version first, which takes the app offline
for a short while, so deploy asks first. Without a terminal, and with --json, it does
not ask: it stops before anything is built or submitted unless --yes is given.

With --dry-run nothing is built, submitted or changed. deploy compares hero.toml with
what runs and shows what would be added, changed and removed (size, variables, domains,
databases, volumes, jobs, network) and the price before and after. Values of variables
are never shown. It exits non-zero when the deploy would stop, for example on a missing
secret or volume.

  heroctl deploy --project p --dry-run

With --json --dry-run the result is one object: app_name, project, action (create or
update), changes (op: add, change or remove; what, from, to), notes, problems and cost
(from_min, from_max, to_min and to_max, each ending in _micro_eur_month; null if the
price could not be read). It is written even when there are problems.

With --json the result is one object, written once the deployment was submitted:

  deployment_id, app_name, project, project_id
  image            the full image reference deployed
  url              https://<hostname>; null for a private app
  submitted        true; staged is true with --stage
  status           the deployment's recorded status, last known
  readiness        the platform's word (starting, ready, unhealthy, failed,
                   superseded, stopped, staged, discarded); null if never read
  ready, terminal  booleans from the last status read
  vm, reason, check, failure, superseded_by   as the platform reported them, else null
  outcome          ready (exit 0), not_ready, timeout, interrupted (exit 1);
                   submitted with --stage (exit 0); unknown if the platform stopped
                   reporting the deployment
  resume_command   heroctl deployments wait <deployment-id> --project p
  next_url         with --stage, where the waiting version answers; else null
  worker           whether the app is a worker
  error            only on failure

The build, push and wait output goes to stderr, and the resume command is printed
there as soon as the deployment ID is known. A failure before the submission (hero.toml
invalid, project not found, the API refused the deployment) has no result.

` + jsonFailureHelp,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDeploy(cmd, deps, deployOptions{projectName: projectName, imageRef: imageRef, stage: stage, yes: yes, dryRun: dryRun, timeout: timeout})
		},
	}

	cmd.Flags().StringVar(&projectName, "project", "", "Project name to deploy to (required)")
	cmd.Flags().DurationVar(&timeout, "timeout", defaultWaitTimeout, "How long to wait for the deployment to become ready, e.g. 10m; the deployment continues on the platform after that (resume with: heroctl deployments wait)")
	cmd.Flags().BoolVar(&stage, "stage", false, "Start the new version beside production on <app>--next.<domain>; production changes only on 'heroctl deployments promote'")
	cmd.Flags().StringVar(&imageRef, "image", "", "Deploy this existing image instead of building one (no Docker needed)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip the confirmation (a hero.toml with volumes asks first; needed without a terminal and with --json)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show what the deploy would change, and what it would cost; nothing is built or submitted")
	_ = cmd.MarkFlagRequired("project")
	// An invalid hero.toml is reported without a login, as validate does.
	cmd.Annotations = map[string]string{loginAfterChecks: "true"}

	return markJSON(cmd)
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
