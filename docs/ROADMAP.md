# Keelstead roadmap

**Development status · 1 January 2027 · v0.1, v0.2, v0.2.1, v0.2.2, v0.3.1, v0.3.2, v0.3.3 and v0.3.4 closed · [v0.3.5 released and tagged](milestones/v0.3.5.md#release-notes) · [v0.3.6 released and tagged](milestones/v0.3.6.md#release-notes) · [v0.3.7](milestones/v0.3.7.md) and [v0.3.8](milestones/v0.3.8.md) tagged · [v0.3.9 tagged](milestones/v0.3.9.md#package-identity) · [v0.3.10 released and tagged](milestones/v0.3.10.md#package-identity) · [v0.3.11 released and tagged](milestones/v0.3.11.md#package-identity) · [v0.3.12 released and tagged](milestones/v0.3.12.md#package-identity) · [v0.3.13 released and tagged](milestones/v0.3.13.md#package-identity) · [v0.3.14 released and tagged](milestones/v0.3.14.md#package-identity) · [v0.4.1 released and tagged](milestones/v0.4.1.md#package-identity) · [v0.4.2 released and tagged](milestones/v0.4.2.md#package-identity) · [v0.4.3 released and tagged](milestones/v0.4.3.md#package-identity) · [v0.4.4 released and tagged](milestones/v0.4.4.md#package-identity) · [v0.4.5 released and tagged](milestones/v0.4.5.md#package-identity) · [v0.4.6 released and tagged](milestones/v0.4.6.md#package-identity) · [v0.4.7 released and tagged](milestones/v0.4.7.md#package-identity) · [v0.4.8 released and tagged](milestones/v0.4.8.md#package-identity) · [v0.5.1 released and tagged](milestones/v0.5.1.md#package-identity) · [v0.5.2 released and tagged](milestones/v0.5.2.md#package-identity) · [v0.6.1 released and tagged](milestones/v0.6.1.md#package-identity) · [v0.7.1 released and tagged](milestones/v0.7.1.md#package-identity) · [v0.8.1 released and tagged](milestones/v0.8.1.md#package-identity)**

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
- **Stack.** Use Go for Keelstead and support hosted Go applications as a first-class runtime from v0.1. Embed SQLite and install native Caddy, PostgreSQL 16 and Docker Engine on Ubuntu. Add MySQL in v0.4.2. Run Go, PHP and generic HTTP images in containers. Caddy serves static files and proxies approved upstreams directly.
- **Dashboard.** Build a [Vue 3 + Nuxt UI + Vite single-page application](ARCHITECTURE.md#dashboard-delivery) on the build machine and serve embedded assets through Caddy and `keelstead-api`. Keep API operations in Go. The dashboard requires no Node.js service on the host.
- **Releases.** CI builds PHP and Go images. The host accepts finished images by digest through the [CLI](CLI.md). A deployment-only CI job can invoke that operation over SSH. Plain PHP files come from a repository or a ZIP since [v0.4.5](#v04--php-end-to-end), and from CI since v0.4.6. npm and Go builds stay outside the server. Keep site settings and secrets outside artifacts. Static bundles and proxy policies have their own versioned references. See the [CI/CD contract](CI-CD.md).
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
| [v0.4 · PHP, end to end](#v04--php-end-to-end) · In development | Every control on a PHP site works in the dashboard, with the number of steps in the design preview. Eight releases, v0.4.1 to v0.4.8. | Take one real Laravel application and one plain PHP application from nothing to daily running without a terminal. |
| [v0.5 · Node.js and static sites](#v05-to-v07--the-other-types) | Finish Node.js, then Static. Both take finished builds from CI or your computer. | One server-rendered application, one API and one built single-page application pass the [finish line](#when-a-type-is-finished). |
| [v0.6 · Python and Go](#v05-to-v07--the-other-types) | Add the Python type, then finish Go. | One ASGI, one WSGI and one Go application pass the finish line. |
| [v0.7 · WordPress, Docker and reverse proxy](#v05-to-v07--the-other-types) | Add the WordPress type, then finish the settings particular to Docker images and proxies. | A new WordPress site and all remaining types pass the finish line. |
| [v0.8 · Team and server](#v08-to-v1x--beyond-one-site) | Accounts, roles, team audit, alerts and server settings. | Demonstrate site boundaries, trace a change to a person and detect a failed backup. |
| [v0.9 · Updates and Docker Compose](#v08-to-v1x--beyond-one-site) | Signed releases, Keelstead upgrades, automated rebuilds and multi-service sites. | Recover an interrupted Keelstead upgrade. Coordinate the upgrade and restore of a multi-service application. |
| [After v0.9 · Ready for the public](#after-v09--ready-for-the-public) | Real applications, user documentation and the landing page. | A developer who has never seen Keelstead installs it and puts a site online using only the website and the documentation. |
| v1.0 · Stable public release | Independent single-server installs, documented upgrades, support diagnostics, migration by restore | A second operator installs, upgrades and restores the platform on supported hardware using only the published guides. |
| v1.x · Fleet operations | Server enrollment, capacity views, coordinated upgrades, site transfers and optional central management. Review provider snapshots, DNS, external database servers and CI grants. | Disconnect the controller, operate a host locally and reconcile state without replaying old jobs. Check access and recovery for each integration. |

The [dashboard proposal](milestones/post-v0.4-dashboard.md) places the remaining controls by [feature name](milestones/post-v0.4-dashboard.md#feature-map-and-preview-labels). Each action starts with its own security review. A refused action stays local while independent actions proceed. The sequence gives order, not dates.

Future candidates include Rust, Java and .NET build presets, MariaDB and a preview for every branch. A compatible prebuilt HTTP image can use the Docker Image type before a dedicated preset exists.

## One type at a time

**Owner decision, 24 December 2026.** Finish one site type completely before starting the next. The earlier plan split v0.4 by feature across every type, so no type was ever complete. PHP needed work from v0.4.1 to v0.4.7, v0.5 and v1.x.

1. **PHP builds the shared parts.** Later types reuse them and add only what is their own.
2. **The design preview is the target.** Keep its screens, options and number of steps. If safety needs an extra step, show the owner the steps before and after and get a decision first.
3. **Cut steps, never options.** The users are developers. Fill in a good default and leave every field available.
4. **Small releases.** Each release finishes one part of the type that can be used by itself. Split a release that is too large to test in one sitting.
5. **Test only the new part by hand,** on one site of the current type. Automated tests cover the other types, which keep everything they already do.
6. **Switch a shared feature on for another type early** only when its automated tests pass there. Otherwise leave the control visible and disabled with **Not connected yet**.
7. **Security never waits for a later release.** Each new permission is reviewed in the release that adds it.

### When a type is finished

- [ ] A new site goes online from every source the type offers, on one page with one button.
- [ ] Every control in the site's 11 tabs works. Controls that do not apply to the type are left out. The [terminal-only tasks](milestones/post-v0.4-dashboard.md#part-c--terminal-by-design) and [exclusions](milestones/post-v0.4-dashboard.md#wont-build) stay as they are.
- [ ] Each action takes no more steps than the preview.
- [ ] Deploy, failed update, rollback, staging, promotion, backup and restore pass on a real application of that type.
- [ ] The owner completes the everyday walkthrough without a terminal.

## v0.4 · PHP, end to end

**The test for v0.4.** A developer with an existing Laravel project can create a site, connect a database, preview it, publish it, deploy updates and recover from mistakes without opening a terminal. v0.4 has no closing test of its own. Real applications are tested [after v0.9](#after-v09--ready-for-the-public).

| Release | What you can do when it ships | Evidence to advance |
|---|---|---|
| **[v0.4.1 · Shorter everyday steps](milestones/v0.4.1.md)** · Released | Add a PHP or Laravel site from a Docker image on one page, using a tag or a digest. Its PostgreSQL database is connected under the names Laravel expects. Choose **Only me for now**, open the private preview, then **Put online**. Deploy, restart, stop and roll back with one form or one confirmation. See progress and results on the same page, recent activity and **Visit site**. | Take a real Laravel image from **Add site** to online with no terminal and no knowledge of Keelstead's own variable names. Pass a separate security review of the private preview. Compare the steps for every action before and after. Prove that health checks, stale-plan checks, rollback and audit still hold, and that a restart keeps the site online. The [VPS rehearsal](milestones/v0.4.1.md#vps-rehearsal-passed--25-december-2026) passed. |
| **[v0.4.2 · Databases and variables](milestones/v0.4.2.md)** · Released | Create PostgreSQL or MySQL databases with the names you type, more than one per site. Add and remove users. Connect from your own computer. Change passwords. Use **Save and restart** or **Save for later** for variables. | Keep existing databases working. Back up, restore, clone and mask both engines. Prove isolation between sites. The [VPS rehearsal](milestones/v0.4.2.md#vps-rehearsal-passed--27-december-2026) passed. |
| **[v0.4.3 · Two-factor login, private images and limits](milestones/v0.4.3.md)** · Released | Turn on two-factor login. Use private Docker images. Change the port, health path and limits of a site. | Ship two-factor login before the first stored credential, after its own security review. Recover from a lost phone. Reverse a bad setting. The [VPS rehearsal](milestones/v0.4.3.md#vps-rehearsal-passed--27-december-2026) passed. |
| **[v0.4.4 · Domains, routing and commands](milestones/v0.4.4.md)** · Released | Add aliases, change the main domain and import a certificate. Edit redirects, rewrites and headers. Add cron jobs. Run workers, migrations and deploy steps with your own commands. | Check ownership, name conflicts and recovery after a failed change. Prove that cron jobs never overlap and pause during a deployment, and that a failed command leaves the old version online. The [VPS rehearsal](milestones/v0.4.4.md#vps-rehearsal-passed--27-december-2026) passed. |
| **[v0.4.5 · Deploy PHP files](milestones/v0.4.5.md)** · Released | Send PHP files from GitHub or a ZIP, with or without `vendor`. Choose the PHP version and the writable folders. Review new commits and deploy them, or try them in staging first. | Pass a separate security review of unpacking and Composer. Deploy a Laravel project and a PHP project without Laravel. Upgrade and reverse PHP 8.4 to 8.5. Restore such a site on a new server. The [VPS rehearsal](milestones/v0.4.5.md#vps-rehearsal-passed--28-december-2026) passed. |
| **[v0.4.6 · Set up CI and PHP settings](milestones/v0.4.6.md)** · Released | Set up CI from the dashboard, for finished images and PHP files. Set PHP threads, execution time, upload size, directives and page optimization. | Prove that a CI key reaches only its own site. Reverse a bad setting. The [VPS rehearsal](milestones/v0.4.6.md#vps-rehearsal-passed--29-december-2026) passed. |
| **[v0.4.7 · Files, protection, logs and cache](milestones/v0.4.7.md)** · Released | Manage uploads and SFTP. Add basic authentication, IP and bot rules and Cloudflare-only access. Read and export every log source. Set cache policy and purge. Choose hourly or weekly backups. | Prove file and account isolation. Recover from a lockout. Pass the PHP finish line. The [VPS rehearsal](milestones/v0.4.7.md#vps-rehearsal-passed--29-december-2026) passed. |
| **[v0.4.8 · Corrections](milestones/v0.4.8.md)** · Released | Start an application whose pages need the database first. Correct a wrong health path. Open staging and restored copies from the dashboard. Read every page in dark mode. Edit files in the page with a code editor. | Repeat the closing test with two real applications on a local server. |

**Decisions carried into these releases**

- **MySQL moves from v1.x to v0.4.2.** Many Laravel applications use it and WordPress needs it.
- **GitHub moves from v1.x to v0.4.5,** for PHP files. Checking for new commits is an outgoing request, so the dashboard stays behind the SSH tunnel.
- **Two-factor login comes first in v0.4.3,** before Keelstead stores registry or GitHub credentials. From v0.4.7 it is a free choice: saved tokens work without it, with a warning (owner decision, 29 December 2026). Certificate import follows in v0.4.4. Team accounts stay in v0.8.
- **Domains and routing come before the PHP version.** On 27 December 2026 v0.4.4 and v0.4.5 traded places. Domains, routing and cron jobs need nothing from v0.4.3, so both can be built at the same time.
- **You build, Keelstead runs.** Decided on 27 December 2026. Anything that must be compiled is built in CI or on your computer: npm, Node.js and Go. PHP is the exception, because the files you write are the files that run. Keelstead accepts plain PHP files, installs the Composer packages without running their code, and runs both in a ready-made PHP image. The site cannot change these files. Each site keeps its own container and its own PHP version. The server has no PHP.
- **Laravel is a preset, not a requirement.** Any PHP project can set its own migration command and deploy commands. They run in the site's container, never on the server.
- **Path proxies are dropped.** A second service gets its own site and address.
- **Two releases are built side by side,** each on its own branch: v0.4.3 with v0.4.4 first. They are reviewed, rehearsed and released one at a time, in order. v0.4.3 ships without anything from v0.4.4, and v0.4.4 is tested in full against the released v0.4.3. The next pair is v0.4.5 with v0.4.6.
- **PHP-FPM comes after v0.4.** FrankenPHP is enough for the first complete PHP experience. PHP-FPM stays on the roadmap for projects that expect a traditional PHP host. Its release is decided later.
- **v0.4.5 is split.** On 27 December 2026 **Set up CI** and the PHP settings became v0.4.6, and files, protection, logs and cache became v0.4.7.
- **Private preview is part of v0.4.1.** Nobody should have to publish a site to see whether it works, or point a domain at the server first. Keelstead already starts each release privately. The new work is a safe way for the signed-in operator to open it.
- **v0.4.1 uses public Docker images,** as today. Private images need a stored credential, so they follow two-factor login in v0.4.3.
- **One change to a site at a time.** Several sites can have deployments in progress. The host still switches releases one after another, so the second may show that it is waiting.

**What Laravel needs in v0.4.1.** The preview promises more than the engine does today:

| Preview | Engine today | Work |
|---|---|---|
| Enter an image tag or a digest | Accepts a digest only | Look up the tag once, show and record its digest, then deploy that digest. A tag that moves later changes nothing. |
| The database connects automatically | Supplies `PGHOST`, `PGUSER` and similar names. Reserves `DATABASE_URL` without setting it. | Also supply `DATABASE_URL`, `DB_URL` and Laravel's `DB_*` names. The connection uses a local socket, so prove each form in a real Laravel application. Never replace a value the developer already set without saying so. |

**Smaller releases inside a milestone.** Keep the six milestones. Each part below can ship by itself, in this order. The milestone's plan decides which parts share a release and how they are numbered.

| Milestone | Parts |
|---|---|
| [v0.4.1](milestones/v0.4.1.md) · Released | Everyday actions · Add a Laravel site with its database · Private preview |
| [v0.4.2](milestones/v0.4.2.md) · Released | Variables, database names and users · MySQL · Connections from your computer |
| [v0.4.3](milestones/v0.4.3.md) · Released | Two-factor login · Private images · Port, health path and limits |
| [v0.4.4](milestones/v0.4.4.md) · Released | Domains and certificates · Routing · Cron jobs, workers and deploy commands |
| [v0.4.5](milestones/v0.4.5.md) · Released | PHP files, Composer and PHP version · GitHub |
| [v0.4.6](milestones/v0.4.6.md) · Released | Set up CI · PHP settings |
| [v0.4.7](milestones/v0.4.7.md) · Released | Files and SFTP · Protection · Logs, cache and backup schedules |

**Still open: when to ask for the password.** Everyday actions should use one form or one clear confirmation. The v0.4.1 plan lists every action that asks for the password or a typed domain today, with a proposal and reason for each. The owner decides them one by one. Remembering a password for 15 minutes is one option. It needs its own security review, because an unlocked, signed-in computer could make changes during that time. Until a decision is made, today's rule stays for that action.

**Start v0.4.1 with these fixes:** the [v0.3.14 follow-ups](#v0314-rehearsal-follow-ups), then Engine, PHP version, Build preset and Source in Runtime settings, which the live dashboard leaves out instead of showing disabled.

## v0.5 to v0.7 · The other types

| Release | Reused from PHP | Particular to the type |
|---|---|---|
| **[v0.5.1 · Node.js](milestones/v0.5.1.md)** · Released | Add site, databases, variables, domains, routing, cron jobs, workers, files, protection, logs, cache and **Set up CI** | Node.js versions and start command. The build happens in CI or on your computer. |
| **[v0.5.2 · Static](milestones/v0.5.2.md)** · Released | Add site, ZIP upload of the finished build, **Set up CI**, domains, routing, files, protection, logs and cache | Publish directory, index file and single-page fallback. No database, workers or restart. |
| **[v0.6.1 · Python](milestones/v0.6.1.md)** · Released | Everything in Node.js | New site type. ASGI and WSGI servers, dependencies and versions. |
| **[v0.6.2 · Go](milestones/v0.6.2-plan.md)** · Released with v0.6.1 | Everything in Node.js | A finished program or image from CI or your computer, with its start command. |
| **[v0.7.1 · WordPress](milestones/v0.7.1.md)** · Released | All of PHP, including MySQL | A preset of PHP. Setup with title, administrator and Multisite. Its own settings. `wp-cron` through cron jobs. Core, theme and plugin updates through staging. |
| **[v0.7.2 · Docker and reverse proxy](milestones/v0.7.2-plan.md)** · Released with v0.7.1 | All container features for Docker. Domains, routing, protection and logs for a proxy. | Edit the image for Docker. Edit the upstream, pinned address and health path for a proxy. |

## v0.8 to v1.x · Beyond one site

| Release | Work |
|---|---|
| **[v0.8.1 · Accounts and team](milestones/v0.8.1.md)** · Released | Create the first account with a setup code. Email sign-in, profiles, users with a role for chosen sites and team audit history. |
| **[v0.8.2 · Alerts and server](milestones/v0.8.2-plan.md)** · Released with v0.8.1 | Email and Slack alerts, service health and restarts, disk use and limits, firewall presets, panel access, backup destinations and seven-day charts. |
| **v0.9.1 · Updates** | Signed releases, Keelstead upgrades, automated rebuilds and affected-site reports. |
| **v0.9.2 · Docker Compose** | Multi-service deployments, service dependencies, storage and recovery rules. Publish the tested compatibility matrix. |

Keep the dashboard behind the SSH tunnel until two-factor login, an access review and the [live session expiry check](#public-release-checks) pass.

### After v0.9 · Ready for the public

**Owner decision, 1 January 2027.** Building comes first. After v0.9, in this order:

1. **Real applications.** The owner runs the first own application on the server. The [guide written for v0.4](ACCEPTANCE-v0.4.md) can serve as a checklist. Faults are corrected before the next step.
2. **User documentation.** The guides in this repository were written for building and testing. Write short pages for people who use Keelstead: installing, the first site, one page for each site type, databases, domains, staging, backups and restoring, the team, alerts, updating and solving problems. Every page is tried on a fresh server. Decide then where it is published.
3. **Landing page.** A first version exists in a repository of its own, paused at v0.4.6. Bring the version, the site types (Python and WordPress are missing), the pictures and the installation steps up to date, and link the documentation.
4. **Publish.** Complete the [public release checks](#public-release-checks), then put the website online at `keelstead.dev`.

Each step needs the owner's approval. Nothing is made public before.

## Where the earlier release numbers went

Documents and dashboard messages written before 24 December 2026 use the old numbers. Read them with this table. The plans of v0.4.1 and v0.4.2 also came before v0.4.4 and v0.4.5 traded places: there, v0.4.4 means the PHP version and v0.4.5 means domains and routing, and files, protection, logs and cache are v0.4.6 instead of v0.4.7. Dashboard messages that name a release are corrected in v0.4.1.

| Earlier number | Work | Now |
|---|---|---|
| v0.4 | Runtime catalog and versions | v0.4.5 |
| v0.4 | Two-factor login | v0.4.3 |
| v0.4 | Python | v0.6.1 |
| v0.4 | Accounts, roles, team audit | v0.8.1 |
| v0.4 | Alerts | v0.8.2 |
| v0.4.1 | Domains and SSL | v0.4.4 |
| v0.4.2 | Scheduled tasks | v0.4.4 |
| v0.4.3 | Routing rules, without path proxies | v0.4.4, static index and fallback in v0.5.2 |
| v0.4.4 | Site protection | v0.4.7 |
| v0.4.5 | Log sources and export, extra backup schedules | v0.4.7 |
| v0.4.5 | Server panel | v0.8.2 |
| v0.4.6 | Files and SFTP | v0.4.7 |
| v0.4.7 | Runtime settings | v0.4.3, PHP version in v0.4.5, PHP settings in v0.4.6 |
| v0.5 | PHP-FPM, engine, build presets | Later. PHP version in v0.4.5 |
| v0.5 | WordPress | v0.7.1 |
| v0.5 | Signed releases and upgrades | v0.9.1 |
| v0.6 | Docker Compose | v0.9.2 |
| v1.x | MySQL, database users | v0.4.2 |
| v1.x | GitHub | v0.4.5 |
| v1.x | Cache | v0.4.7 |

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
| [v0.3.14 · Root folder for every site type](milestones/v0.3.14.md) · Released and tagged | A root folder setting for all six types, saved with each release, as other hosting panels offer: the document root for PHP (`SERVER_ROOT`) and static sites, the working directory for Go, Node.js and Docker, and optional uploaded files for reverse proxies that Caddy serves before forwarding. Set it from the CLI and the dashboard's Domain settings, as a staging candidate. | The folder stays inside the release, exists and passes the health check before going live. Promote a change, roll it back to the previous folder and reject `..`, links and missing folders. The [VPS rehearsal](milestones/v0.3.14.md#vps-rehearsal-passed--23-december-2026) passed on rc.4. |
| [v0.3 closing acceptance](ACCEPTANCE-v0.3.md) · Passed on 24 December 2026 | After v0.3.14 and before v0.4 server work starts, use clean Ubuntu 24.04 machines on the operator's Mac for a clean installation, full-server restoration and final independent acceptance. Delete them afterwards. | [Accepted](ACCEPTANCE-v0.3.md#results). A clean installation and a full-server restore passed with the released v0.3.14. |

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

### v0.4.1 rehearsal follow-ups

Proposed for v0.4.2. See the [findings](milestones/v0.4.1.md#found-during-the-rehearsal).

- [ ] Show progress and the result where the action was started.
- [ ] Offer Laravel and WordPress only as presets of PHP, with MySQL and multisite there.
- [x] Remove **Register only** once the other site types are connected. Done in v0.7.1.
- [ ] Turn on the Laravel scheduler from the form in a browser lab.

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
| v0.4.1 | [Upgrade to inventory 29, a private Laravel site with its database, and Put online with a public certificate](milestones/v0.4.1.md#vps-rehearsal-passed--25-december-2026) | Interrupted setups and updates, and stopping the whole server |
| v0.4.2 | [Upgrade to inventory 30, variables, a second database and a read-only user, MySQL with a queue worker, and a staging copy](milestones/v0.4.2.md#vps-rehearsal-passed--27-december-2026) | Interrupted database changes, a cut-off MySQL installation, and stopping the whole server |
| v0.4.3 | [Upgrade to inventory 31, two-factor login, a private image from ghcr.io, another port and a rollback](milestones/v0.4.3.md#vps-rehearsal-passed--27-december-2026) | The return to v0.4.2, a lost phone, wrong ports, new limits, and stopping the whole server |
| v0.4.4 | [Upgrade to inventory 32, a second public name as the main one, a redirect, a saved command, a cron job, an update and a rollback](milestones/v0.4.4.md#vps-rehearsal-passed--27-december-2026) | The return to v0.4.3, an imported certificate, failing commands and jobs, workers with their own command, and stopping the whole server |
| v0.4.5 | [Upgrade to inventory 33, files from GitHub and from a ZIP, a package from Packagist, another PHP version, an update and a rollback](milestones/v0.4.5.md#vps-rehearsal-passed--28-december-2026) | The return to v0.4.4, hostile archives and packages, private repositories and packages, databases, staging, restores, and stopping Docker or the agent |
| v0.4.6 | [Upgrade to inventory 34, PHP settings and their rollback, a key made in the browser, a deployment by GitHub Actions, and a stopped key](milestones/v0.4.6.md#vps-rehearsal-passed--29-december-2026) | The return to v0.4.5, stolen keys, lost connections, commands and databases from CI, staging, a finished image from CI, restores, and stopping the agent |
| v0.4.7 | [Upgrade to inventory 35, a file changed in the dashboard, an SFTP account, a password for a site, only Cloudflare let in, an exported log, and an hourly backup](milestones/v0.4.7.md#vps-rehearsal-passed--29-december-2026) | The return to v0.4.6, a way out of the folder, large and damaged files, stolen keys, IP and bot rules, cache commands, deleting old backups, restores, and stopping the server or the agent |

Rules for every live rehearsal:

- Take and verify a backup before upgrading.
- Use synthetic sites only.
- Monitor and protect both hello sites; never change them.
- Get explicit approval at each gate.
- Rehearse the return to the previous release while preserving current data.
- Run no destructive failure injection on the shared VPS.

**Changed on 24 December 2026.** The [closing acceptance](ACCEPTANCE-v0.3.md) ran on local ARM64 virtual machines instead of one rented server. The [v0.3.7 recovery drill](PRIVATE-RESTORES-v0.3.7.md) already [passed](PRIVATE-RESTORES-v0.3.7.md#results) on 20 December 2026 on local AMD64 guests emulated on the operator's Mac. Another provider's image and network stay unproven. Repeat the installation part the next time a new server is needed. It does not hold up v0.4.

Two-factor login arrives in v0.4.3. Require it and review access controls before exposing management endpoints publicly. The private preview has its own security review in v0.4.1, and plain PHP files in v0.4.5.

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
- [ ] Test uninstall and explicit data retention before public beta. Keep platform upgrades in v0.9.1.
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
