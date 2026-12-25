<div align="center">

# 🚀 heroctl

**The official command-line interface for the Infra-Heroes platform.**


[![status-badge](https://ci.infra-heroes.de/api/badges/InfraHeroes/heroctl/status.svg)](https://ci.infra-heroes.de/repos/InfraHeroes/heroctl)

Manage your MicroVM deployments, volumes, secrets, and configurations effortlessly directly from your terminal.

[Explore Infra-Heroes](https://www.infra-heroes.de) • [Documentation](https://www.infra-heroes.de/docs) • [Showcase Examples](https://github.com/Infra-Heroes/hero-showcase)

![heroctl: init, deploy, curl and delete of a Go app](docs/media/heroctl-demo.gif)

*A real session with heroctl v1.33.1: the Go starter is ready 9 seconds after the deploy is submitted. Only the docker build is sped up. [Video (MP4, 52 s)](docs/media/heroctl-demo.mp4), recorded with [vhs](https://github.com/charmbracelet/vhs) from [heroctl-demo.tape](docs/media/heroctl-demo.tape).*

</div>

---

## 📑 Table of Contents

- [Installation](#-installation)
- [Getting Started](#-getting-started)
- [Platform Features](#-platform-features)
- [Developer Guide](#-developer-guide)

---

## 📦 Installation

Install the latest release with the install script:

```bash
curl -sL https://infra-heroes.de/install.sh | bash
```

Or with Homebrew (macOS and Linux):

```bash
brew install infra-heroes/tap/heroctl
```

*(For other platforms, or to pick a version, download the binary directly from [infra-heroes.de/downloads/heroctl](https://infra-heroes.de/downloads/heroctl/)).*

---

## 🚀 Getting Started

Deploying your application to the Infra-Heroes cloud is effortless.

**Starting from scratch?** `heroctl init my-app --project my-project` creates a starter app (static, Go, Node or Python via `--lang`) with its `hero.toml`, Dockerfile and a README, and prints the commands for its first deploy. `my-project` is the name of an existing project (`heroctl projects list`); without `--project` the instructions say `<project>` and no GitHub workflows are written.

**Rather be asked?** `heroctl init my-app -i` opens a form that walks through the settings of `hero.toml` (size, port, health check, variables, secret names, database) and shows the file as it grows. The last question leads to the advanced ones: private, custom domains, health check type, replicas, volumes, scheduled jobs and the outbound network. Enter takes the default, esc goes back, and nothing is written until you confirm. `--plain` asks line by line instead, which also works from a pipe.

**Starting an AI agent?** `heroctl init my-agent --lang agent-anthropic --project my-project` (or `agent-openai`, `agent-langgraph`) creates an agent that runs with your own model key: a small server that runs it on a signed webhook (`POST /webhook`, HMAC-SHA256 with `WEBHOOK_SECRET`) or on a schedule (`[[jobs]]`), sleeps while nothing happens (`scale_to_zero`), and reads the key from a project secret (`heroctl secrets set ANTHROPIC_API_KEY`). The README it writes shows how to trigger it and how to keep it safe (agent token, budget, approval).

**Scripts and AI agents:** [Deploy, check and roll back from the CLI](docs/quickstart.md) shows one deploy-wait-verify-rollback cycle with `--json`.

**Bringing an existing app?** Run `heroctl init --existing` in its directory. It finds the language, the port and the health check path in the files, says where it found each, and writes only `hero.toml` and, if there is none, a `Dockerfile` with a `.dockerignore`. It overwrites nothing, runs nothing of the app and sends nothing. It knows Go, Node (also Next.js and sites built with Vite, Astro or Create React App), Python (FastAPI, Flask, Django) and plain HTML; with a Dockerfile of your own, any language. Look at the files before you deploy: a port that is only set at run time cannot be found this way.

By hand you need the same two files. A `Dockerfile` that starts your app, and a `hero.toml`:
```toml
[app]
name = "my-app"

[deploy]
cpu = 1
memory_mb = 256
port = 8080
health_path = "/healthz"
```
Then continue with `heroctl validate` (step 2) and `heroctl deploy --project my-project` (step 3).

1. **Login to your account**:
   ```bash
   heroctl login
   ```

2. **Validate your configuration**:
   Check your `hero.toml` before you deploy it (no login needed):
   ```bash
   heroctl validate            # or: heroctl validate path/to/hero.toml
   ```
   The check is strict. An unknown key (a typo such as `memroy_mb`, which the message answers with "did you mean memory_mb?", or `port` under `[app]` instead of `[deploy]`) and an invalid value (a `port` outside 1-65535, a `health_check_port` outside 0-65535, an HTTP `health_path` that does not start with `/`, a negative `cpu`, `memory_mb` or replica count) are errors: every problem is listed with the file name and the exact key, and the command exits non-zero. The keys under `[env]` and `[labels]` are yours and are not checked for spelling. `heroctl deploy` runs the same checks first and stops before it builds, pushes or submits anything.

   With `--project` it also asks the platform whether the project has the secrets (`"secret:NAME"` under `[env]`) and volumes the file refers to, and prints the command that creates a missing one. This needs a login:
   ```bash
   heroctl validate --project my-project
   ```

3. **Deploy your project**:
   Navigate to your project directory containing your `hero.toml` and run:
   ```bash
   heroctl deploy --project my-project
   ```

   No Docker on this machine, or the image comes from CI or a public registry? Skip the build and deploy the image as it is. `hero.toml` still decides size, port, environment and volumes:
   ```bash
   heroctl deploy --project my-project --image docker.io/library/nginx:1.31
   ```
   The image must be one the platform can pull without credentials: a public image, or one in the hero registry.

   **From CI** (GitHub Actions): create a deploy token with `heroctl tokens create --name ci --scope deploy`, store it as the secret `HERO_TOKEN`, then:
   ```yaml
   - uses: actions/checkout@v7
   - uses: infra-heroes/deploy-action@v1
     with:
       token: ${{ secrets.HERO_TOKEN }}
       project: my-project
   ```
   The action ([infra-heroes/deploy-action](https://github.com/Infra-Heroes/deploy-action)) builds the image from your Dockerfile and deploys it; `image:` deploys an existing one instead. On other CI systems install heroctl with `curl -fsSL https://infra-heroes.de/install.sh | bash` and run `heroctl deploy --project my-project --yes --token "$HERO_TOKEN"`.
   `heroctl logs`, `deployments rollback` and the other commands take `--token` as well.
   Keys in `hero.toml` that heroctl does not know (for example `port` under `[app]` instead of `[deploy]`) and invalid values are errors, not warnings: `deploy` refuses the file before the build, with the same messages as `heroctl validate`.

   **Look first.** `heroctl deploy --project my-project --dry-run` builds and submits nothing. It compares `hero.toml` with what runs and shows what would be added, changed and removed, and the price before and after:

   ```
   web in project my-project would be updated:
     ~ memory             512 MB -> 1024 MB
     + variable LOG_LEVEL
     + job nightly        0 3 * * * UTC

   Cost: 6.57 EUR -> 9.86 EUR per month while it runs
   ```

   It shows the names of variables, never their values, and exits non-zero when the deploy would stop, for example on a missing secret or volume. `--json` gives the same for a pipeline.

   **What `deploy` waits for.** Right after the submission `deploy` prints the deployment ID, then waits for *that* deployment (never merely "the app") and prints a line whenever its readiness changes:

   ```
   Deployment "web" submitted (deployment ID: 0196c3e2-7b1f-7d3a-9c1e-2f4a5b6c7d8e). Waiting for the VM to start and the app to become healthy.
   [0s] starting: waiting for the VM to be placed and started
   [3s] unhealthy: GET /healthz returned 404
   [9s] ready: the health check passes and it receives traffic
   URL: https://web.heroapp.run
   ```

   *Ready* means the new version passes its health check and receives traffic. A worker is ready once it has started; a private app once it is healthy inside the project; a scale-to-zero app that went idle counts as ready too (it starts on the next request). A failing check while the app is still starting is not the end: `deploy` keeps waiting until the deployment is over or the time is up. Exit status 0 means ready; non-zero means the deployment failed (the rollout was rolled back, the app crashed, the submission was refused), a newer deploy replaced it (the message names the newer ID), or the wait timed out. `--timeout` (default `5m`) bounds the wait, `--stage` returns right after the submission as before.

   Ctrl-C or the timeout ends only the wait; the deployment carries on. Pick it up again, from any shell, with the ID, without submitting anything (it only reads):
   ```bash
   heroctl deployments wait 0196c3e2-7b1f-7d3a-9c1e-2f4a5b6c7d8e --project my-project --timeout 10m
   ```
   An ID is looked up in the given project only; one from another project, or a mistyped one, is reported as not found. `heroctl deployments get my-app --project my-project` shows what serves (deployment ID and live revision), the machine and the app separately (`VM: running`, `Readiness: unhealthy (GET /healthz returned 404)`) with the configured check, and labels a newer failed attempt and a staged version separately; where the platform cannot say what failed it says so and names the `heroctl logs` command to run.

---

## 📖 Platform Features

### 1. Scaling Up/Down

Infra-Heroes supports both **horizontal scaling** (number of VM replicas) and **vertical scaling** (vCPU and Memory limits).

**Horizontal Scaling** (Defined in `hero.toml`)
To specify how many isolated MicroVM instances of your app should run, use the `min_replicas` and `max_replicas` parameters:

```toml
[deploy]
min_replicas = 2
max_replicas = 5
```

**Autoscaling.** With `max_replicas` above `min_replicas` the platform watches the average CPU of the replicas every 30 seconds: above 80 % it adds one, below 20 % it removes one, always within your minimum and maximum. A new deploy, resize or restart starts with the count the autoscaler has reached, not with the minimum.

**Tuning the autoscaler per app.** The thresholds above are the platform's. An app sets its own, and can also scale on memory, with labels in `hero.toml`:

```toml
[deploy]
min_replicas = 1
max_replicas = 5

[labels]
"hero-scale-cpu-up"    = "70"   # add a replica above this average CPU (percent)
"hero-scale-cpu-down"  = "30"   # remove one below this
"hero-scale-memory-up" = "80"   # also add one above this share of the VM's memory (percent)
```

- All three are optional and take a number of percent: `cpu-up` and `memory-up` from 1 to 100, `cpu-down` from 0 to 100, and `cpu-down` must be below `cpu-up`. A value that is not valid is refused when you deploy.
- Memory is only watched when `hero-scale-memory-up` is set. It is the memory the app holds in its VM, not what the system keeps as cache, so a file cache that fills up does not count as pressure.
- A replica is removed only when CPU is below `cpu-down` **and**, if memory is watched, memory is below half of its line, so that removing one does not push the rest straight back over it. If memory is watched but cannot be read at that moment, nothing is removed.
- One replica is added or removed per check, every 30 seconds, always within `min_replicas` and `max_replicas`.

**Trying a threshold without a deploy.** This sets the CPU target of a running app: it gets a replica above 70 % and loses one below half of that. `--default` goes back to the platform's thresholds. The next `heroctl deploy` takes the thresholds from `hero.toml` again, so write a target you want to keep there; the command prints the lines.

```bash
heroctl deployments autoscale my-app --cpu 70 --project my-project
```

**Vertical Scaling** (Executed via CLI)
To adjust CPU cores and Memory limits of an active deployment, run:
```bash
heroctl deployments update my-app --cpu 2 --memory 1024 --project my-project
```
A deployment with several replicas is updated one replica after another, without downtime.

### 1a. Scale to zero

An app that is not used does not need to run. Set `scale_to_zero = true` and the platform stops it after 5 minutes without requests; the next request starts it again in about two seconds and is answered normally.

```toml
[deploy]
scale_to_zero = true
```

Scale to zero needs a single replica and no volume. Only such apps are woken by a request: an app you stopped yourself (`heroctl deployments stop`) stays stopped until you start it.

### 1b. Scheduled stop and start

Stop an app at night and on weekends, start it again in the morning:

```bash
heroctl deployments schedule my-app --project my-project \
  --stop "0 20 * * 1-5" --start "0 7 * * 1-5" --timezone Europe/Berlin

heroctl deployments schedule my-app --project my-project            # show it, with the next times
heroctl deployments schedule my-app --project my-project --off      # pause, keep the times
heroctl deployments schedule my-app --project my-project --on       # resume
heroctl deployments schedule my-app --project my-project --remove   # delete it
```

Times are cron expressions (minute hour day-of-month month day-of-week). Changing one side keeps the other.

### 1c. Going back to an earlier version (rollback)

Every deploy, resize, environment change and rollback leaves a revision behind. List them and put one back:

```bash
heroctl deployments revisions my-app --project my-project            # newest first, * = the revision that is live
heroctl deployments rollback my-app --project my-project             # back to the revision that served before (asks first)
heroctl deployments rollback my-app 8f3c1a2b --project my-project    # go back to a given revision
```

A revision is named by the last characters of its id, as the list shows them (at least four, as long as they are unique). The live revision is the newest one of the deployment that serves production, not "the one with the same image"; when the platform cannot tell (nothing serves, or no revision was recorded), nothing is marked and the output says so. A rollback without a revision goes to the newest revision before the live one that previously served production; a deploy that failed and was rolled back, or a staged version, is skipped, and when that cannot be told reliably the command asks for a revision.

The rollback redeploys the earlier image with the CPU, memory, environment, replica count, **listen port and health check** (type, path, port override) it had, and is a revision of its own, so it can be undone the same way. Revisions from before the port and health check were captured say `not captured`; rolling back to one keeps the deployment's current port and check and prints a warning. The target is shown before the question; afterwards the output names the requested revision and the new revision the rollback created (only the new one is live) and says the rollback was *submitted*; it then waits like `heroctl deploy` does until the rolled-back deployment is ready (`--timeout`, default `5m`; exit status non-zero on a failure, a replacement or a timeout, and the error names the `heroctl deployments wait <id>` command that picks the wait up again). A deployment with a volume is stopped and started again, which takes it offline for a short while. The question goes to stderr; `--yes` skips it, and without a terminal (and with `--json`) the command refuses to run without `--yes` and sends nothing (`--force` still works as the old name of `--yes`).

`heroctl deployments list --project my-project` shows one row per app (the serving deployment, else the latest attempt; a newer failed attempt and a waiting staged version are noted on the row). `--history` lists every deployment attempt.

### 1d. Watching a deployment: metrics, events, alerts, audit

```bash
heroctl deployments metrics my-app --project my-project --range 24h   # CPU, memory, network: now, average, max, course
heroctl deployments requests my-app --project my-project --days 14    # HTTP requests per day: total, ok, 4xx, 5xx
heroctl deployments events my-app --project my-project                # starts, stops, restarts, resizes, deploys
heroctl audit                                                          # who did what in your organisation
```

Ranges are `1h`, `6h`, `24h`, `7d` and `30d`. The audit log leaves out the per-request entries (`api.request`) that say nothing about what changed; `--all` shows them too.

**Alerts** notify you when a deployment stays under strain or has no healthy instance:

```bash
heroctl deployments alerts set my-app --project my-project --metric cpu_percent --threshold 80 --for 300
heroctl deployments alerts set my-app --project my-project --metric memory_bytes --threshold 400   # megabytes
heroctl deployments alerts set my-app --project my-project --metric unavailable                    # no healthy instance
heroctl deployments alerts list my-app --project my-project
heroctl deployments alerts delete my-app <id> --project my-project   # the id from the list, or its last characters
```

### 2. Getting Logs

Stream standard output and error logs directly from your isolated MicroVM running instance:

```bash
# Retrieve current logs snapshot
heroctl logs my-app --project my-project

# Stream live log outputs (Follow)
heroctl logs my-app --project my-project -f

# Only the last lines, or only lines that match a regular expression
heroctl logs my-app --project my-project --tail 50
heroctl logs my-app --project my-project --grep "error|panic"
heroctl logs my-app --project my-project -f --grep timeout

# History: survives restarts, crashes and deletes (kept 30 days)
heroctl logs my-app --project my-project --since 2h
heroctl logs my-app --project my-project --since 2d --until 1d --grep "panic"
```

Without `--since`/`--until` you get the running instance's output. With either you get the history of all runs, oldest line first, at most 5000 lines (`--tail N` keeps the newest N). Times are RFC 3339 timestamps or a time ago (`90m`, `6h`, `2d`). `--follow` only works on the live output.

### Deploy from GitHub with one command

```bash
cd my-app                                   # the directory with hero.toml
heroctl ci github --project my-project --set-secret
git add .github && git commit -m "Deploy to Infra-Heroes" && git push
```

`heroctl ci github` writes `.github/workflows/deploy.yml` (deploys on every push to `main`, or `--branch`). `--image` deploys an existing image instead of building one. With `--set-secret` it creates a deploy token and stores it as the repository secret `HERO_TOKEN` through the GitHub CLI (`gh`); the token is never printed or written to a file. Without it, the command only writes the files and prints the two commands for the secret. Existing workflow files are not overwritten without `--force`.

### Workers (background processes)

A queue consumer, a bot or a long-running job has nothing to answer on a port. Mark it as a worker:

```toml
[app]
name = "queue-worker"

[deploy]
worker = true
memory_mb = 256

[env]
QUEUE_URL = "secret:QUEUE_URL"
```

```bash
heroctl deploy --project my-project --yes
heroctl logs queue-worker --project my-project --follow
```

A worker has no address, no health check and no `port` or `health_path`; it counts as started once it has been running for a few seconds. It is never public and cannot `scale_to_zero` (nothing would ever start it again), and `heroctl validate` refuses `custom_domains` and the health settings on it. If the process exits or crashes, the platform restarts it.

### Scheduled jobs

Run a command of your app on a schedule: a nightly cleanup, a report every 15 minutes. A job is your app's image started with another command; it costs nothing between runs and is billed for the time a run takes.

```toml
[[jobs]]
name = "cleanup"
schedule = "0 3 * * *"                  # minute hour day month weekday, in UTC
command = "python cleanup.py"
timezone = "Europe/Berlin"              # optional, default UTC
timeout = "30m"                         # optional, default 1h, at most 24h
memory_mb = 1024                        # optional, default: the app's
```

```bash
heroctl deploy --project my-project               # creates the jobs next to the app
heroctl jobs list --project my-project
heroctl jobs run shop-cleanup --project my-project    # a run now, outside the schedule
heroctl jobs runs shop-cleanup --project my-project   # newest runs: start, duration, exit code
heroctl logs shop-cleanup --project my-project --since 2h
```

Each job is a deployment of its own, named `<app>-<job>`. The command goes through `sh -c`, so `cd x && ./run | tee log` works; the job gets the app's environment and secrets. Runs never overlap (a tick is skipped while the last run is still going), a failed run is not retried, and a run that exceeds its `timeout` is stopped. A job removed from `hero.toml` is removed by the next deploy.

### 3. Bring your own domain

Run an app under your own domain in three steps. You never enter an IP address.

1. **CNAME at your DNS provider.** Use a subdomain such as `www.example.org`;
   a bare `example.org` (apex) cannot be a CNAME, and an A record would pin the
   load balancer's IP, which can change.

   ```txt
   www.example.org   CNAME   ingress.infra-heroes.de.
   ```

   Mind the dot at the end. Without it many providers (Hetzner among them)
   append the zone, and the record becomes
   `ingress.infra-heroes.de.example.org`. `heroctl domains verify` spots that.

2. **List it in `hero.toml`**, and ask for the ownership proof:

   ```toml
   [app]
   name = "my-app"
   custom_domains = ["www.example.org"]
   verify_domains = true
   ```

3. **TXT record for the proof.** With `verify_domains = true` a deploy waits
   until every domain carries its record:

   ```bash
   heroctl domains challenge www.example.org --project my-project   # shows CNAME and TXT
   # _hero-challenge.www.example.org   TXT   hero-verification=<token>
   heroctl domains verify www.example.org --project my-project      # checks TXT and CNAME now
   heroctl deploy --project my-project
   ```

   If a record is missing, the deploy stops and lists the records still to add.
   Once verified, a domain stays verified for your organisation. Without
   `verify_domains` a domain is routed without proof, as before.

To remove a domain, take it out of the list and deploy. `custom_domains = []`
removes all of them. A `hero.toml` without `custom_domains` (and without
`[labels]`) leaves the domains of the app as they are.

The same works in hero-platform: in the order form under *Advanced options*,
*Custom domains* shows the CNAME and the TXT record for each domain and checks
them before the deploy.

#### Certificates

- Every custom domain gets its own Let's Encrypt certificate, issued and renewed
  by the platform's Traefik. Let's Encrypt validates over port 443 (TLS-ALPN-01),
  so the CNAME is all it needs; port 80 plays no part.
- The TXT record only proves ownership to the platform; Let's Encrypt does not
  read it.
- The certificate is requested once the domain is deployed. The first request
  can take a few seconds or fail once while it is issued; a retry then succeeds.
- `*.heroapp.run` is covered by a wildcard certificate (DNS-01 against the
  Hetzner zone).
- Wildcards such as `*.example.com` are not supported; list each hostname.

#### Under the hood

hero-api appends the domain to the app's Traefik router rule in Consul:

```
Host(`my-app.heroapp.run`) || Host(`www.my-app.heroapp.run`) || Host(`www.example.org`)
```

### Images

Every `heroctl deploy` that builds pushes an image and leaves the older ones in the registry.

```bash
heroctl images list --project my-project              # newest first, with the apps that need each image
heroctl images delete 9a21be8 --project my-project    # asks first; --yes to skip
```

An image an app needs cannot be deleted: one it runs, is stopped on or has staged, and for an hour after a change the one before it, which a failed rollout returns to. An app that only has an image in its history can no longer be rolled back to it once it is deleted; the question names those apps.

### 4. Volumes (persistent block storage)

Attach high-availability persistent storage volumes to your MicroVM. Every new volume is encrypted (LUKS2) with a key of its own that only the server running your app can fetch; volumes created before 23 December 2026 stay unencrypted until you replace them.

1. **Create the Volume:** Create a storage block device inside the project:
   ```bash
   heroctl volumes create my-volume-name --size 10 --project my-project
   ```

2. **Mount the Volume:** Map the volume to a mount path inside the guest OS using `hero.toml`:
   ```toml
   [[volumes]]
   name = "my-volume-name"
   mount = "/var/lib/db-data"
   ```

3. **Grow it:** A volume can be made larger, never smaller:
   ```bash
   heroctl volumes resize my-volume-name --size 20 --project my-project
   ```

4. **Recovery points (snapshots):** Take, list, remove and restore point-in-time copies, or let the platform take one every day:
   ```bash
   heroctl volumes snapshots create my-volume-name --project my-project      # a manual one; the deployment must be stopped
   heroctl volumes snapshots list my-volume-name --project my-project
   heroctl volumes snapshots restore my-volume-name <snapshot> --project my-project   # deployment must be stopped; asks first; --yes to skip
   heroctl volumes snapshots delete my-volume-name <snapshot> --project my-project    # asks first; --yes to skip

   # Automatic: every day at 03:00 UTC, keep the newest 10 (1-14)
   heroctl volumes snapshots schedule my-volume-name --project my-project --at 3 --keep 10
   heroctl volumes snapshots schedule my-volume-name --project my-project          # show it
   heroctl volumes snapshots schedule my-volume-name --project my-project --off
   ```
   A running app holds its volume exclusively, so a snapshot can only be taken, and restored, while the deployment is **stopped** (`heroctl deployments stop`); the daily schedule skips a volume that is in use and says so in `heroctl volumes snapshots schedule`. Snapshots are crash-consistent. Restoring discards everything written since. Snapshots you take without a name are called `manual-<UTC time>`; the schedule only ever removes automatic ones (`auto-<UTC time>`), yours stay until you remove them. For a database that must not stop, back it up from inside the app too.

   Files on a volume of a running app (needs exec enabled and an interactive `heroctl login`):

   ```bash
   heroctl volumes ls web --project my-project                       # the volume's top folder
   heroctl volumes cp backup.sql web:/data/ --project my-project     # upload into a folder
   heroctl volumes cp web:/data/report.pdf . --project my-project    # download
   heroctl volumes cp web:/data/app.log - --project my-project | tail
   heroctl volumes rm web:/data/cache -r --project my-project        # a folder with everything in it; asks first; --yes to skip
   ```

   Paths are absolute below a mount path, or relative to the app's only volume. Nothing outside the volume is reachable, not through `..` and not through a symlink. The platform has the same as a file browser on the deployment's Data tab.

### Asking before something is deleted

Commands that delete or hand over something ask first, on stderr, naming what goes: `trash delete`, `deployments delete`, `projects delete`, `secrets delete`, `teams delete`, `tokens delete`, `tokens revoke-agent`, `notifications delete`, `members remove`, `members invitations revoke`, `members transfer-owner`, `volumes destroy`, `volumes rm`, `volumes snapshots delete` and `restore`, `images delete`, `db destroy`, `sandbox delete` and `reset`, `agents kill`, and `deployments rollback`. Anything but `y` or `yes` (including just Enter) aborts with exit status 0. Without a terminal (a script, CI, closed stdin) they refuse, send nothing, exit non-zero and print the command to run again with `--yes`, which skips the question. `--force` still works on the commands that had it.

### The trash

Volumes, secrets, apps, databases, sandboxes and projects are not gone at once when you delete them. They go to the trash, cost nothing there and can be restored for 7 days. A sandbox, and the disk it had before a reset, stays for 3 days (the newest 10 of each project). After that they are removed for good.

```bash
heroctl trash list                                   # everything that can be restored; --project for one project
heroctl trash restore app-db --project my-project    # a database comes back with its volume and secrets
heroctl trash restore data --project my-project --kind volume --name data-old   # under another name
heroctl trash restore my-project                     # a project with everything in it
heroctl trash delete data --project my-project       # remove it for good; asks first
heroctl volumes destroy data --project my-project --permanent                   # skip the trash
```

- The name of a deleted volume, secret or app is free again at once. A restore is refused while that name is in use. The name of a deleted project stays taken while it is in the trash.
- `projects delete` takes the project's volumes along.
- AI agents and deploy tokens can neither restore nor delete for good.
- With `--json` the deletes report `trash_until`, null when the delete was final.

### 5. Secrets

Sensitive configurations (passwords, private keys, database connections) are kept only in the platform's secret store, encrypted at rest. They are write only: you can set and replace a secret, never read it back.

```bash
# Set a secret (the value is asked for at a hidden prompt, so it never lands in your shell history)
heroctl secrets set DB_PASSWORD --project my-project

# List secret keys (values are never exposed)
heroctl secrets list --project my-project

# Delete a secret (asks first; --yes to skip)
heroctl secrets delete DB_PASSWORD --project my-project
```
Secrets are injected as environment variables inside your MicroVM on boot using the `secret:KEY` syntax in your `hero.toml`. The platform database and the scheduler only see the reference; the value reaches the VM over a private channel of its host and is never written to its disk.

### 6. Environment Variables

Define non-sensitive public environment variables directly in your `hero.toml` configurations:

```toml
[env]
NODE_ENV = "production"
LOG_LEVEL = "info"
API_ENDPOINT = "https://api.external.com"
```
Env variables are loaded and made available to your application process on start.

To change them on a running deployment without a new build, which redeploys it with the new environment:

```bash
heroctl deployments env list my-app --project my-project
heroctl deployments env set my-app LOG_LEVEL=debug --project my-project
heroctl deployments env set my-app DB_PASSWORD=secret:DB_PASSWORD --project my-project   # a project secret, never the value
heroctl deployments env unset my-app LOG_LEVEL --project my-project
```

Values are shown as they were set, so a secret appears as its reference.

### 7. Databases

A microVM runs one image, so a database is not a sidecar inside your app's VM. It is a private deployment of its own in the same project, with a volume and a generated password, and your app gets the connection URL as an environment variable. Declare it next to the app in `hero.toml`:

```toml
[[databases]]
name    = "db"          # becomes the service name <app>-db
engine  = "postgres"    # postgres, mariadb (MySQL compatible) or redis
version = "17"          # optional; postgres 17, mariadb 11.4, redis 8 by default
size_gb = 5             # optional; size of the data volume

[[databases]]
name   = "cache"
engine = "redis"
```

On the next `heroctl deploy` the database is created, started and waited for, and your app receives `DATABASE_URL` (`REDIS_URL` for redis; `env = "NAME"` picks another name, which you need when two databases would share one). A database that already exists is left alone, so deploying the app never restarts it. A stopped one is started again.

```bash
heroctl db list --project my-project                 # the databases of a project
heroctl db destroy my-app-db --project my-project    # deletes it with its data, volume and secrets; asks first; --yes to skip
```

Good to know:

- The password is generated and kept as a project secret; you never handle it. Creating the secrets needs a token with scope `all`. A deploy-scope token (CI) can use databases that exist, not create them: create them once from your machine.
- Reach the database only from apps of the same project, by its short name (`my-app-db`). It has no public address.
- `mysql` is accepted as `engine` and means MariaDB: the official MySQL image does not start in a microVM.
- Redis has no password; it is reachable only inside the project's isolated network. Treat it as a cache: it saves snapshots to its volume (after 60 s with 10000 changes, 5 min with 100, an hour with 1), so a restart can lose the changes since the last one. If you need durable data, use postgres or mariadb.
- Backups: a running volume cannot be snapshotted, so dump the data from your app (`pg_dump`, `mysqldump`) and store it outside.

The platform's internal DNS (`<app>.svc.platform`, with `search svc.platform` set in every VM) resolves service names to private VXLAN IPs, which keeps tenants apart.

### 8. Sandboxes

A sandbox is a persistent Linux VM (Debian with tmux, git, curl and build tools; user `hero` with sudo) that you work in. It is a deployment of its own kind: it is billed, started and stopped like any other.

```bash
heroctl sandbox create dev --project my-project                  # 1 vCPU, 2048 MB, 20 GB by default
heroctl sandbox create dev --project my-project --cpu 4 --memory 8192 --disk 50 --secret GH_TOKEN
heroctl sandbox list --project my-project
heroctl sandbox console dev --project my-project                 # attaches to tmux session "main"
heroctl sandbox console dev --project my-project --raw           # plain shell, no tmux
heroctl sandbox exec dev --project my-project -- git --version
heroctl sandbox stop dev --project my-project
heroctl sandbox start dev --project my-project
heroctl sandbox reset dev --project my-project                   # stopped only: fresh base image, files lost
heroctl sandbox delete dev --project my-project                  # asks first; --yes to skip
```

Everything on your sandbox's filesystem survives stop, start, restarts and host moves until you `reset` or `delete` the sandbox. Running processes do not survive a stop or a host failure. A hardware failure can lose only the last seconds of unflushed writes. If your balance stays exhausted for 30 days, the sandbox and its data are deleted; the debt remains. During the trial the storage behind a sandbox has a single replica.

- Each `--secret KEY` puts the project secret `KEY` (see Secrets) into the sandbox's environment.
- The console attaches to a persistent tmux session, so laptop sleep, network loss and session limits do not end your work: reconnect and you are back in it.
- Console and exec need an interactive `heroctl login`; a personal access token is refused.

### 9. Outbound network: allowed and denied destinations

All apps, databases and sandboxes of a project share one outbound network. A list decides where it may connect:

- `allow`: only the listed destinations (plus the platform's private ranges such as other services of the project)
- `deny`: everything except the listed destinations
- `off`: no list (it is kept for later)

```bash
heroctl network set --project my-project --mode allow --rule api.openai.com:443 --rule 10.0.0.0/8
heroctl network add --project my-project pypi.org:443 files.pythonhosted.org:443
heroctl network remove --project my-project 10.0.0.0/8
heroctl network show --project my-project
heroctl network set --project my-project --mode off
```

- A destination is an IP address, a network or a hostname, optionally with `:port` and `/tcp` or `/udp` (`1.1.1.1:53/udp`, `[2001:db8::/32]:443`).
- Hostnames are looked up when the list is saved and every few minutes after; `show` lists the addresses. Services behind large CDNs change addresses often, so a hostname is a convenience, not a guarantee.
- Requests from the internet to public apps are not affected. Keep an app off the internet with `private = true` in `hero.toml`.
- The operator can block a project as a whole; `show` says so.

The list can also live in `hero.toml`; `heroctl deploy` sets it before it builds, and `heroctl validate` checks it:

```toml
[network]
mode = "allow"
rules = ["api.openai.com:443", "pypi.org:443", "10.0.0.0/8"]
```

- The list belongs to the project, not the app. The last deploy with a `[network]` section wins, and `deploy` warns when it replaces a different list.
- Without a `[network]` section the list is left as it is.
- A list the platform refuses (a hostname that does not resolve, say) stops the deploy before anything is built.

### 10. AI agents (MCP server)

Prefer the plain CLI for an agent that has a terminal? See [Deploy, check and roll back from the CLI](docs/quickstart.md) (every command takes `--json`, except the interactive ones that `heroctl --help` lists).

`heroctl mcp` runs a Model Context Protocol server on stdio. An MCP client such as Claude Code, Claude Desktop or Cursor starts it and gets tools for projects, deployments, status, logs, events, metrics and revisions.

```bash
claude mcp add infraheroes -- heroctl mcp --only-project my-project
```

```json
{"mcpServers": {"infraheroes": {
  "command": "heroctl",
  "args": ["mcp", "--allow-writes", "--only-project", "my-project"],
  "env": {"HERO_TOKEN": "<a read-only or project-scoped token>"}}}}
```

- Every tool only reads unless you pass `--allow-writes`, which adds `create_project`, `deploy_app`, `create_sandbox`, `reset_sandbox`, `deploy_image` (a new image for a running app, everything else kept), `rollback_deployment`, `start_deployment`, `stop_deployment`, `restart_deployment`, `run_job`, `set_env` (merges by default), `set_secret` (write-only), `scale_deployment`, `set_domains` and `delete_deployment`. Stop, rollback, deploy-image, reset and delete are marked destructive, so the client asks first.
- `--only-project` refuses every other project before anything reaches the API.
- There is no tool that reads secret values, and none for a shell.
- Log lines are capped at 500 per call and marked as app output: an agent must treat them as data, not as instructions.
- `HERO_TOKEN` works for every heroctl command like `--token`, and keeps the token off the command line.

**Hosted (HTTP):** the platform serves the same tools itself at `https://mcp.infra-heroes.de/mcp` (part of hero-api). Every request brings its own platform token as `Authorization: Bearer`, and the tools act with exactly that token. heroctl runs only on your machine.

```bash
claude mcp add --transport http infraheroes https://mcp.infra-heroes.de/mcp \
  --header "Authorization: Bearer $HERO_TOKEN"
```

**Agent tokens.** Give each agent a token of its own:

```bash
heroctl tokens create --name claude --agent claude-code --scope read --project my-project
heroctl tokens list                         # AGENT column
heroctl tokens revoke-agent claude-code     # every token of that agent stops at once; asks first; --yes to skip
```

- An agent token lives one day unless `--expires` says otherwise, 30 days at most, and never has scope `all`.
- The audit log (`heroctl audit`) shows its calls as `agent claude-code for <you>`.

**Ask a person first.** An owner or admin can make an agent's deploy, promote, rollback, stop and deletes wait for a person:

```bash
heroctl agents approval claude-code on
heroctl approvals list                      # what waits
heroctl approvals approve <id>              # or: deny <id>
```

The agent's request is then refused with an approval id (HTTP 428), and the organisation's owners and admins get a mail. Once approved, the agent sends the same request again within 15 minutes with `--approval <id>` (or `HERO_APPROVAL`); in MCP, `stop_deployment` and `rollback_deployment` take `approval_id`, and `get_approval` tells the agent whether it was decided. An approval works once and only for exactly the request it was given for.

---

### 11. Costs, budget and invoices

**Before you deploy.** `heroctl estimate` reads `hero.toml` and prints what the app will cost per hour and per month, databases included; with `--project` the volumes too. `heroctl deploy` prints the same line before it submits, and `heroctl init -i` while you choose a size.

```bash
heroctl estimate --project my-project
```

**What it did cost.** The usage per project and app, the most expensive first. Periods are in UTC:

```bash
heroctl billing usage                                       # this month
heroctl billing usage --month 2026-11 --by project,usage_type
heroctl billing usage --month 2026-11 --csv > november.csv
heroctl billing usage --month 2026-11 --pdf november.pdf
heroctl billing invoices                                    # every invoice, with its payment
heroctl billing invoices download I-2026-0001               # the PDF; --credit-note for the one of a refund
```

**A budget warns by email** at 80 % and 100 % of a monthly amount. It stops nothing. Without `--project` it is the one of the organisation, which only owners and admins see:

```bash
heroctl budget set 50
heroctl budget set 20 --project my-project
heroctl budget show --project my-project
heroctl budget rm --project my-project
```

**Automatic top-up** charges your payment method when the balance gets low. The first payment stores the method; you complete it in the browser:

```bash
heroctl balance auto-topup setup 25               # prints the checkout link
heroctl balance auto-topup set --threshold 10     # from now on: 25 euros whenever less than 10 are left
heroctl balance auto-topup                        # the settings
heroctl balance auto-topup off                    # keeps the payment method; remove deletes it
```

### 12. Everything at a glance

```bash
heroctl status                                # all apps of all projects, the balance and how long it lasts
heroctl top                                   # live CPU and memory of every running app; Ctrl-C ends
heroctl top --project my-project --once       # one table, for a script
heroctl open my-app --project my-project      # the app in the browser; --console for its page in the console
```

`status` marks what needs a look with `!`, such as an app whose newest deploy failed. `open` prints the address instead with `--print` and when there is no terminal. These commands only read.

### 13. Shell completion

TAB completes commands and flags, and also the names of your projects and apps. Those come from the platform, so you have to be logged in; an app's name needs `--project` first (or a workspace with a project).

```bash
source <(heroctl completion zsh)      # this shell; bash, fish and powershell work too
heroctl completion zsh --help         # how to keep it
```

## 💻 Developer Guide

This section is for contributors and developers working on the `heroctl` CLI codebase.

### Building from Source

To build the standard binary locally:
```bash
make build
./heroctl --help
```

### Development Tasks

We use a `Makefile` for all common development tasks:
- `make build`: Build the binary into the root directory.
- `make test`: Run unit and integration tests.
- `make fmt`: Format Go code.
- `make tidy`: Tidy go module dependencies.
- `make lint`: Run `golangci-lint` (installs automatically if missing).
- `make security`: Run `gosec` and `govulncheck` to scan for vulnerabilities.

### Release housekeeping

Release binaries and container images are published to Forgejo. The website copies the four newest releases to https://infra-heroes.de/downloads/heroctl/<tag>/ at its deploy, which is where install.sh and the GitHub deploy action download from (Codeberg no longer resolves).
