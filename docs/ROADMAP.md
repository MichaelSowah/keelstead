# Keelstead roadmap

**Development status · 24 December 2026 · v0.1, v0.2, v0.2.1, v0.2.2, v0.3.1, v0.3.2, v0.3.3 and v0.3.4 closed · [v0.3.5 released and tagged](milestones/v0.3.5.md#release-notes) · [v0.3.6 released and tagged](milestones/v0.3.6.md#release-notes) · [v0.3.7](milestones/v0.3.7.md) and [v0.3.8](milestones/v0.3.8.md) tagged · [v0.3.9 tagged](milestones/v0.3.9.md#package-identity) · [v0.3.10 released and tagged](milestones/v0.3.10.md#package-identity) · [v0.3.11 released and tagged](milestones/v0.3.11.md#package-identity) · [v0.3.12 released and tagged](milestones/v0.3.12.md#package-identity) · [v0.3.13 released and tagged](milestones/v0.3.13.md#package-identity) · [v0.3.14 accepted for release, tag pending](milestones/v0.3.14.md#package-identity)**

| Recent checkpoint | Status | Evidence or remaining work |
|---|---|---|
| [v0.1.3 · Application operations](milestones/v0.1.3.md) | Implemented | PHP 8.4 → 8.5 → 8.4 with PostgreSQL data preserved, Go deployment and site retirement |
| [v0.1.4 · Static and proxy routes](milestones/v0.1.4.md) | Implemented | Independent rollback of static files and proxy origins, SPA asset 404s and HTTPS forwarding |
| [v0.1.5 · CI and recovery](milestones/v0.1.5.md) | Complete | Go and PHP deployments over SSH, 720 successful requests and seven HTTPS routes restored after reboot |
| [v0.1.6 · Recovery and application data](milestones/v0.1.6.md) | Complete | Upgraded schema 11 to 16 on the VPS. Verified failed repair, interrupted migration, 32 live container sites, uploads and all five types after a clean VM reboot. The external redirect and [independent AI walkthrough](milestones/v0.1.6.md#independent-ai-walkthrough) passed with documented setup adjustments. The AI walkthrough was accepted for v0.1. |

The [v0.2 CLI](milestones/v0.2.md) records and rechecks production baselines for all five types. PHP, Go and Docker support [private container previews](CLI.md#preview-a-container-site) with isolated PostgreSQL, uploads and outbound restrictions. Static previews use independent files. [Proxy previews](CLI.md#preview-a-reverse-proxy) use a separately approved test service. [Integration controls](CLI.md#staging-integration-controls) disable delivery adapters, queues and schedules for cooperating applications. Preview pages get same-origin browser restrictions. [Encrypted backup manifests](BACKUP-RECOVERY.md#encrypted-backups) cover individual environments and the host, with daily UTC scheduling and [verified off-site transfer](BACKUP-RECOVERY.md#off-site-storage). [Migration reconciliation](CLI.md#reconcile-migration-history) checks both histories and preserves operator decisions. [Production promotion](CLI.md#promote-a-tested-release) covers web traffic for all five types. [Worker draining and scheduler ownership](CLI.md#production-processes) follow the committed production deployment. [Retained key checks](SECURITY.md#recovery-drill) cover v1 and v2. [Fresh-host recovery](BACKUP-RECOVERY.md#fresh-server-drill) supports private verification of a whole-host backup.

[v0.2.1](milestones/v0.2.1.md) adds per-site fallback, backup history, age checks, local retention, private single-site imports, confirmed public cutover and an optional masked PostgreSQL copy. The [VPS acceptance run](milestones/v0.2.1.md#vps-upgrade-and-public-cutover) verified the backup, upgrade and two cutovers on public DNS with a trusted certificate. It records two transient connection resets on a neighboring site during the first run. See the [pre-API decisions](milestones/v0.2.1.md#decisions-before-the-api) on emergency worker removal, shared locking and worker groups.

[v0.2.2](milestones/v0.2.2.md#vps-acceptance) passed live acceptance with 1,789 successful HTTPS requests during 62 switches. It switches existing routes for all five site types without reloading Caddy and allows [new uploads during capture](BACKUP-RECOVERY.md#backing-up-a-busy-site). [Hostname changes](DEPLOYMENT.md#switching-traffic) and the first conversion of older managed routes can still interrupt opening or idle connections across the host.

[Final acceptance](milestones/v0.2.md#final-acceptance) covered a source hotfix delivered through CI, interrupted clone, migration and route changes, HTTP requests across Go switches and a 12-environment restore. For the v0.3 dashboard, show the preview baseline beside the current production revision, the environment blocking a restore, and the desired and running worker and scheduler states. Require separate actions for public cutover and resuming background work.

This roadmap tracks work on `dev`. Complete the [milestone release checks](#milestone-release-checks) at each checkpoint. The [public release checks](#public-release-checks) also apply before distribution.

**Make PHP upgrades safe to test and reverse.** A team should be able to clone production privately, test PHP 8.5 against a PHP 8.4 site, promote the exact image that passed and keep every order received since cloning. A production hotfix must block a stale promotion.

Keelstead is a free, self-hosted platform for modern web applications. Its release criteria target commercial-grade reliability. Go and PHP are first-class runtimes from v0.1. Developers can publish a static frontend and deploy its API independently. Existing sites must stay available without a central service, dashboard or management agent.

**Before inviting real users**, have a human operator complete the [existing walkthrough](OPERATOR-CHECKLIST.md) on the build intended for them. Record their result and address any blocking setup problems. This applies to the first private pilot as well as public access.

This is the current version of the [original commercial platform roadmap](archive/commercial-hosting-platform-roadmap.md). It supersedes the archived scopes and estimates. The [installation guide](INSTALLATION.md) covers the current development build. No public milestone has shipped yet.

## Product commitments and decisions

- **Quality and price.** Aim for commercial-grade reliability and a free self-hosted release. No billing, mandatory hosted account or license activation is planned for v1.0. Long-term pricing remains open.
- **Licensing.** Release the core, API, CLI, agent and dashboard under [AGPL-3.0-only](../LICENSE). Publish original documentation under [CC BY 4.0](../LICENSE-DOCS). Reserve the Keelstead name, logo and official artwork under the [branding policy](../TRADEMARKS.md).
- **Scope.** Start with trusted operators on one Ubuntu 24.04 LTS server. Ship a dashboard, CLI, API, team permissions, diagnostics and recovery before the first stable release. Preserve identifiers and data ownership for multi-server management in v1.x.
- **Stack.** Use Go for Keelstead and support hosted Go applications as a first-class runtime from v0.1. Embed SQLite and install native Caddy, PostgreSQL 16 and Docker Engine on Ubuntu. Run Go, PHP and generic HTTP images in containers. Caddy serves static files and proxies approved upstreams directly.
- **Dashboard.** Build a [Vue 3 + Nuxt UI + Vite single-page application](ARCHITECTURE.md#dashboard-delivery) on the build machine and serve embedded assets through Caddy and `keelstead-api`. Keep API operations in Go. The dashboard requires no Node.js service on the host.
- **Releases.** CI builds PHP and Go images. The host accepts finished images by digest through the [CLI](CLI.md). A deployment-only CI job can invoke that operation over SSH. Keep site settings and secrets outside artifacts. Static bundles and proxy policies have their own versioned references. See the [CI/CD contract](CI-CD.md).
- **Recovery.** Preserve Keelstead state, release artifacts and any site data as distinct recovery assets. Reverting an application, static directory or route preserves live records. Database recovery is a separate, explicit operation.

See [product scope and comparison criteria](PRODUCT.md), [system boundaries](ARCHITECTURE.md) and [project names and installation paths](CONVENTIONS.md).

Before merging the first external contribution, [review future licensing needs](CONTRIBUTING.md#before-the-first-external-contribution). No contributor license agreement has been adopted.

## Application types from v0.1

| Type | First release requirement |
|---|---|
| PHP (`php`) | Supply a CI template for PHP 8.4 and 8.5. Deploy verified FrankenPHP images with an explicit HTTP port, readiness path and optional PostgreSQL. |
| Go (`go`) | Resolve the toolchain, test and compile in CI. Deploy the Linux image through the shared container engine with a configured port, health check and graceful drain. |
| Static Website (`static`) | Publish an existing build directory or bundle to Caddy. Support ordinary sites and opt-in single-page application routing. |
| Docker Image (`docker`) | Deploy a prebuilt HTTP image by digest with a configured port and readiness check. |
| Reverse Proxy (`proxy`) | Validate an existing upstream and switch or revert its route independently. |

## Internal build order for v0.1

Five types use three deployment mechanisms. PHP, Go and Docker Image share one container engine. Static Website switches a versioned file root. Reverse Proxy switches an approved upstream.

| Internal milestone | Outcome |
|---|---|
| v0.1.1 · Implemented | Repeatable initialization, diagnostics, SQLite inventory, encrypted secrets and mounted key recovery |
| [v0.1.1a · Implemented](milestones/v0.1.1a.md) | Fresh-server installation, conflict checks, dry run, unattended mode, resumable phases, workstation recovery download and confirmation |
| [v0.1.2 · Implemented](milestones/v0.1.2.md) | Shared container engine, generic HTTP image, Caddy, automatic HTTPS, live health, logs, lifecycle commands and rollback |
| [v0.1.3 · Implemented](milestones/v0.1.3.md) | PHP and Go presets, PostgreSQL, environment management, one-off commands and safe site retirement |
| [v0.1.4 · Implemented](milestones/v0.1.4.md) | Static file publication, optional single-page routing and reverse proxies |
| [v0.1.5 · Complete](milestones/v0.1.5.md) | Reusable [CI templates](../templates/ci), restricted SSH handoff, failure tests, capacity sampler and [operator guide](OPERATOR-CHECKLIST.md) |
| [v0.1.6 · Complete](milestones/v0.1.6.md) | Recover routes despite an unhealthy backend, protect running commands, record migration history, introduce environments and persist uploads with configurable container memory |

These are work checkpoints within one release. The [v0.1 checklist](milestones/v0.1.md) defines the evidence for each.

## Release sequence

| Milestone | Deliverable | Evidence required to advance |
|---|---|---|
| [v0.1 · Deployment engine · Closed](milestones/v0.1.md) | Installer, CLI, five application types, Go and PHP CI templates, secret storage, optional site databases, HTTPS and release tracking | Deploy all five types, reject failed candidates, verify rollback and reboot, pass the [v0.1.6 recovery and data tests](milestones/v0.1.6.md) and accept the [independent AI walkthrough](milestones/v0.1.6.md#independent-ai-walkthrough). |
| [v0.2 · Staging and recovery · Closed](milestones/v0.2.md) | Private clones, migration handling, worker handoff, promotion, backups and restore | Complete PHP upgrade and Go promotion drills, restore static files and routes, and handle a hotfix conflict and an interrupted job. |
| [v0.2.1 · Backup and recovery · Closed](milestones/v0.2.1.md) | Isolate backup failures, recover one site, return recovered sites to service and rehearse migrations against masked data. | Prove partial capture and retention, recover pre-migration data, verify masking and exercise a public cutover over HTTPS. |
| [v0.2.2 · Traffic switching and busy uploads](milestones/v0.2.2.md#vps-acceptance) · Closed | Switch existing routes by atomic rename and retry changing files individually. | Zero reloads during static, HTTPS proxy and Docker switches. Recovered PostgreSQL data and matching uploads from both site and host backups. |
| [v0.3 · Operator dashboard and Node.js](#proposed-v03-checkpoints) · In development | Local job queue and agent, backup concurrency, worker groups, authenticated Go API, Vue dashboard and a separate Node.js preset. | Demonstrate all CLI types through Add Application, deploy a server-rendered app and restart management services without interrupting sites. |
| v0.4 · Team operations and Python | Two-factor authentication, email alerts, team audit history, runtime catalog, team worker controls and Python preset. Email sign-in and a setup-code Create account page for the first administrator. Add users and site roles after 2FA and access review. | Demonstrate site boundaries, trace deployments, detect a failed backup and qualify a Python service. |
| v0.4.1 · Domains and SSL | Aliases, primary-domain changes, automatic HTTPS renewal and imported certificates. Read-only certificate status shipped early in [v0.3.8](milestones/v0.3.8-domains.md). | Check ownership, conflicting names and recovery after a failed change. Review private-key handling and recovery separately. |
| v0.4.2 · Scheduled tasks | Per-site cron-style tasks that run inside the site's container, with history and Run now. | Prove no overlap, deploy pauses, timeouts and container-only execution. |
| v0.4.3 · Routing rules | Typed redirects, rewrites, approved service proxies, headers and a read-only generated Caddyfile. | Verify scope, redaction, validation and rollback of a rule change. |
| v0.4.4 · Site protection | Site basic authentication, IP rules, bot filters and Cloudflare-only access. | Test proxy trust, site isolation and recovery from lockout. |
| v0.4.5 · Server panel | Keelstead-owned service restarts, disk and capacity, firewall presets, panel access, notifications and alerts on the seven-day metric history. | Bound retention and resource use. Test access recovery and keep core service controls local. |
| v0.4.6 · Files and SFTP | Browse read-only releases, manage files in uploads and grant scoped SFTP access by public key. | Test storage isolation, read-only releases, limits and account revocation. |
| v0.4.7 · Runtime settings | PHP limits, allow-listed directives, ports and health paths saved as staging candidates. Root folders come in v0.3.14. | Change production only through promotion and roll back a bad setting. |
| v0.5 · Updates and PHP-FPM | Signed releases, Keelstead upgrades, automated rebuilds, affected-site reports and PHP-FPM support | Recover an interrupted Keelstead upgrade and stage a patch for an existing application on each PHP engine. |
| v0.6 · Docker Compose | Multi-service deployments, service dependencies, storage and recovery rules | Verify coordinated upgrades and restore a multi-service application. Publish the tested compatibility matrix. |
| v1.0 · Stable public release | Independent single-server installs, documented upgrades, support diagnostics, migration by restore | A second operator installs, upgrades and restores the platform on supported hardware using only the published guides. |
| v1.x · Fleet operations | Server enrollment, capacity views, coordinated upgrades, site transfers and optional central management. Review provider snapshots, DNS, MySQL, database roles and external servers, cache engines, GitHub and CI grants. | Disconnect the controller, operate a host locally and reconcile state without replaying old jobs. Check access and recovery for each integration. |

The [dashboard proposal](milestones/post-v0.4-dashboard.md) places the remaining controls by [feature name](milestones/post-v0.4-dashboard.md#feature-map-and-preview-labels). Each action starts with its own security review. A refused action stays local while independent actions proceed. The sequence gives review order, not release dates.

Future candidates include Rust, Java and .NET build presets, MariaDB and branch previews. A compatible prebuilt HTTP image can use the Docker Image type before a dedicated preset exists.

## Proposed v0.3 checkpoints

The operator confirmed the [v0.3.5 starting baseline](milestones/v0.3.5.md#vps-starting-state) on 17 December 2026. The [18 December VPS upgrade](milestones/v0.3.6.md#vps-upgrade-complete) moved the host from `v0.3.4-rc.1` through v0.3.5 to v0.3.6 with inventory 26, queue 4 and management disabled. All 406 public HTTPS checks returned 200. The [v0.3.3 release checklist](milestones/v0.3.3.md#release-checklist) records both Linux scans on the later Step A source. The [operator drill](milestones/v0.3.md#operator-drill-on-17-december-2026) verified single-site restore. The [targeted retest](milestones/v0.3.md#final-acceptance-on-17-december-2026) confirmed that rollbacks wait for live operations and require reconciliation after an interrupted change.

| Step | Work | Evidence to advance |
|---|---|---|
| [v0.3.1](milestones/v0.3.md#v031-queue-and-local-agent) | Durable SQLite request queue and minimal local Go agent. Keep the host writer lock. | Recover after interruption without duplicate execution. Keep emergency CLI access. |
| [v0.3.2](milestones/v0.3.md#v032-backup-concurrency) · Closed | Concurrent backups, site reservations and emergency rollback priority. Deployments remain serialized. | [41 successful live rollbacks](milestones/v0.3.md#final-acceptance-on-17-december-2026), interrupted promotion recovery and backup isolation. |
| [v0.3.3](milestones/v0.3.3.md#final-acceptance) · Closed | Named worker groups, a separate scheduler and a test-only Node.js schema migration. | Seven workers and one scheduler passed deployment, rollback, promotion and 16 interruption tests on the VPS. |
| [v0.3.4](milestones/v0.3.4.md) · Closed | SSH tunnel to Caddy, Unix-only API, agent-enforced login and audit, status reads and single-site backups. | [Release checks](milestones/v0.3.4-step-e.md#release-checks) and the [live upgrade and rollback](milestones/v0.3.4-step-e.md#live-vps-rehearsal) passed. Both sites stayed online. |
| [v0.3.5](milestones/v0.3.5.md#release-notes) · Released and tagged | Dashboard for login, site inspection and single-environment backups through the v0.3.4 API. | Steps A–C passed independent review, including [backup confirmation and recovery](milestones/v0.3.5-step-c.md#independent-acceptance). The [lab checks](milestones/v0.3.5-rc.1.md) and [live rehearsal and rollback](milestones/v0.3.5-rehearsal.md) passed. An independent rebuild of `4821b91` matched [all three SHA-256 checksums](milestones/v0.3.5.md#release-notes). |
| [v0.3.6](milestones/v0.3.6.md#release-notes) · Released and tagged | Node.js 24 and 26 hosting, CI template and opt-in inventory schema 26. | Staging, promotion, rollback and recovery passed. The independent rebuild matched both Linux packages and the dashboard manifest. |
| [v0.3.7](milestones/v0.3.7.md) · Released and tagged | CLI-only permanent removal of retired environments with no surviving dependencies. | Reject linked sites, preserve a replacement site and pass separate migration, recovery and VPS reviews. |
| [v0.3.8 · Read-only dashboard](milestones/v0.3.md#v038-read-only-dashboard) · Released and tagged | Job history, capped and paged application logs, host charts kept on disk for up to 7 days, status and backup age, promotion baselines, restore blockers, retired-site list and recovery status. No new writes. | Check the `audit export --purge` root message. Closing the [AMD64 private restore exception](milestones/v0.3.7.md#private-restore-exception) moved to a separate [recovery drill](PRIVATE-RESTORES-v0.3.7.md), which passed on 20 December 2026. Verify read limits, access and accuracy under load. |
| [v0.3.9 · Typed actions](milestones/v0.3.md#v039-typed-actions) · Released and tagged | Add Application for six types ends at **registered, not yet deployed**. Rollback targets the eligible previous release. Both actions share one queue database migration for safe retries. | [Tagged at `c65b330`](milestones/v0.3.9.md#package-identity). All seven [VPS rehearsal gates](milestones/v0.3.9.md#vps-rehearsal) passed, including the return to v0.3.8 with current history. |
| [v0.3.10 · Deploy and run](milestones/v0.3.10.md) · Released and tagged | Inspect release history, authorize sources, prepare or discard a private candidate, activate, start, stop, restart and set memory. Keep static bundle preparation local. | [Tagged at `d0b8c89`](milestones/v0.3.10.md#package-identity). All seven [VPS rehearsal gates](milestones/v0.3.10.md#vps-rehearsal) passed on local `.test` sites, including the return to v0.3.9 with current history. Public activation (D5–D6) was skipped. |
| [v0.3.11 · Staging and promotion](milestones/v0.3.11.md) · Released and tagged | Prepare a private copy, seed masked data, check migrations, promote with a safety backup and retire staging. Uploads start empty and retirement is manual. | [Tagged at `f3e1b72`](milestones/v0.3.11.md#package-identity). The rehearsal included a return to v0.3.10 with current history and a reinstall of rc.3. |
| [v0.3.12 · Processes and settings](milestones/v0.3.12.md) · Released and tagged | Manage worker groups, one scheduler, environment settings, write-only secrets and uploads. | [Tagged at `c179012`](milestones/v0.3.12.md#package-identity). The rc.4 rehearsal passed the live scheduler handoff and return to v0.3.11 with current history. [D5, D6, F-1 and cleanup](milestones/v0.3.12.md#acceptance-checklist) remain open. |
| [v0.3.13 · Data and backups](milestones/v0.3.13.md) · Released and tagged | Fix the sign-in flash on reload. Create managed PostgreSQL, schedule daily backups, capture and verify archives, transfer off-site, preview retention, cancel waiting jobs and download the redacted audit export. Add [private upload copying and automatic staging expiry](milestones/post-v0.4-dashboard.md#staging-data-and-retirement-policies). | The [packaged return](JOBS.md#return-from-v0313-to-v0312) passed in the lab and [live on rc.3](milestones/v0.3.13.md#v0313-rc3--vps-rehearsal-passed--23-december-2026). The [rc.4 live check](milestones/v0.3.13.md#rc4-live-check) included cancelling a waiting job. [Tagged at `0aa4e3b`](milestones/v0.3.13.md#package-identity). [Off-site transfer, F-1, D5, D6 and cleanup](milestones/v0.3.13.md#acceptance-checklist) remain open. |
| [v0.3.14 · Root folder for every site type](milestones/v0.3.14.md) · Accepted for release, tag pending | A root folder setting for all six types, saved with each release, as other hosting panels offer: the document root for PHP (`SERVER_ROOT`) and static sites, the working directory for Go, Node.js and Docker, and optional uploaded files for reverse proxies that Caddy serves before forwarding. Set it from the CLI and the dashboard's Domain settings, as a staging candidate. | The folder stays inside the release, exists and passes the health check before going live. Promote a change, roll it back to the previous folder and reject `..`, links and missing folders. The [VPS rehearsal](milestones/v0.3.14.md#vps-rehearsal-passed--23-december-2026) passed on rc.4. |
| [v0.3 closing acceptance](#rehearsals-and-closing-acceptance) · One rented server | After v0.3.14 and before v0.4 work starts, rent one clean Ubuntu 24.04 server once for a clean installation, full-server restoration and final independent acceptance. Destroy it afterwards. | A clean installation and a full-server restore pass. |

### Backup history follow-up

- [ ] Design bounded retention for backup attempts and test long-running
  hosts across upgrades. Preserve recovery and audit evidence. Archive
  pruning leaves attempt records in place. The [dashboard catalogue](BACKUP-RECOVERY.md#attempts-and-local-retention)
  currently refuses more than 4,096 entries per directory. No attempt
  pruning ships in v0.3.13.

### Schedule recovery after a reboot

- [x] Return `stale_plan` when a schedule job is recovered after a reboot
  and nothing was changed. Fixed in v0.3.14. Before, it could ask for
  review because the old timer had a new invocation. See the [rc.3 notes](milestones/v0.3.13.md#rc3-lab-evidence).

### Wait reason for a queued change

- [x] A queued change that waits behind another change shows *Another backup
  is running* in the dashboard. It should say *Another change is in
  progress*. Found in the v0.3.13 lab rehearsal. v0.3.12 picks the text the
  same way. Only the wording was wrong. Fixed in v0.3.14.

### v0.3.14 rehearsal follow-ups

- [ ] Make the site names readable in **Switch site** and the page finder in the
  dark theme.
- [ ] Show that the folder is loading instead of *Could not read the folder.
  Refresh to try again.*
- [ ] Keep new connections during a Caddy reload
  ([F-1](milestones/v0.3.14.md#availability)).

### v0.3.11 dashboard follow-ups

1. Fix **Settings › Runtime settings › Edit** first. Connect the missed v0.3.10
   memory field to **Change memory**. Keep approved future controls visible and
   disabled with **Not connected yet**. Test every disabled control and connect
   candidate status and testing only to real staging work.
2. Stay on the current page and refresh affected data after site actions.
3. Show progress and the final outcome in the confirmation dialog.
4. Delay mismatch feedback until the operator finishes typing.
5. Preserve historical `releases.image_id` values after failed launches and
   prove the verified per-job binding takes precedence.

The [compatibility proof](milestones/v0.3.11.md#c1--return-proof-before-staging-writes)
passed against the tagged v0.3.10 programs before work began on staging writes.
The [approved plan](milestones/v0.3.11-plan.md) and [release report](milestones/v0.3.11.md)
cover the five dashboard changes and the combined review.

### Rehearsals and closing acceptance

Decided on 20 December 2026. Each release from v0.3.9 to v0.3.14 is rehearsed on the existing test VPS with synthetic sites, and its destructive and failure cases run in the local lab. No server is rented per release.

| Release | Live VPS rehearsal | Local lab |
|---|---|---|
| v0.3.9 | Add Application and rollback | Queue migration, downgrade and crash recovery |
| v0.3.10 | Deploy, activate, restart and stop | Failed deployments and interruptions |
| v0.3.11 | Staging and promotion | Interrupted migrations and recovery |
| v0.3.12 | [Processes, settings, uploads and the return to v0.3.11](milestones/v0.3.12.md#v0312-rc4--vps-rehearsal-passed--22-december-2026). The owner skipped the optional public proxy checks. | Memory exhaustion, stuck workers, secret handling, interrupted writes and TLS handshakes during reloads |
| v0.3.13 | PostgreSQL, scheduled backups, private staging uploads and opt-in stage expiry | Restore failures, copy isolation, expiry cancellation races and destructive scenarios |
| v0.3.14 | [Upgrade to inventory 28, root folder changes, files before a proxy and rollback](milestones/v0.3.14.md#vps-rehearsal-passed--23-december-2026) | Invalid paths and filesystem isolation |

Rules for every live rehearsal:

- Take and verify a backup before upgrading.
- Use synthetic sites only.
- Monitor and protect both hello sites; never change them.
- Get explicit approval at each gate.
- Rehearse the return to the previous release while preserving current data.
- Run no destructive failure injection on the shared VPS.

The one rented server comes once, in the closing acceptance above, and can be ARM64 or AMD64. The [v0.3.7 recovery drill](PRIVATE-RESTORES-v0.3.7.md) did not wait for it: it [passed](PRIVATE-RESTORES-v0.3.7.md#results) on 20 December 2026 on local AMD64 guests emulated on the operator's Mac.

The proposal keeps two-factor authentication in v0.4. Require it and review access controls before exposing management endpoints publicly. Evaluate repository-triggered CI separately from the dashboard build.

## What promotion must guarantee

1. Record the production deployment revision when cloning. Isolate any database, uploads, queues, upstreams and configuration before admitting testers.
2. Test the candidate image, static bundle or routing change in staging. Record its identity and the test result. Keep public frontend configuration portable between environments.
3. Lock production and compare its current revision with the clone baseline. A change blocks promotion until a fresh candidate has incorporated and tested the change.
4. Verify recoverability, run any approved backward-compatible migration once, then check the candidate against production settings.
5. Switch traffic, transition any workers and preserve a single scheduler owner where applicable. Keep the previous release available through the rollback window. Reconcile persisted state after interruption.

The [deployment guide](DEPLOYMENT.md) defines failure behavior. [Runtime management](RUNTIME-MANAGEMENT.md) covers updates to installed images. [Backup and recovery](BACKUP-RECOVERY.md) describes the fresh-server test.

## Effort through v0.2

The original estimate of **12–21 full-time weeks through v0.2** predates the v0.1.6 checkpoint. It assumes one experienced developer, one Linux distribution, a shared container engine and external CI. It includes implementing the templates and core CLI. It excludes the dashboard, builds initiated by Keelstead and public release.

| Work | Working days |
|---|---:|
| Go CLI, SQLite, server initialization and Docker integration | 10–16 |
| Automated installation, recovery download and installer failure tests | 5–8 |
| Caddy routing, HTTPS and site database provisioning | 6–10 |
| Deployment, staging, promotion and rollback | 10–16 |
| Backups, restore and failure tests | 10–18 |
| Additional base images, CI template and secret recovery work | 4–7 |
| Additional migration, concurrency, worker and scheduler tests | 5–8 |
| Go build, image verification, readiness and recovery tests | 5–10 |
| Static publication, generic image and proxy handling, cross-type tests | 5–10 |
| **Total through v0.2** | **60–103 working days (about 12–21 weeks)** |

**Estimate after v0.1.5 implementation.** The previous plan allocated 23–40 working days to v0.2 for staging, promotion, recovery and workload tests. The v0.2 recovery measurements use synthetic data. Before inviting users, allow time for a human walkthrough and measure recovery with representative application data. No public launch date has been set.

## Milestone release checks

Use this template per milestone. See the [v0.3.4 release checklist](milestones/v0.3.4-step-e.md#release-checks) for the latest results.

- [ ] Record the exact source commit and Go version. Verify the CLI and agent build metadata for Linux AMD64 and ARM64 using `go version -m`.
- [ ] Record dated `govulncheck` results for both Linux architectures on the final source revision. Distinguish reachable findings from those in code the programs do not call. Review outstanding advisories, document the disposition of each and repeat the checks after changes.
- [ ] For releases with a dashboard, verify the [Go-only and tagged builds](milestones/v0.3.5.md#build-and-release), record the full npm dependency check and match the embedded manifest digest to both packages.
- [ ] Record test, race, vet and applicable acceptance results in the milestone report. Track installed services and hosted application images separately from Keelstead's own binaries.

## Public release checks

- [ ] **Deferred access check.** Real 12-hour absolute session expiry on a live host. Required before the dashboard is ever reachable without the SSH tunnel. This condition applies only to that access change. No roadmap milestone depends on it. See the [v0.3.5 lab evidence](milestones/v0.3.5-rehearsal.md#absolute-expiry-evidence).
- [ ] Verify control of the [publishing locations](CONVENTIONS.md#source-and-images) and test each public domain and contact address before advertising it.
- [ ] Ship a signed download bootstrap only after release verification is available. Read prompts directly from the terminal.
- [ ] Test uninstall and explicit data retention before public beta. Keep platform upgrades in v0.5.
- [ ] Publish supported application types, OS, build toolchains, runtime and database combinations with measured resource requirements.
- [ ] Verify signed installation packages and updates. Demonstrate rollback of Keelstead and its state after an interrupted upgrade.
- [ ] Prove access limits, secret recovery, audit redaction and a private reporting process using the [security guide](SECURITY.md).
- [ ] Verify backup age and restore duration against documented recovery targets. Test a missing image, disk pressure, a failed migration and a dashboard outage.
- [ ] Have a second operator complete installation, deployment, migration by restore and recovery from the guides.
- [ ] Package the applicable license texts, attribution and third-party notices with each release. Verify that the corresponding source matches the distributed build.
- [ ] Test the dashboard's prominent source link and document how operators of modified versions can point it to their own corresponding source.
- [ ] Publish the contribution process, support policy and release channels. See [Contributing](CONTRIBUTING.md).

## Focused comparison

Limit the [Coolify and Dokploy trial](PRODUCT.md) to one private PHP upgrade and recovery workflow. Run it alongside the first implementation work. Test the broader application matrix in our own acceptance suite.
