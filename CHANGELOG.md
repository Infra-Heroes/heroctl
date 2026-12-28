# Changelog

Merged pull requests, grouped by week and kind. Written once a week by the changelog job
(repository ci-images); edit by hand only to add what a title does not say.

## 2026-W52 (2026-12-21 to 2026-12-27)

### Breaking changes

- Remove preview deployments ([#157](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/157))
- Freigaben in allen MCP-Werkzeugen, Person im Verlauf ([#167](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/167))
- Papierkorb: trash list, restore, delete und --permanent ([#168](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/168))
- Lokaler MCP-Server nennt den Fehlergrund ([#179](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/179))
- Abgerissene Verbindung nicht als Fehlschlag melden ([#182](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/182))
- Registrierung fragt nur Abgelehntes neu, Voraussetzungen werden genannt ([#183](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/183))
- Signup nimmt den Code einer Einladung ([#184](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/184))

### Features

- images: Images auflisten und loeschen, checkout v7 in der Vorlage ([#166](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/166))
- Fehlermeldungen nennen den richtigen Befehl ([#172](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/172))
- Eingabefehler sagen, was fehlt und was zu tippen ist ([#176](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/176))

### Fixes

- Kaputte Sonderzeichen reparieren ([#160](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/160))
- Fehlende url.PathEscape in Deployment-Pfaden ([#162](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/162))
- Hilfe nennt die echte Standard-Zeitzone der Zeitplaene ([#169](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/169))
- Custom_domains = [] entfernt die eigenen Domains ([#170](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/170))
- Verstaendliche Meldungen bei Logs, Drosselung und fehlender hero.toml ([#173](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/173))
- Hinweise nennen Projekt und App, Volume-Meldung raet das Richtige ([#174](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/174))
- Deployments wait APP wartet auf die neueste Version ([#177](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/177))
- Funde aus dem End-to-End-Test ([#178](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/178))

### CI and build

- Heroctl-Image cross-kompilieren statt emulieren ([#175](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/175))
- Go 1.27.5 als Mindestversion ([#181](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/181))

### Documentation

- readme: Volume encryption and how secrets reach the VM ([#164](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/164))

### Dependencies

- Update module github.com/bits-and-blooms/bitset to v1.30.1 ([#158](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/158))
- Update all non-major dependencies ([#163](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/163))
- Update module github.com/bits-and-blooms/bitset to v1.30.2 ([#165](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/165))
- Update module github.com/xo/terminfo to v1.3.2 ([#171](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/171))
- Update module github.com/bits-and-blooms/bitset to v1.30.3 ([#180](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/180))

### Other

- Einheitliche Repo-Struktur und Code-Qualitaet ([#161](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/161))

## 2026-W51 (2026-12-14 to 2026-12-20)

### Breaking changes

- validate: Entfernter Schluessel public ist eine Warnung, kein Fehler ([#152](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/152))

### Features

- deployments: Eine Zeile je App, was bedient, verifizierbarer Rollback ([#141](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/141))
- validate: Hero.toml streng pruefen, gleiche Regeln fuer validate und deploy ([#142](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/142))
- deployments: Delete fragt nach, --yes fuer Skripte ([#143](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/143))
- json: --json fuer deploy und den Deployment-Ablauf, CLI-Schnellstart ([#146](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/146))
- confirm: Eine Nachfrage-Regel fuer alle loeschenden Befehle, Ausnahmen fuer --json ([#147](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/147))
- json: --json fuer deployments, volumes, db, domains, jobs, network, preview, secrets und sandbox ([#148](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/148))
- json: --json fuer Org-, Konto- und lokale Befehle, damit fuer alle Befehle ([#149](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/149))
- init: Gefuehrter Modus mit Formular und erweiterten Einstellungen ([#154](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/154))
- Kosten, Betrieb und init fuer bestehende Apps ([#155](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/155))
- Open, status, top and deploy --dry-run ([#156](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/156))

### CI and build

- Plugin-release statt des veralteten plugin-gitea-release ([#153](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/153))

### Documentation

- Installation per Homebrew ([#144](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/144))
- Echtes Demo-Video im README ([#145](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/145))

### Dependencies

- Update all non-major dependencies ([#150](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/150))
- Update all non-major dependencies ([#151](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/151))

## 2026-W50 (2026-12-07 to 2026-12-13)

### Features

- tui: Umstieg auf bubbletea v2 und lipgloss v2 ([#119](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/119))
- mcp: Schreib-Tools wie im gehosteten Server ([#124](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/124))
- mcp: Instructions nennen Einladungscode und wie man ihn anfragt ([#128](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/128))
- Ereignisse und Audit-Log zeigen die E-Mail statt der Sign-in-ID ([#130](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/130))
- Guthaben zeigt Kosten pro Stunde und Reichweite ([#131](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/131))
- Heroctl agents unblock fuer Connector-Agenten ([#132](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/132))
- deploy: Auf genau dieses Deployment warten, deployments wait ([#136](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/136))
- maintenance: Warnung vor Wartungsfenstern ([#138](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/138))

### Fixes

- deps: X/cellbuf v0.0.15, main wieder gruen ([#118](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/118))
- mcp: Required nie null, prompts/resources leer ([#123](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/123))
- mcp: Keine Anweisungen an das Modell in Beschreibungen ([#126](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/126))
- mcp: Reset_sandbox nennt, dass die Sandbox gestoppt sein muss ([#127](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/127))
- mcp: List_deployments zeigt je App nur den aktuellen Stand ([#129](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/129))
- init: Go-Starter auf alpine statt distroless ([#139](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/139))

### Refactoring

- mcp: Heroctl nur noch lokal, kein --listen ([#122](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/122))

### CI and build

- Ci-go-Image immer frisch ziehen ([#135](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/135))

### Dependencies

- Update all non-major dependencies ([#115](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/115))
- Update all non-major dependencies ([#120](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/120))
- Update all non-major dependencies ([#125](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/125))
- Update all non-major dependencies ([#133](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/133))
- Update module github.com/bits-and-blooms/bitset to v1.30.0 ([#134](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/134))
- Update module github.com/mattn/go-runewidth to v0.0.33 ([#137](https://git.infra-heroes.de/InfraHeroes/heroctl/pulls/137))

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
