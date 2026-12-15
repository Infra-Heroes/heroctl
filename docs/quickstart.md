# Deploy, check and roll back from the CLI (for scripts and agents)

This starts from a project that exists and an app directory with a `hero.toml`, and
runs one cycle with `--json`: deploy, read the ID and URL, wait, check the real
response, look at the logs when something is wrong, roll back to a chosen revision and
verify it. The examples use the app `web` in the project `shop` and need `jq` and `curl`.

You need: `heroctl login` done (unattended: a token in `HERO_TOKEN`), the project
(`heroctl projects list`), and a `hero.toml` with a health path such as `/healthz`
(`heroctl init web --project shop` writes a starter app).

## How `--json` behaves

- **stdout is one JSON value and nothing else.** Progress, prompts and diagnostics go to
  stderr, so `> deploy.json` is safe and you still see what happens.
- **Exit status 0 only when the deployment is ready** (or, for `deploy --stage`,
  submitted). **Every failure exits 1.** The field `outcome` tells the failures apart.
- **If the command failed after it had submitted something, the result is still written,**
  with an `error` field and the IDs you need to carry on. If it failed before (bad
  `hero.toml`, project not found, the API refused the request), stdout is empty.
- **Nothing is asked.** A command that needs confirmation needs `--yes` (a `hero.toml`
  with volumes does, for `deploy`; `rollback` always does).
- Field names are snake_case, IDs are full IDs, and what is not known is `null`.
- Every command takes `--json` except the interactive ones that `heroctl --help` lists
  (the TUI, `login`, `signup`, `console`, `exec`, `logs`, `mcp`); those refuse it with an
  error.

## 1. Deploy, read the ID and the URL

```bash
heroctl deploy --project shop --yes --json > deploy.json; echo "exit status $?"
id=$(jq -r .deployment_id deploy.json)
url=$(jq -r '.url // empty' deploy.json)      # empty for a private app
jq '{outcome, deployment_id, url, readiness, error}' deploy.json
```

`deploy` builds, pushes, submits and waits until that deployment is ready (`--timeout`,
default 5m). The resume command is printed on stderr as soon as the ID is known, so a
caller that gets cut off still has it. `submitted` is not `ready`: the result says which
one you have.

| `outcome` | meaning | exit |
|---|---|---|
| `ready` | health check passes, it receives traffic | 0 |
| `not_ready` | failed, replaced by a newer deploy, stopped (see `readiness`, `failure`, `error`) | 1 |
| `timeout` | `--timeout` ran out; the deployment carries on | 1 |
| `interrupted` | Ctrl-C or SIGTERM ended the wait; the deployment carries on | 1 |

## 2. Wait, or resume waiting

On `timeout` or `interrupted` the deployment is still on the platform. Waiting only reads,
so run it as often as you like, from any shell, with the ID alone:

```bash
heroctl deployments wait "$id" --project shop --timeout 10m --json > wait.json
jq '{outcome, readiness, failure, superseded_by}' wait.json
```

`resume_command` in every result is this command, ready to run.

## 3. Check the real HTTP response

`ready` means the platform's health check passed, not that your app answers what you
expect. Look at it yourself:

```bash
curl -fsS -o /dev/null -w '%{http_code}\n' "$url"
curl -fsS "$url/healthz"
```

## 4. Investigate when it is not ready or the response is wrong

```bash
heroctl deployments get web --project shop --json | jq '{serving, deployment_id, readiness, failure, check, reason, latest_attempt}'
heroctl logs web --project shop --tail 100
heroctl deployments events web --project shop
```

`get` describes what serves; a deploy that failed while the old version kept serving shows
up as `latest_attempt` with its `readiness`. `readiness` is the platform's word (`starting`,
`ready`, `unhealthy`, `failed`, `superseded`, `stopped`, `staged`, `discarded`), `failure` the
latest failure of the health check.

## 5. Roll back, choosing the revision by ID

```bash
heroctl deployments revisions web --project shop --json > revisions.json
jq -r '.revisions[] | [.revision_id, .live, .image, .created_at] | @tsv' revisions.json
jq '{live_revision_id, previous_live_revision_id, previous_live_revision_reason}' revisions.json
```

The revision with `live: true` serves production now. `previous_live_revision_id` is the
revision that served before it, which a rollback without a revision would use; it is `null`
(with a reason) when the platform cannot tell, and then you choose from the list. Name the
revision by its full `revision_id`:

```bash
rev=$(jq -r '.previous_live_revision_id // empty' revisions.json)
heroctl deployments rollback web "$rev" --project shop --yes --json > rollback.json
jq '{outcome, requested_revision_id, revision_id, deployment_id, warning, not_restored, error}' rollback.json
```

A rollback is a deploy of its own and waits like one (same `outcome`, same exit status,
same `resume_command`). `requested_revision_id` is the revision you asked for;
`revision_id` is the new revision the rollback created, and it is the one that becomes live
(`null` if the platform did not record it). A `warning` or a non-empty `not_restored` means
the old revision had not captured its port or health check, and the deployment kept its
current values for them.

## 6. Verify the rollback

```bash
new=$(jq -r .revision_id rollback.json)
jq -e --arg r "$new" '.live_revision_id == $r' <(heroctl deployments revisions web --project shop --json)
heroctl deployments get web --project shop --json | jq '{serving, readiness, ready, image, live_revision_id}'
curl -fsS "$url/healthz"
```

Done when `live_revision_id` is the new revision, `serving` and `ready` are `true`, and
`curl` gets the answer you expect.

## When to wait, investigate or roll back

- **`timeout` or `interrupted`:** wait again (section 2). Do not deploy again; that submits
  another deployment.
- **`not_ready`:** read `readiness`, `failure` and `error`, then the logs and events
  (section 4). `superseded` means a newer deploy replaced it: follow `superseded_by`. A
  failed deploy that the platform rolled back leaves the old version serving; fix the
  cause and deploy again, or roll back at once if production is affected.
- **`ready`, but the response is wrong (curl fails, wrong content):** roll back to the
  previous live revision (section 5), verify (section 6), then investigate the bad
  version with the logs.
