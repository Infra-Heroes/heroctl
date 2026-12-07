# Changelog

Merged pull requests, grouped by week and kind. Written once a week by the changelog job
(repository ci-images); edit by hand only to add what a title does not say.

## 2026-W49 (2026-11-30 to 2026-12-06)

### Breaking changes

- egress: Heroctl network show, set, add, remove ([#94](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/94))
- mcp: Gehosteter Server auf v1.21.0 ([#96](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/96))
- network: [network] in hero.toml, von heroctl deploy gesetzt ([#97](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/97))
- cli: Heroctl --version und -v ([#98](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/98))
- mcp: MCP-Server bei jedem Release ausrollen, ohne Scale-to-Zero ([#99](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/99))
- tokens: Agent-Tokens (--agent, revoke-agent, Agent im Audit) ([#100](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/100))
- ci: Reihenfolge build, release, docker explizit ([#101](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/101))
- approvals: Freigaben fuer Agenten in CLI und MCP ([#106](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/106))
- init: Vorlagen fuer KI-Agenten mit eigenem Model-Key ([#107](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/107))
- mcp: Release erst gruen, wenn der MCP-Server die neue Version ausliefert ([#108](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/108))
- deploy: Zurueckgerollten Deploy als Fehler melden ([#109](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/109))
- volumes: Ls, cp und rm fuer Dateien auf einem Volume ([#112](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/112))
- Heroctl tui ([#114](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/114))

### Features

- init: Starter-App mit --project, Workflows nur mit Projekt ([#102](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/102))
- agents: Heroctl agents budget (list, set, rm) ([#103](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/103))
- agents: Heroctl agents kill, die Notbremse fuer einen Agenten ([#104](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/104))
- mcp: Deploy_image Tool ([#111](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/111))

### Fixes

- mcp: Probe /healthz, not / ([#105](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/105))

### Documentation

- volumes: Hilfetext ohne geschuetzte Marke ([#113](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/113))

### Dependencies

- Update module golang.org/x/crypto to v0.60.0 ([#110](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/110))

## 2026-W48 (2026-11-23 to 2026-11-29)

### Breaking changes

- mcp: Gehostete Instanz unter mcp.heroapp.run, Version im Image ([#89](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/89))
- mcp: Adresse mcp.infra-heroes.de ([#90](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/90))
- ci: Build-Argumente des Docker-Images als Map ([#91](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/91))
- mcp: Gehosteter Server auf v1.20.2 ([#92](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/92))

### Features

- mcp: Heroctl mcp, ein MCP-Server fuer KI-Agenten ([#88](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/88))

### Fixes

- Klare Meldung, wenn ein Build ohne Auth-Einstellungen den Login nicht erneuern kann ([#85](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/85))
- deps: Gorilla/websocket wegen GO-2026-6278 ([#86](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/86))

### Dependencies

- Update module golang.org/x/net to v0.63.0 ([#87](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/87))

## 2026-W47 (2026-11-16 to 2026-11-22)

### Breaking changes

- Heroctl init creates a new app repository ([#71](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/71))
- Members invite says whether the invitation was mailed ([#73](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/73))
- Teams, Projekt-Tokens, Token-Ablauf und Besitzerwechsel ([#79](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/79))

### Features

- Logs --since/--until read the log history ([#59](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/59))
- Deploy --preview and preview delete ([#61](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/61))
- [deploy] worker = true ([#62](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/62))
- [[jobs]] and heroctl jobs (list, run, runs) ([#63](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/63))
- Heroctl ci github ([#68](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/68))
- Workspaces and preview --ttl ([#75](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/75))
- Staged deploys (deploy --stage, promote, discard) ([#76](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/76))
- Heroctl notifications und --channel ([#78](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/78))
- Heroctl exec and console ([#80](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/80))
- Heroctl sandbox commands ([#82](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/82))

### Fixes

- Check the error of the history hints (errcheck) ([#60](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/60))
- Check the errors of the jobs messages (errcheck) ([#64](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/64))
- Preview delete works with a deploy token ([#67](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/67))
- Secrets set reads the value from a pipe ([#70](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/70))

### CI and build

- Prune old Codeberg releases and container tags before each release ([#66](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/66))
- Build Windows for x86-64 only ([#65](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/65))
- Lint, gosec and govulncheck from the shared ci-go image ([#72](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/72))
- Drop the Codeberg release, image and prune steps ([#77](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/77))

### Dependencies

- Update alpine Docker tag to v3.24 ([#69](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/69))

### Other

- Guide custom domains: CNAME, no apex, TXT proof ([#81](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/81))
- Show the remote's stderr in console sessions ([#83](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/83))

## 2026-W46 (2026-11-09 to 2026-11-15)

### Features

- volumes: Heroctl volumes snapshots ([#44](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/44))
- domains: Verify_domains in hero.toml und heroctl domains challenge/verify ([#45](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/45))
- deployments: Heroctl deployments schedule und README zu Skalierung ([#46](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/46))
- deployments: Heroctl deployments revisions und rollback ([#50](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/50))
- CLI fuer Metriken, Events, Alarme, Env, Audit, Volume-Resize, deploy --image, Log-Filter ([#51](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/51))
- db: Verwaltete Datenbanken per [[databases]] in hero.toml ([#55](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/55))

### Fixes

- volumes: Restore-Entscheidung dem Server ueberlassen ([#48](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/48))
- deploy: Warnung bei ignorierten hero.toml-Schluesseln, klarer Timeout, Actions entfernt, README ([#53](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/53))

### Performance

- deploy: Status jede Sekunde abfragen ([#49](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/49))

### Tests

- Heroctl db, waitHealthy, VersionString ([#57](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/57))
- Auth, client und Deploy mit Datenbanken ([#58](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/58))

### Documentation

- Snapshots brauchen eine gestoppte Deployment ([#47](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/47))
- Autoscale-Labels ([#52](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/52))
- GitHub Action infra-heroes/deploy-action ([#54](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/54))
- Redis ist ein Cache ([#56](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/56))

### Dependencies

- Update all non-major dependencies ([#43](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/43))

## 2026-W45 (2026-11-02 to 2026-11-08)

### Dependencies

- Update module github.com/spf13/pflag to v1.1.0 ([#42](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/42))

## 2026-W43 (2026-10-19 to 2026-10-25)

### Dependencies

- Update dependency securego/gosec to v2.30.0 ([#41](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/41))
