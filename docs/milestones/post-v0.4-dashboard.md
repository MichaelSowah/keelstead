# Keelstead dashboard plan

**Updated 24 December 2026 for the [one type at a time](../ROADMAP.md#one-type-at-a-time) roadmap · First written 19 December 2026.** By v0.3.13, one operator should be able to take an eligible site from registration to a live release, test and promote changes, manage processes and settings, and verify a backup without opening a terminal. Record any remaining handoff in the release evidence.

This plan follows the reviewer's local click-through of `bin/dashboard-preview/Keelstead-Refined.html`, recorded in `bin/dashboard-preview/plan/dashboard-plan.md`. Both files are local. The tracked evidence is the [Interactions and Refined audit](v0.3.8-audit.md#inventory) at `a2b755c`, the [CLI reference](../CLI.md) and the [command list](../../cmd/keelstead/main.go) at `2e6ec68`. The [feature map](#feature-map-and-preview-labels) replaces the audit's planning labels for future work and preserves the historical record.

## Everyday hosting

**Owner decision.** Operators should be able to manage everyday hosting, configuration,
source approval and public exposure entirely in the dashboard. Validate inputs, show the
exact change and require explicit confirmation. The agent enforces server-side policy and
requires additional authorization for sensitive infrastructure changes. Keep the CLI for
automation and emergency recovery. Ordinary hosting should never require a terminal.
Keep sites serving independently of the dashboard. Track any temporary CLI fallback under
rule 1 as a gap in the everyday operator walkthrough.

## Rules for every release

1. **Review each action first.** Review the target, operator permission, inputs, disclosure, effects and recovery before implementation. **Owner decision.** Keep approved controls visible. Disable unconnected controls with **Not connected yet** and prevent all activation paths in the live console. Fix controls missed by their promised release. Document any temporary CLI fallback and ship independently accepted actions. Keep local simulation confined to the sample review build.
2. **Use a typed agent and management API contract.** CLI support establishes behavior only. Specify a bounded read or a named operation, its permission and its result. Review agent, API and schema changes explicitly. Never accept arbitrary commands, argument arrays or host file paths. **One reviewed exception:** worker, scheduler and scheduled-task commands for a site. Each is a versioned definition saved through the same preview, confirmation and audit, shown in full before saving, run only inside that site's active release container as its unprivileged user, with no host paths, mounts, extra privileges or network access beyond the site's own, and never on the host or as root. Secrets belong in environment settings, not in commands. No other command input exists. Keep the SSH tunnel until two-factor login, an access review and the [live expiry check](../ROADMAP.md#public-release-checks) pass. Permanent removal stays CLI only forever.
3. **Confirm once, clearly.** Match the number of steps in the design preview. Everyday actions use one form or one confirmation. An extra step needs an owner decision based on the steps before and after. Show the exact environment, revision, change, impact and recovery path. Bind confirmation to the reviewed inputs and recheck authority and state under the writer lock. Reject a stale plan. Require fresh confirmation for a different target or change.
4. **Reuse the [v0.3.9 queue design](v0.3.8-audit.md#planning-decisions).** Bind operator, generation, operation and request ID to the reviewed plan, job and outcome. An identical retry returns the original job after a lost reply or restart. Reject changed inputs. Preserve a redacted audit entry and operator-owned progress in Activity. Distinguish committed changes with failed follow-up checks from failures before commit. Keep secrets out of preview, replay records, responses and logs.
5. **Prove each release.** Test Chromium and Firefox, keyboard and phone layouts, expired and revoked access, cross-site denial, resource limits, duplicate submissions and disconnects before and after commit. Show real error states for each action: cooldown (429), low disk (507), stale revision (409), lost connection with a same-request retry, agent unavailable and expired session. Require independent acceptance, [package checks](../ROADMAP.md#milestone-release-checks) and a separately approved [VPS rehearsal](../REHEARSAL-TEMPLATE.md) per release. Exercise each accepted action on disposable targets, monitor unrelated sites and record recovery and rollback. The owner tests only the new part by hand, on one site of the current type.

## Part A — Everyday work with existing CLI operations

The [v0.3.8 and v0.3.9 contracts](v0.3.md#v038-read-only-dashboard) stand. The releases through v0.3.14 bring the relevant views and actions together. Each starts with rule 1. Command names below omit the `keelstead` prefix and arguments unless they clarify a limit.

| Release | Operator outcome | Server impact |
|---|---|---|
| **v0.3.8 · Reads** · Accepted | Start with job history. Add paged application logs capped by bytes, lines and time, 1h/6h/24h host charts in memory, status and backup age, Needs attention, promotion baselines and restore blockers. Finish search, single-host navigation, guide, local theme, grid/list and filters started in `2e6ec68`. Add a read-only retired-site list and recovery status. | Bounded agent and API reads, local presentation, no new writes. Retain shipped sign-in and site backup. |
| **v0.3.9 · Create and undo** · Accepted | Register PHP, Go, Docker, static, reverse proxy or Node.js. [Managed PostgreSQL creation moves to v0.3.13](v0.3.9-plan.md#scope-decisions). End at **registered, not yet deployed**. Roll back only to the eligible preceding distinct release. | Two typed actions share one queue migration. No inventory migration expected. |
| **v0.3.10 · Deploy and run** | Approve a source, deploy privately, activate, start, stop, restart and set memory. | Review each source type, traffic switch and lifecycle verb separately. Add scoped release history. |
| **v0.3.11 · Staging and promotion** | Prepare, refresh, check, promote and manually retire a private stage with initially empty uploads. | Prove compatibility with v0.3.10 before building staging writes. Preserve queue 6 and inventory 27. |
| **v0.3.12 · Processes and settings** | Manage worker groups, one application scheduler, environment values, write-only secrets and persistent uploads. | Review process definitions, counts, capacity, secret handling and configuration revisions separately. |
| **v0.3.13 · Data and backups** · Approved | Create a managed database, maintain daily timers, capture and verify backups, transfer off-site, preview retention, cancel waiting work and download the redacted audit export. | Separate site and host authority, scoped database and archive reads, timer operations and queue cancellation. Add opt-in private staging upload copies and automatic stage expiry. |
| **[v0.3.14 · Root folder for every site type](v0.3.14.md)** · rc.4 accepted in review | Choose the document root, working directory or optional proxy file folder in Domain settings. | Bind the validated folder to the release through staging, promotion and rollback. |

**CLI check for the accepted releases.** [Job history](../CLI.md#local-job-controls) uses `job list` and `job status`. [Site inspection](../CLI.md#operate-a-site) uses `site status` and `site logs`. `backup history` and `site migrations` supply evidence. None supplies a host chart history or general browser permission. The CLI tails container logs, so paging, redaction and caps need a separate reader. [Registration](../CLI.md#site-registration-and-preview) uses `site create`. Move `site authorize` to deploy because source permission is separate. [Rollback](../CLI.md#routing-and-rollback) uses `site rollback` with an expected revision. A second rollback can reintroduce the failing release.

### v0.3.10 Deploy and run

Follow the [four delivery steps](v0.3.10-plan.md#c--four-delivery-steps). Start with private
deployment, discard and activation from approved sources. Then review repository approval,
followed by origin approval and public exposure of a loopback service under separate contracts.
Finish with lifecycle actions and memory. Source approvals and public loopback switches require
fresh password verification by the agent. A previously approved source remains usable if an
approval action misses review.

- [Authorize and launch](../CLI.md#private-candidates) with `site authorize` and `site deploy`. Require a digest-pinned image in the approved repository for PHP, Go, Node.js or Docker. Recheck exact upstream approval and address pinning for a proxy. Explain that a dry run does not prove readiness. Show verified release identity and deployment history in the site and server views. Use `site discard` only for the selected private candidate. Show `ci history` for the site as a read-only list. Installing CI deploy keys needs new engine work and stays in v1.x.
- [Go live](../CLI.md#routing-and-rollback) with `site activate`. Confirm candidate ID, expected revision and local or public visibility. First activation expects revision zero and fixes visibility. Preserve live service on readiness failure. Reject a changed artifact, domain identity or revision.
- `site stop` drains and verifies HTTPS 503. `site start` reuses the stopped container. `site restart` launches a fresh instance at the active digest and advances the revision. These container actions are inapplicable to static and proxy sites. [Site memory](../CLI.md#persistent-uploads-and-memory) uses `site memory` for new containers. Show pending changes and confirm replacement separately.
- **Static exception.** [Static deployment](../CLI.md#static-and-proxy-candidates) uses `site deploy --dir` on the server. CI can build files, but the [restricted CI deploy key](../CI-CD.md#ssh-protocol-and-recovery) accepts images only. Bundle submission stays in the terminal until v0.5.2. The dashboard may activate an already verified candidate. The v0.4.7 uploads area does not authorize release uploads.

### v0.3.11 Staging and promotion

Start with the [plan and placement audit](v0.3.11-plan.md#feature-map-comparison).
Carry all five [v0.3.10 findings](v0.3.10.md#follow-ups-for-v0311) into acceptance.

1. **Fix live Runtime settings first.** Keep Edit visible and route Memory limit
   through the existing **Change memory** review and audit. Disable later fields
   with **Not connected yet**. Block all local effects from dimmed controls.
   Preserve the sample build. Connect **Save candidate**, **Candidate saved**
   and **Test in staging** only for verified, supported staging operations.
2. Keep operators on their current page and refresh affected data after site actions.
3. Keep progress, final results and any follow-up work inside confirmations.
4. Show mismatches on blur or attempted submit and clear them during editing.
5. Preserve historical `releases.image_id` values after failed launches and
   prove the verified per-job binding takes precedence.

Prove the return to v0.3.10 at the start of Step C, before building any staging write.
Test each operation during development and submit the complete milestone for one
independent review at the end. Follow the [early stop rules](v0.3.11-plan.md#delivery-and-review).
Never inherit production secrets or deployment grants.

- [Prepare a copy](../CLI.md#prepare-a-staging-copy) with `site clone`. Preparation records a baseline. Check it before allocation to a new `.test` name. Authorize the exact repository separately for staging and launch the recorded container digest. For static sites use the allocated snapshot. For proxies select a separately approved test upstream. Activate locally. For subsequent updates reuse private deployment.
- [Masked seed](../CLI.md#seed-staging-with-masked-postgresql-data) uses `site seed` **instead of** ordinary allocation. Select a reviewed host policy by ID. Both paths start with empty uploads. Retirement is manual. Keep private copying and automatic expiry visible and disabled with **Not connected yet** until [v0.3.13](#staging-data-and-retirement-policies).
- Check the exact tested stage revision, run bounded readiness checks, compare `site migrations` and show worker, scheduler and backup impact. [Promote](../CLI.md#promote-a-tested-release) with `site promote`, stage first, current baseline and tested revision. Require the CLI's fresh check and confirmation plus a typed production domain in the UI. Support unchanged-schema containers, static and approved proxies. Keep supplied migration commands in Part C.
- [Refresh](../CLI.md#refresh-a-preview) requires confirmed `site delete` retirement and a new baseline. Label it **Retire**, preserve history and data and never offer purge. Confirm production retirement separately under the same contract with staging dependencies checked first. Prove stale baselines, failed safety backups and interrupted switches cannot cause a second promotion.

### v0.3.12 Processes and settings

The [approved delivery plan](v0.3.12-plan.md) maps the live controls and
defines the Laravel and generic process options, password checks and
write-only submission. Promotion compares setting names unique to each
side and keeps production settings.
The [v0.3.11 follow-ups](v0.3.11.md#follow-ups-for-v0312) include promotion-first
slideovers, investigation of the TLS reset, optional public proxy checks and
an owner decision on retained data.

**First review** count changes independently of new process definitions. Review scheduler ownership, drain limits, secret entry and storage separately.

- [Production processes](../CLI.md#production-processes) use `site worker` to list, enable, scale or disable groups. Use 1–32 replicas and a 1–60 second drain timeout, subject to capacity. Disable removes a group. [Resume](../BACKUP-RECOVERY.md#resume-suspended-workers) applies to suspended groups after recovery and stays in Part C. An ordinary pause/resume pair requires new persisted state and separate review here.
- `site scheduler` controls one foreground application scheduler. Enabling it or a worker requires a command today. Introduce reviewed, versioned process definitions selected by ID under the rule 2 exception. If that contract fails, keep enablement local and allow independently approved scaling or disablement. Verify drain refusal, desired versus running counts and a single scheduler owner after switches.
- [Environment settings](../CLI.md#environment-settings-and-secrets) use `site env list`, `site env set` and `site env unset`. Show names, masked state and pending revision. Use write-only input for `site env set --secret`. Require reviewed protected submission and an opaque reference for replay. Never echo the value or store it in browser persistence. Keep batch file imports local. `site uploads --enable` enables persistent storage. Show when a fresh deployment or restart is required.

### v0.3.13 Data and backups

[Approved plan and control checklist](v0.3.13-plan.md#coverage-and-boundaries).
Start with the [session check on reload](v0.3.13-plan.md#a1-fix-the-sign-in-flash-first).
Show a neutral progress message until the session is known. A signed-in
reload must never mount the password form or reveal protected data early.
Preserve the requested page. If the check fails, stay locked and offer a retry.

**First review** database provisioning, site versus host authority, timer changes, transfer, verification, retention reads and cancellation independently.

- [Managed PostgreSQL](../CLI.md#database-commands) uses `database create`, `database list` and `database status`. Allow one database per eligible container site. Resume partial provisioning without duplication. Add scoped size and owner reporting where verified. Never reveal connection credentials. Confirm a deployment or rolling restart to apply pending settings.
- [Capture and verify](../CLI.md#backups) with `site backup`, `backup create`, `backup history` and `backup verify ID`. Recheck capacity, show scope, job progress and archive evidence. Distinguish encrypted-byte verification from a tested private restore. Offer `backup push` and off-site capture to a [configured destination](../BACKUP-RECOVERY.md#off-site-storage). Prove retries preserve verified objects.
- [Daily timers](../BACKUP-RECOVERY.md#scheduled-backups) use `backup schedule` and `backup unschedule`. One UTC timer per host or environment. Repeating updates the time. Removing the timer leaves running work and archives intact. Add a scoped timer inventory. The preview's hourly, weekly and per-timer retention options require new scheduling policy in v0.4.7.
- `backup prune --keep=N --check` previews local retention only. Limit the dashboard's `job cancel` action to authorized waiting work. Check the waiting state atomically with cancellation. Offer the single operator's redacted `audit export` as a download with the same redaction as the CLI. Team-scoped export follows in v0.8.1. The CLI can also request a safe stop for an eligible running standalone backup. Keep that separate from this button.

#### Staging data and retirement policies

These two capabilities moved from v0.3.11 Step F. Both require new engine work.
Retain empty uploads and manual retirement as defaults. Require fresh password
verification for data copying and automatic retirement enrollment. Keep each
option disabled with **Not connected yet** until its safeguards pass.

- **Private upload copying.** Require explicit data consent, a source stopped through
  Keelstead with managed writers drained and starts blocked, available capacity and reviewed file, byte and time limits. Refuse unsafe
  paths, links, special files, changing sources and shared writable mounts. Stage
  privately, verify the copy, publish once and clean interrupted copies safely.
  No reverse synchronization. Exercise concurrent production writes, low space,
  insufficient isolation and recovery. If consistency cannot be guaranteed, refuse.
- **Automatic expiry · Owner decision, 22 December 2026.** Offer 7, 14 or
  30 days alongside Manual. Confirm after allocation. Bind the UTC deadline,
  stage UUID, parent, baseline, server, inventory, operator generation and
  cancellation to durable signed evidence. The enrollment revision is for
  evidence only. Deploys, settings changes, restarts and promotion keep the
  deadline. At claim bind the current revision under the writer. Holds,
  paused dispatch, active work, changed identity or missing proof block
  retirement. Warn that disabling the dashboard, password reset or access
  revocation stops expiry. Enabling it again cannot revive the timer.
  Only the newest accepted change counts. A pending change blocks
  retirement. Warn that a failed or cancelled renewal also stops the
  previous timer. Require proven success, including for Manual. Show
  **Needs renewing** on Staging and in Needs attention. Require fresh
  password verification, a new enrollment and deadline. Show cancellation.
  Drain or cancel before downgrade. Prove [queue 6 recovery and exactly
  one retirement](v0.3.13-plan.md#f2-timed-retirement). Never purge.
  Stop for design review if a schema change is needed.

### v0.3.14 Root folder for every site type

[Milestone record](v0.3.14.md) and [control checklist](v0.3.14-plan.md#coverage-and-boundaries).
Use Domain settings to select a release-relative document root for PHP and static
sites, a working directory for Go, Node.js and Docker, or an optional folder for
files served before proxying. Verify confinement and existence, test the staging
candidate, promote the selected folder with its release and restore the previous
folder on rollback. The file browser follows in v0.4.7 and HTTP port edits in v0.4.3.

## Part B — New engine features and dashboard controls

**Owner decision, 24 December 2026.** Finish [one site type at a time](../ROADMAP.md#one-type-at-a-time), PHP first. The [design preview](../../web/review) sets the screens, options and number of steps. Release numbers express order. Each new capability needs engine support and its own review before the corresponding button ships. The [number table](../ROADMAP.md#where-the-earlier-release-numbers-went) translates earlier plans.

| Release | Capability | Acceptance boundary |
|---|---|---|
| **[v0.4.1 · Shorter everyday steps](v0.4.1.md)** · Released | One-page Add site for PHP and Laravel from a public Docker image, by tag or digest, with its PostgreSQL database connected under the names Laravel expects. **Only me for now**, **Open preview** and **Put online**. Deploy, restart, stop, roll back, workers, scheduler, backup time and memory in one form or one confirmation. Progress, results, recent activity and **Visit site**. Restore Engine, PHP version, Build preset and Source as visible, disabled fields. | One request may register, approve, deploy and activate. Record each stage as it does today, stop at the first failure and leave a state the operator can continue from. Keep plan binding, health checks, replay protection and audit. Decide the [password rule](../ROADMAP.md#v04--php-end-to-end) for each action first. Resolve a tag to one digest and deploy only that digest. **Separate security review for the private preview:** only the signed-in operator can open it, through the SSH tunnel, with no public route or DNS record. Serve it apart from the dashboard so the application cannot read the dashboard session or call its API. End access on sign-out. |
| **v0.4.2 · Databases and variables** | PostgreSQL and MySQL with the database, owner and user names the operator types. Several databases per site. Read only, Read and write and Migration users. Connection details and password change. Connection variables for MySQL and for each extra database, extending the names set in v0.4.1. **Save and restart**, **Save for later** and **Restart now**. Show ordinary values and hide secrets. | Names are shared by the whole database server: refuse a taken name clearly. Existing databases keep their names unless the operator renames them. Show a password once. Reach a database from a workstation through SSH only. Permanent removal stays in the terminal. |
| **v0.4.3 · Two-factor login** | Enroll, sign in and recover the single operator. Ships before any stored GitHub or registry credential. | Test lockout recovery from the root terminal, replay and revocation. Keep the SSH tunnel until the separate access review passes. |
| **v0.4.3 · Private images and limits** | A stored registry credential for private Docker images. HTTP port, health path and limits of an existing site. | Never show, print or log a credential. Refuse to save one without two-factor login. A rollback returns the port and health path of that version. Memory and grace period stay as they are now. |
| **v0.4.4 · Domains and SSL** | Aliases, primary-domain changes, certificate status and expiry. **Import a certificate** (private key, certificate, chain) and return to automatic HTTPS at any time. | Verify ownership, conflicts and recovery. Caddy handles automatic renewal. Adding or removing a hostname reloads Caddy for every site: warn before confirming. Certificate import has its own security and recovery review and ships after two-factor login: write-only key, never shown again (show domains, issuer, expiry and fingerprint only); check key, certificate, domains and chain before install; store root-owned for Caddy only; include in encrypted backups; keep out of logs, audit entries and replay records; warn before expiry because imported certificates do not renew. |
| **v0.4.4 · Routing rules** | Typed redirects, rewrites, headers, HTTPS preferences, limits, logging, draft review and history. Read-only generated Caddyfile. No path proxies: a second service gets its own site. | Validate target scope, revision and rollback. Redact other sites and private paths, including copied text. No raw directives. |
| **v0.4.4 · Cron jobs and worker commands** | Per-site tasks: add, edit, pause, remove and Run now. UTC templates (every minute to monthly) or five cron fields. Templates for Laravel and plain scripts. Last run, exit code and duration; output in site logs. Workers with the operator's own command. | **New scheduling engine** with its own review under the rule 2 command exception. Run inside the site's active release container as the site user, never on the host or as root. Skip and record a run while the previous one continues. Per-task timeout. Pause during deploy, promote and rollback, then resume on the new release. Start disabled in staging copies. Warn when the application scheduler is also enabled. Container sites only. Commands are stored in plain text, so secrets belong in environment settings. |
| **v0.4.4 · Migration and deploy commands** | One migration command and a list of deploy commands for each site. Laravel fills in its own as a preset. | Shares the review of own commands. They run in the new version's container, never on the server. A failed command leaves the old version online. |
| **v0.4.5 · Deploy PHP files** | GitHub repository and branch, or a ZIP. New commits, and **Try in staging**. Composer packages if `vendor` is not sent. PHP version and writable folders, on ready-made images. | **Separate security review.** Bound and confine archives. Install packages without running their code, with no access to other sites, secrets, the database server or the Docker socket. Never print a credential. Record the commit and the resulting digest, then deploy that digest. Poll for commits, with no public endpoint. A site running a finished image shows its PHP version read-only, because the image fixes it. |
| **v0.4.6 · Set up CI** | One page for each site, for finished images and PHP files: a ready workflow file, a key that deploys only that site, and the values for GitHub. PHP files from CI. | The key opens no terminal and reaches no other site. Never print it twice. Say whether the saved commands run. |
| **v0.4.6 · PHP settings** | Threads, execution and input time, input vars, upload and POST size, directives and page optimization, for the ready-made images. | Save each change as a version, so a rollback returns it. Allow-list every directive. |
| **v0.4.7 · Files and SFTP** | Browse uploads and read-only releases. Create, upload, download, edit, rename, move, copy, archive, extract, change permissions, trash and restore within uploads. Public-key SFTP accounts. | Verify confinement, size limits, ownership and revocation. Release files remain immutable. Directory selection grants no editing or shell access. |
| **v0.4.7 · Site protection** | Site basic authentication, IP allow/deny, bot filtering and Cloudflare-only access. | Review trusted proxies, secret handling and lockout recovery. Test that protection stays site-scoped. |
| **v0.4.7 · Logs, cache and backup schedules** | Access, Caddy, worker and error logs with export. The cache engines in the preview, cache policy and purge. Hourly and weekly backups and retention per schedule. | Scope and redact each log source. Keep separate cache namespaces for production and staging. Never prune the last verified backup. |
| **v0.5.1 · Node.js** | Versions and start command, for builds made in CI or on your computer. | Pass the [finish line](../ROADMAP.md#when-a-type-is-finished) on a server-rendered application and an API. |
| **v0.5.2 · Static** | Publish directory from a build or ZIP, index file and single-page fallback. | Verify the bundle before switching. Replaces the terminal-only bundle submission. |
| **v0.6.1 · Python** and **v0.6.2 · Go** | New Python type for ASGI and WSGI. Go takes finished programs and images. | Qualify each supported version. Pass the finish line. |
| **v0.7.1 · WordPress** | New type with title, administrator, email and Multisite. Settings, `wp-cron` and updates through staging. | Review the installer. Never echo the administrator credential. |
| **v0.7.2 · Docker and reverse proxy** | Remaining settings particular to each type. | Pass the finish line. |
| **v0.8.1 · Accounts and team** | Sign in by email and password. A **Create account** page for the first administrator (name, email, password) opens only with a one-time setup code printed in the root terminal (30 minutes, single use); `operator create` also asks for name and email. Then invite users and assign site managers and viewers. Account profiles, time zones, team audit and team-scoped export. | **Engine change:** today `operator create` must precede `api enable`; the API must start with no operator and expose only the setup endpoint until the code is used. No code, no account, so no first-visitor race. Require two-factor login and the access review before users and roles. Test recovery, revocation and cross-site isolation. Preserve the single-operator model until these pass. |
| **v0.8.2 · Alerts and server** | Email alerts first, then Slack. Service health, restart of Keelstead-owned services only, host facts and region, disk attribution, quotas, typed firewall presets, panel access, backup destinations and seven-day charts. | Review each authority separately. Test failed-backup delivery. Enforce session policy server-side. Require a retention, cost and schema decision before extending 24-hour charts. Leave core services and the management listener under host control. |
| **v0.9.1 · Updates** | Version and upgrade plan, signed releases, automated rebuilds and affected-site reports. | Rehearse interrupted upgrades. Platform upgrades remain local. |
| **v0.9.2 · Docker Compose** | Multi-service sites, dependencies, storage and recovery. | Verify coordinated deployment, rollback and restore against the compatibility matrix. |
| **v1.0 · Stable public release** | Independent single-server installs, supported upgrades, diagnostics and migration by restore. | Retain the [public release checks](../ROADMAP.md#public-release-checks), including a second operator using the guides. |
| **v1.x · Fleet and integrations** | Multiple servers, transfers, provider snapshots, Cloudflare DNS, CI grants and external database servers. | Review tenant and host selection, credential delegation, provider failure and recovery per integration. |

### Engine changes before Part B controls

| Release | Change the engine needs first |
|---|---|
| v0.4.1 | Join the existing register, approve, deploy and activate operations into one resumable request. Look up an image tag and record its digest. Supply `DATABASE_URL`, `DB_URL` and Laravel's `DB_*` names beside the `PG*` names. Add an operator-only route to a private release. Change password prompts only where approved. |
| v0.4.2 | Store real database and role names. Allow several databases per site. Install and manage MySQL, and carry it through backup, restore, staging copies and masking. |
| v0.4.3 | Two-factor enrollment and recovery, then encrypted registry credentials. Port and health path that belong to a version, limits that belong to the site. |
| v0.4.4 | Store multiple hostnames per site, change the primary, and install, renew-warn and remove imported certificates. A typed per-site rule model with drafts, history and rollback, generated into Caddy; a redacted generated-configuration read. Own migration and deploy commands. A per-site task timer that runs in the active release container, with overlap skipping, timeouts, run history and deploy pauses. |
| v0.4.5 | Bounded intake of PHP files from GitHub and ZIP, a package step that runs no project code, ready-made PHP images for each supported version, writable folders, and backup and clean-up of versions made on the server. |
| v0.4.6 | Files from CI through the restricted key, a generated workflow, and typed PHP settings stored with each version. |
| v0.4.7 | A file service confined to each site's uploads, with size limits, trash and permissions; read-only release browsing; SFTP accounts locked to uploads with public keys and revocation. Site-scoped basic authentication with write-only passwords, IP and bot rules, a trusted-proxy setting for Cloudflare-only access and a lockout recovery path. Scoped log readers, cache engines and purge, extra timer frequencies. |
| v0.8.1 | Start the API with no operator, open only a one-time setup endpoint, add name and email to the operator record and sign in by email. |
| v0.8.2 | Health reads and restart for Keelstead-owned services only, disk attribution, quotas, a typed firewall-preset backend, a seven-day metrics store with a retention budget, email and Slack delivery and off-site destination records with write-only credentials. |
| v1.x | Install and revoke CI deploy keys. Today `ci key` only prints an `authorized_keys` entry. |

## Part C — Terminal by design

Show scoped status and recovery guidance only. Do not expose local inputs, key material or an execution shortcut.

| Task | Why it stays local |
|---|---|
| [`install` and `init`](../CLI.md#host-setup) | Establish the host and recovery material before the dashboard exists. |
| Keelstead upgrades, `site worker --upgrade`, `inventory upgrade` and [`inventory recover`](../CLI.md#recover-an-interrupted-sqlite-write) | Stop and repair the services and state that the dashboard depends on. Platform upgrade is a procedure, not a current CLI verb. |
| [`api enable` and `api disable`](../CLI.md#management-probe) | Retain a way to control the listener when the panel is unavailable. |
| `recovery export`, `recovery confirm` and `recovery verify` | Keep key custody, private snapshots and verification outside browser sessions. The dashboard shows confirmation state only (v0.3.8). |
| `operator create`, `operator reset` and `operator revoke` | Bootstrap and lockout recovery must work without a session. The v0.8.1 Create account page needs a setup code from the root terminal, so lockout recovery never depends on a session. |
| `site retired`, [`site purge`](../CLI.md#permanently-remove-a-retired-environment) and `audit export --purge` | All permanent removal steps, including eligibility, preview, status, confirmation, resume and abandonment, stay CLI only forever. The v0.3.8 retired-site list shows names, types, revisions and retirement times only. |
| [`backup restore`](../CLI.md#private-host-restore) for whole hosts and private sites, [`backup cutover`](../CLI.md#restore-one-site-and-return-it-to-service), post-restore process resume | Require independent verification of the isolated destination, traffic and suspended work. |
| `site run`, command-bearing migrations, forced worker removal, `site reconcile` and migration repair | An operator must inspect execution history and uncertain effects before intervening. |
| `agent pause`, `agent resume`, `job ack` and incident recovery | Dispatch can restart immediately and affect other sites. |
| Static bundle submission until v0.5.2, proxy file submission, masking files, environment imports and actual backup pruning | Keep host paths, protected files, large transfers and irreversible archive deletion outside the panel. |
| Host reboot and core service administration | Use the host or provider administrator channel. Reboot is not a Keelstead command. |

## Won't build

- Raw Caddyfile editing, custom directives and insertion of arbitrary snippets. Use the typed rule editor.
- A web terminal, shell accounts from the file manager, generic execution or free-form command fields that run on the host. Worker and scheduled-task commands run only inside the site's own container.
- Design toggles, release badges in production, simulated outcomes or direct rollback to an arbitrary historical release.
- Browser start, stop or restart of Caddy, PostgreSQL or Docker. Only separately reviewed Keelstead-owned restarts belong in v0.8.2.

## Feature map and preview labels

Use the tables below as the label change list for `bin/dashboard-preview/Keelstead-Refined.html` after acceptance. Update `bin/dashboard-preview/refined/src` first. Leave the historical Interactions and Routing previews alone.

| Label location | Change on the next approved preview build |
|---|---|
| `app.js` release defaults, section definitions and action overrides | Replace the catch-all fallback with the named placements below. Separate panel navigation from the permissions of child actions. Keep shipped v0.3.5 B and C badges on existing flows and CLI-only badges on v0.3.7 removal. |
| `App.vue` top bar, account, guide, search, Sites, type cards and dialogs | Change Add site and Roll back from v0.3.8 to v0.3.9. Split the six registration types from their deploy inputs. Mark MySQL v0.4.2, PHP-FPM as later than v0.4, Python v0.6.1 and WordPress setup v0.7.1. |
| `App.vue` site and server tabs, `workspace.js` quick actions | Keep baseline, logs, Jobs and attention in v0.3.8. Move release history and Deploy to v0.3.10, stage writes to v0.3.11, single-operator process controls to v0.3.12 and data operations to v0.3.13. Use the same action label on cards, rows and search results. |
| Server controls and charts | Split 7d from the short ranges, team permissions from operator controls, runtime Install from the catalog, and core service stops from approved restarts. Split existing site backup from new host backup and Verify. |
| Site tabs Workers & Cron, Domains & SSL and Settings | Mark root folders v0.3.14, port, health path and grace period v0.4.3, PHP version v0.4.5, PHP settings v0.4.6, engine selection later than v0.4, Cron jobs and certificate import v0.4.4. |
| `Routing.vue`, file controls and `AuthPage.vue` | Distinguish typed rules, read-only generated output and excluded editor controls. Mark uploads-only writes and SFTP v0.4.7. Label the Create account page v0.8.1 (setup code) and email sign-in v0.8.1. Keep the mock sign-in separate from the installed password-only form. |

The tables reproduce each feature name from the [audit](v0.3.8-audit.md#inventory) once under its source section. Of the 364 rows, 341 have a release, 11 belong to Part C and 12 are marked Won't build. Bundle directory left Part C on 24 December 2026. The Refined Create account page postdates the audit and is placed in v0.8.1 above. The [24 December additions](#additions-from-the-24-december-preview) are listed separately. **Both** means both prototype modes. **Full** means Full design. Notes split mixed controls, including mock choices that will never ship. Existing v0.3.5 functions shown under v0.3.8 are regression coverage. A shortcut cannot grant more authority than its destination.

### Navigation, authentication and preview controls

[Audit section](v0.3.8-audit.md#navigation-authentication-and-preview-controls)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Both · Keelstead logo, Sites, site back link | v0.3.8 |  |
| Both · Site tab strip and browser Back/Forward | v0.3.8 |  |
| Full · Server, Back to sites | v0.3.8 |  |
| Full · Section chevron, summary and count | v0.3.8 |  |
| Both · Account avatar and expiry | v0.3.8 |  |
| Both · Account name and initials | v0.8.1 | Verified profile only. |
| Both · Light mode / Dark mode | v0.3.8 |  |
| Full · Account settings, Save changes | v0.8.1 |  |
| Both · Password, Sign in | v0.3.8 | Keep shipped operator login. Email sign-in and the setup-code Create account page follow in v0.8.1. |
| Both · Sign out | v0.3.8 |  |
| Both · Close, ×, Escape, outside click, Done, Cancel | v0.3.8 |  |
| Full · Inline Edit, Save changes, Cancel | v0.3.8 | Local form behavior. Each save inherits its action. |
| Full · Remove confirmation | v0.3.8 | Confirmation pattern only. No purge. |
| Full · Typed domain confirmation | v0.3.9 | Reuse for promotion in v0.3.11. |
| Both · Design preview, Full design, v0.3.5 | Won't build |  |
| Full · Release labels | Won't build |  |
| v0.3.5 · Preview scenario, Normal | Won't build |  |
| v0.3.5 · Sign in / Session expired | Won't build |  |
| v0.3.5 · 429 Cooldown / 507 Low disk space / 409 Stale revision | Won't build |  |
| v0.3.5 · Connection lost / Agent down | Won't build |  |
| Both · Expired session prompt | v0.3.8 |  |
| Both · Status notices and field errors | v0.3.8 |  |

### Sites and Add site (Add Application)

[Audit section](v0.3.8-audit.md#sites-and-add-site-add-application)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Both · Sites list, type mark, revision and empty state | v0.3.8 |  |
| Both · Sites count | v0.3.8 |  |
| Both · Pagination (installed only) | v0.3.8 |  |
| Both · Domain row / chevron | v0.3.8 |  |
| Full · Status and Last backup columns, time tooltip | v0.3.8 |  |
| Full · PHP version beside type | v0.3.10 | Verified image metadata only. |
| Full · Add site, type cards, Back | v0.3.9 |  |
| Domain field | v0.3.9 |  |
| Generated site user and Automatic HTTPS hints | v0.3.9 | Explain later activation. No automatic shell user. |
| PHP | v0.3.9 |  |
| Go | v0.3.9 |  |
| Docker | v0.3.9 |  |
| Static, Single-page app fallback | v0.3.9 |  |
| Reverse proxy, Health path | v0.3.9 |  |
| Node.js | v0.3.9 |  |
| Container port, Health path | v0.3.9 |  |
| Create a private PostgreSQL database | v0.3.13 | Separate action for an eligible registered site. |
| Capacity and confirmation (gap) | v0.3.9 | Estimate first-deployment needs. Enforce capacity at deployment. |
| Create site | v0.3.9 |  |
| Release image | v0.3.10 |  |
| Bundle directory | v0.5.2 | Publish directory from a build or ZIP. No host path input. |
| Approved upstream | v0.3.10 | Approve separately from registration. |
| Version menus in creation, deploy and staging | v0.4.5 | Qualified runtimes only. Each later type adds its own versions. |
| PHP / WordPress Engine dropdown | Later | FrankenPHP only in v0.4. Show it as text, without a choice. PHP-FPM comes after v0.4. |
| PHP Build preset | v0.4.5 | A preset fills in folders and commands. Nothing is built with npm. |
| Python card | v0.6.1 |  |
| WordPress card, Site title, administrator, email, Multisite | v0.7.1 | New preset and installer review. No credential echo. |
| Create a private MySQL database | v0.4.2 |  |

### Site overview, staging and deployments

[Audit section](v0.3.8-audit.md#site-overview-staging-and-deployments)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Both · Site header, Overview, Site details | v0.3.8 |  |
| Both · Scheduler, Worker groups | v0.3.8 |  |
| Both · Last backup and timestamp | v0.3.8 |  |
| Attention badge | v0.3.8 |  |
| Staging card, Review staging, Clone to staging shortcut | v0.3.8 | Comparison only. Clone action in v0.3.11. |
| Staging tab, Release comparison, Cloned from | v0.3.8 |  |
| Production changed, Schema, migration warning | v0.3.8 | Read baseline. No execution. |
| Ready to promote, Checks required, testing | v0.3.11 |  |
| Database, Uploads, Outbound traffic and Expiry facts | v0.3.11 | Show actual isolation, fresh empty uploads where enabled and Manual expiry. |
| Clone to staging, Staging domain, Create private copy | v0.3.11 |  |
| Database dropdown, Masked copy / Empty database | v0.3.11 | Approved mask policy or empty database. |
| Uploads dropdown, Private copy / Empty directory | v0.3.13 | Empty directory in v0.3.11. Private copy stays visible and disabled with **Not connected yet** until v0.3.13. |
| Expiry dropdown | v0.3.13 | Manual in v0.3.11. Timed options stay visible and disabled with **Not connected yet** until v0.3.13. Never purge. |
| Separate upstream | v0.3.11 |  |
| Refresh copy, Replace private copy | v0.3.11 | Separate retirement and fresh allocation. |
| Remove staging, trash icon, Remove private copy | v0.3.11 |  |
| Edit release, Release label, Update staging | v0.3.11 |  |
| Migration dropdown | v0.3.11 | Use verified migration evidence. Command input stays in Part C. |
| Outbound traffic dropdown | v0.3.11 | Show enforced isolation. Changes require a reviewed policy. |
| Run checks | v0.3.11 | Bounded probes only. |
| Review promotion | v0.3.11 |  |
| Promote release | v0.3.11 |  |
| Deployments tab, Release history, server Deployments | v0.3.10 |  |
| Details | v0.3.10 |  |
| Overview Deploy, Deploy release, live-row Deploy | v0.3.10 |  |
| Health check dropdown, Pass / Simulate failure | Won't build |  |
| Roll back, current and target review | v0.3.9 |  |
| Roll back confirmation | v0.3.9 |  |
| Roll back on arbitrary older rows | Won't build |  |
| Build settings, Release source, Edit | v0.3.10 | Source selection. GitHub in v0.4.5. Grants in v1.x. |
| Migrations | v0.3.11 |  |
| Reconcile | Part C |  |

### Site Domains & SSL, Routing and Logs

[Audit section](v0.3.8-audit.md#site-domains--ssl-routing-and-logs)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Domains & SSL tab, Domains | v0.4.4 |  |
| Certificate link, Certificates | v0.4.4 |  |
| Add domain, alias Edit, Automatic / Manual | v0.4.4 | Typed aliases. Manual means an imported certificate. |
| Remove domain | v0.4.4 |  |
| Renew | v0.4.4 | Automatic renewal status. No forced renewal button. |
| Install certificate, Domain / All domains, Automatic / Manual, Simulate install | v0.4.4 | Automatic HTTPS or an imported certificate with a write-only key. Simulation excluded. |
| Routing tab, Active / Draft, Site rules, managed target | v0.4.4 |  |
| View Caddyfile, Close | v0.4.4 | Sanitized, read-only view. |
| Add rule / Edit, Rule type, Save draft | v0.4.4 |  |
| Redirect, Source path, Destination path, HTTP status | v0.4.4 |  |
| Rewrite, Source path, Destination path | v0.4.4 |  |
| Reverse proxy, Source path, Approved service | — | Dropped on 27 December 2026. Remove from the preview. |
| Response header, Header, Value | v0.4.4 |  |
| Remove rule, Discard draft | v0.4.4 |  |
| Traffic settings, Compression, Maximum request body | v0.4.4 |  |
| Advanced directives disclosure and editor | Won't build |  |
| Review changes, Keep editing | v0.4.4 |  |
| Apply changes | v0.4.4 |  |
| Simulate reload failure and recovery | Won't build |  |
| Configuration history, View | v0.4.4 |  |
| Revert, Replace draft, Load version | v0.4.4 |  |
| Logs tab, Application | v0.3.8 |  |
| Search logs, no matches | v0.3.8 |  |
| Source dropdown, All / Application | v0.3.8 | Application sources only. |
| Access / Caddy / Worker | v0.4.7 | Only independently scoped and redacted streams. |
| Today / Yesterday, line count | v0.3.8 |  |
| Page continuation (gap) | v0.3.8 |  |
| Export logs | v0.4.7 |  |

### Site Database, Workers & Cron

[Audit section](v0.3.8-audit.md#site-database-workers--cron)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Database tab, Databases | v0.3.13 |  |
| Connect | v0.3.13 | Private connection facts without credentials. |
| Back up | v0.3.13 | Reuses the site backup confirmation. |
| New database, Database, Engine, Owner | v0.3.13 | One PostgreSQL database. More databases, MySQL and users in v0.4.2. |
| Database users, Inspect | v0.4.2 |  |
| Add user, Role, Database, Permission | v0.4.2 |  |
| Remove role | v0.4.2 |  |
| Workers & Cron tab, Worker groups, missing-worker warning | v0.3.12 | Operator view first. Team scope in v0.8.1. |
| Command and Drain limit | v0.3.12 | Definition ID and drain time only. No editable command. |
| New group | v0.3.12 | Explicit definition, 1–32 replicas, 1–60 seconds. Optional priority list for Laravel workers only. |
| Scale, Save changes | v0.3.12 | Scale only. Changes to definitions require disable and re-enable. |
| Disable, Remove worker group | v0.3.12 | Disable removes the group. |
| Force | Part C |  |
| Reconcile workers | Part C | Reconciliation is host-wide. |
| Scheduler | v0.3.12 | Operator first. Team scope in v0.8.1. |
| Enable / Disable scheduler | v0.3.12 | Enable with a reviewed definition only. |
| Cron jobs, Task, Schedule, Command, Status | v0.4.4 | Last run, exit code and duration. Output in site logs. |
| Add task / Edit, Schedule, Cron expression | v0.4.4 | UTC templates or five cron fields. |
| Free-form Command, Enabled / Disabled, submit | v0.4.4 | Runs only inside the site's active release container as the site user. |
| Remove task | v0.4.4 |  |

### Site Files & SSH

[Audit section](v0.3.8-audit.md#site-files--ssh)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Files & SSH, Files, Folders toggle, Locations, Site folders | v0.4.7 | Releases read-only. Writes confined to uploads. |
| Folder caret, tree entry, breadcrumbs, Open folder | v0.4.7 |  |
| Starred, Trash | v0.4.7 |  |
| Search files, clear search, item count | v0.4.7 |  |
| Name, Size, Modified headings | v0.4.7 |  |
| Select item, Select all, Clear, selection toolbar | v0.4.7 |  |
| New folder / New file, Name, Create | v0.4.7 |  |
| Upload, sample checkboxes, Upload count | v0.4.7 |  |
| Row Actions menu / context menu | v0.4.7 |  |
| Open, filename, text/image preview | v0.4.7 |  |
| Star / Unstar | v0.4.7 |  |
| Download from menu or preview | v0.4.7 |  |
| Edit / Edit file, Save file | v0.4.7 | Uploads only. |
| Load previous version | v0.4.7 |  |
| Keep editing / Discard | v0.4.7 |  |
| Rename, Save name, Cancel rename | v0.4.7 |  |
| Copy, Copy to folder, Destination, Copy here | v0.4.7 |  |
| Move, Move to folder, Destination, Move here | v0.4.7 |  |
| Compress, Archive name | v0.4.7 | Bound archive size and resource use. |
| Open archive, Extract | v0.4.7 | Confine extraction to uploads. |
| Permissions, Mode, Apply permissions | v0.4.7 |  |
| Trash / Move to trash | v0.4.7 |  |
| Restore | v0.4.7 |  |
| SSH & SFTP panel | v0.4.7 | SFTP only. No interactive shell. |
| Add account / Edit | v0.4.7 | Public keys only. |
| Remove account | v0.4.7 | Revoke access without deleting site data. |

### Backups and recovery across site and server

[Audit section](v0.3.8-audit.md#backups-and-recovery-across-site-and-server)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Both · Backups tab, Last backup | v0.3.8 |  |
| Both · Back up, review, Cancel | v0.3.8 |  |
| Both · Start backup | v0.3.8 |  |
| Both · Backup in progress, progress track, Check again | v0.3.8 |  |
| Both · Capture succeeded, Return to overview | v0.3.8 |  |
| Cooldown countdown | v0.3.8 |  |
| 507 Insufficient disk space | v0.3.8 |  |
| Check disk again | v0.3.13 |  |
| Live revision changed, Review new revision | v0.3.8 |  |
| Connection lost, Reconnect | v0.3.8 |  |
| Connection restored, Retry same request | v0.3.8 |  |
| Agent unavailable, Check connection | v0.3.8 |  |
| Recovery points / Server recovery points | v0.3.13 |  |
| Details | v0.3.13 |  |
| Verify on recovery points and Restore rows | v0.3.13 | Verify encrypted evidence. Restore execution stays in Part C. |
| Schedules | v0.3.13 |  |
| New schedule / Edit, Scope, Frequency, Time | v0.3.13 | Daily UTC first. Other frequencies in v0.4.7. |
| Retention, Destination, Status | v0.3.13 | Local or configured off-site. Retention preview only. Policy changes in v0.4.7. |
| Remove schedule | v0.3.13 | Disable the timer. Keep archives. |
| Site and server Restore sections, archive list | v0.3.13 | Catalog only. Restore blockers in v0.3.8. |
| Restore status and blockers (gap) | v0.3.8 |  |
| Cutover status (gap) | v0.3.8 |  |
| Process resume status (gap) | v0.3.8 |  |
| Review restore, Restore a private copy / Whole-server recovery | Part C |  |
| Cutover and resume referenced in the handoff | Part C |  |
| Back up server, Start server backup | v0.3.13 |  |
| Server backup progress, Close, View jobs | v0.3.13 |  |

### Site Settings

[Audit section](v0.3.8-audit.md#site-settings)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Settings tab, Runtime, Runtime settings | v0.3.10 | Inspect live settings. Field edits follow their own release. |
| Runtime Edit, PHP version and Build preset | v0.4.5 | The Engine choice comes after v0.4. Runtime Edit began with Memory limit in v0.3.10. Restore the missing fields as visible and disabled in v0.4.1. |
| Document root | v0.3.14 | Set it in Domain settings. Runtime shows the active folder read-only. |
| Memory limit | v0.3.10 | Runtime Edit must reuse Change memory. Missed on this page, first fix in v0.3.11. |
| PHP threads, Max execution time, Max input time, Max input vars, Upload limit, POST limit | v0.4.6 |  |
| PHP directives, Page optimization Enabled / Disabled | v0.4.6 | Allowlisted settings only. |
| Grace period | v0.4.3 |  |
| HTTP port, Health path, Source | v0.4.3 | Registration fields in v0.3.9, source selection in v0.3.10, later edits here. |
| Static Index file, SPA fallback | v0.5.2 | SPA choice at registration. Later index and fallback policy here. |
| Proxy Upstream, Pinned address, Health path | v0.3.10 | Approved upstream only. Remaining proxy edits in v0.7.2. |
| Save candidate, Candidate saved, Test in staging | v0.3.11 | Test only settings supported by the engine at that release. |
| WordPress section, Edit, Save changes | v0.7.1 |  |
| Stop site / Start site, confirm | v0.3.10 |  |
| Retire site, Retire application | v0.3.11 | Retirement only. No permanent removal. |
| Environment panel | v0.3.12 |  |
| Add variable / Edit, Name, Value, Type | v0.3.12 | Write-only secrets after separate review. |
| Remove variable | v0.3.12 | Confirm the environment and name. Apply on restart or deployment. |
| Runtime settings › Uploads, Enable persistent uploads | v0.3.12 | Enable once per environment. Show configured and observed mount state separately. No copying or deletion. |
| Cache, Cache policy, Edit | v0.4.7 |  |
| Purge cache, Scope and Target | v0.4.7 | Cache invalidation only. |
| Security, Traffic restrictions, Edit | v0.4.7 |  |
| IP and bot rules | v0.4.7 |  |
| Add rule / Edit, Type, Match, Action | v0.4.7 |  |
| Remove rule | v0.4.7 |  |

### Server → Overview and Services

[Audit section](v0.3.8-audit.md#server--overview-and-services)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Overview, Server overview, Online | v0.3.8 |  |
| System, Address, Region, Hardware | v0.8.2 |  |
| CPU usage card | v0.3.8 |  |
| Memory card | v0.3.8 |  |
| Disk usage card | v0.3.8 |  |
| Load average card | v0.3.8 |  |
| 1h / 6h / 24h, updated time, enlarged chart | v0.3.8 |  |
| 7d on overview and enlarged chart | v0.8.2 |  |
| Manage alerts, Alerts | v0.8.2 |  |
| Add alert / Edit, Metric, Threshold, Destination, Status | v0.8.2 |  |
| Remove alert | v0.8.2 |  |
| Services, System services | v0.8.2 |  |
| Redis and Varnish rows | Later than v0.4 | Decision 2 of the [v0.4.7 plan](v0.4.7-plan.md). |
| Start / Stop / Restart service | v0.8.2 | Keelstead-owned restart only. Core service controls excluded. |
| Reboot server | Part C |  |
| Runtimes | v0.4.5 | PHP first. Each later type adds its own versions. |
| Use version | v0.4.5 |  |
| Install, confirm Install | v0.4.5 |  |

### Server → Storage & backups and Security

[Audit section](v0.3.8-audit.md#server--storage--backups-and-security)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Storage & backups | v0.3.8 |  |
| Disk usage, Inspect | v0.8.2 |  |
| Disk limits, Capacity, Save changes | v0.8.2 |  |
| Destinations | v0.3.13 | Show the preconfigured target. Manage destinations in v0.8.2. |
| Add destination / Edit | v0.8.2 | Separate provider authorization. No credential echo. |
| Remove destination | v0.8.2 |  |
| Retired sites | v0.3.8 | Read-only list. Purge review stays in Part C. |
| Purge review, CLI only dialog, Close | Part C |  |
| Permanent removal, resume, abandon (boundary) | Part C |  |
| Security, Firewall | v0.8.2 |  |
| Add rule / Edit, Rule, Preset, Port, Family, Protocol, Source, Action | v0.8.2 |  |
| Remove firewall rule | v0.8.2 |  |
| Panel access, Management access, Tunnel only | v0.8.2 | Access review. No listener toggle. |
| Two-factor login Enabled / Disabled | v0.4.3 | Enrollment and recovery, not a bare toggle. |
| Panel domain, Basic authentication, Edit | v0.8.2 |  |
| Session timeout 15 / 30 / 60 minutes | v0.8.2 |  |

### Server → Users and Activity

[Audit section](v0.3.8-audit.md#server--users-and-activity)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Users, Users & roles | v0.8.1 |  |
| Add user / Edit, Name, Email, Zone | v0.8.1 |  |
| Role, Sites | v0.8.1 |  |
| Status, Active / Invited / Disabled | v0.8.1 |  |
| Remove user | v0.8.1 |  |
| Activity, Jobs | v0.3.8 | All queue jobs, labelled Dashboard or Terminal, under the [job history contract](v0.3.8-job-history.md). |
| Job history cursor (gap) | v0.3.8 |  |
| Details / Done | v0.3.8 |  |
| Review | v0.3.8 | Read blocked-job details. No acknowledgement. |
| Acknowledge | Part C |  |
| Pause queue, Pause | Part C |  |
| Resume queue | Part C |  |
| Cancel job | v0.3.13 | Owned waiting work only. |
| Audit trail, Details | v0.8.1 |  |
| Export sample | v0.3.13 | Single-operator redacted `audit export`. Team-scoped export in v0.8.1. |
| Deployments | v0.3.10 | History and details. Rollback retains v0.3.9 checks. |

### Server → Settings

[Audit section](v0.3.8-audit.md#server--settings)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Settings, General, Server settings | v0.8.2 |  |
| Edit General, Time zone | v0.8.2 |  |
| Notifications, Edit | v0.8.2 | Email first, then Slack and panel preferences. |
| Recovery, Off-host key, Recovery guide | v0.3.8 | Confirmation state and last host backup age only. Recovery commands stay in Part C. |
| Full backup | v0.3.8 | Age only. Capture in v0.3.13. |
| Restore plan | v0.3.8 |  |
| Updates, Upgrade plan | v0.9.1 | Show plan. Execute upgrades in Part C. |
| Database servers | v1.x |  |
| Add server / Edit | v1.x |  |
| Remove server | v1.x |  |
| Integrations | v1.x | GitHub in v0.4.5. Slack notification settings in v0.8.2. |
| GitHub Connect / Disconnect, Confirm | v0.4.5 |  |
| Hetzner Connect / Disconnect, Confirm | v1.x |  |
| Cloudflare Connect / Disconnect, Confirm | v1.x |  |
| Slack Connect / Disconnect, Confirm | v0.8.2 |  |
| Snapshots, Provider snapshots | v1.x |  |
| Create snapshot, confirm | v1.x |  |
| Add snapshot policy / Edit | v1.x |  |
| Remove snapshot policy | v1.x |  |
| CI access | v1.x |  |
| Add grant / Edit, Name, Application, Access | v1.x |  |
| Remove grant | v1.x |  |

### Workspace, help and navigation

[Audit section](v0.3.8-audit.md#workspace-help-and-navigation)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Both · Search Keelstead, ⌘K / Ctrl K | v0.3.8 |  |
| Both · Search destinations, ↑ / ↓, Enter, click, no matches | v0.3.8 |  |
| Search → Add site | v0.3.9 | Registration only. |
| Search → Account settings, account → Time zone | v0.8.1 |  |
| Both · Account initials, role and expiry | v0.8.1 | Keep existing expiry visible before profile support. |
| Both · Appearance, System / Light / Dark | v0.3.8 |  |
| Both · Help icon, account Quick guide, server rail Quick guide | v0.3.8 |  |
| Both · Quick guide → Find a site or page / Sites | v0.3.8 |  |
| Quick guide → Storage & backups / Activity | v0.3.8 |  |
| Server in top bar, Sites return | v0.3.8 |  |
| Server sidebar → Collapse / Expand, icon tooltips | v0.3.8 |  |
| Server drawer → Close, backdrop, Escape | v0.3.8 |  |
| Server switcher → hostname breadcrumb, Current server / All sites | v0.3.8 | One host. Fleet selection in v1.x. |
| Current server → hostname, OS and region | v0.8.2 | Authorized metadata only. |
| Both · Site layout → Switch site, Search domains | v0.3.8 |  |
| Site tabs → Go to site section | v0.3.8 |  |

### Sites list, cards and quick actions

[Audit section](v0.3.8-audit.md#sites-list-cards-and-quick-actions)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Both · Grid view / List view | v0.3.8 |  |
| Both · Search sites | v0.3.8 |  |
| Both · Site type → All types / available kinds | v0.3.8 |  |
| Both · Sort by → Default / Domain | v0.3.8 |  |
| Sort by → Oldest backup | v0.3.8 |  |
| Status tabs / compact selector → All sites, Running, Stopped | v0.3.8 |  |
| Needs attention / No backup | v0.3.8 |  |
| Card footer, table status and worker warning | v0.3.8 |  |
| Both · Result count, No matching sites, Clear filters | v0.3.8 |  |
| Both · Card / table row → ⋯ Quick actions | v0.3.8 | Each menu entry follows its destination. |
| Both · Open site | v0.3.8 |  |
| Both · Copy domain | v0.3.8 |  |
| Deploy | v0.3.10 |  |
| Both · Create backup → Cancel / Start backup | v0.3.8 |  |
| Both · View backup progress / Review backup | v0.3.8 |  |
| File manager | v0.4.7 |  |
| View logs | v0.3.8 |  |
| Settings | v0.3.10 | Read settings first. Edits follow each field. |
| Stop site / Start site → confirm | v0.3.10 |  |

### Server sidebar, tabs and notifications

[Audit section](v0.3.8-audit.md#server-sidebar-tabs-and-notifications)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Section tabs, Go to server section, ← / →, Home / End | v0.3.8 |  |
| Edit, field help, Save changes / Cancel across tabs | v0.3.8 | Local edits only on approved forms. |
| Overview → Summary, server metric cards, enlarged chart | v0.3.8 |  |
| Summary and enlarged chart → 7d | v0.8.2 |  |
| Notifications bell → Needs attention, count and empty state | v0.3.8 |  |
| Summary → Needs attention, worker / backup links | v0.3.8 |  |
| Overview → Alerts, enlarged chart → Manage alerts | v0.8.2 |  |
| Services → System services / Runtimes | v0.8.2 | Catalog in v0.4.5, system service facts here. |
| Storage & backups → Disk usage, Server recovery points, Schedules, Destinations, Restore | v0.3.8 | Navigation to authorized status only. Catalog and timers in v0.3.13, disk in v0.8.2. |
| Storage & backups → Retired sites | v0.3.8 | Read-only list. |
| Admin area → Security, account → Server security | v0.8.2 |  |
| Security → Panel access | v0.8.2 | Two-factor login arrives in v0.4.3. |
| Admin area → Users | v0.8.1 |  |
| Admin area → Activity → Jobs | v0.3.8 |  |
| Activity → Audit trail | v0.8.1 |  |
| Activity → Deployments | v0.3.10 |  |
| Admin area → Settings → General | v0.8.2 |  |
| General → Server region | v0.8.2 | Metadata only. No host relocation. |
| Settings → Notifications | v0.8.2 | Email first, then Slack. |
| Settings → Recovery | v0.3.8 | Status only. |
| Settings → Updates, Database servers, Integrations, Snapshots, CI access | v0.9.1 | Updates first. GitHub in v0.4.5. Database servers, other integrations, snapshots and grants in v1.x. |

### Site destination and staging

[Audit section](v0.3.8-audit.md#site-destination-and-staging)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Overview → live destination, Settings → Domain name | v0.3.10 | Show only approved destination facts. |
| Domain settings → Root directory, Serves files from | v0.3.14 | Prepares a private candidate on the staging copy. Before the first deployment the folder belongs to the first launch. |
| Public directory | v0.3.14 | Document root within the release. |
| Application directory, Starts in, HTTP port | v0.3.14 | Working directory only. The port stays visible and read-only until v0.4.3. |
| Upstream URL | v0.3.10 | Whole-site approved origin only. |
| Browse directory → Release, folder tree, search, Parent folder | v0.4.7 | Read-only browsing. In v0.3.14 the operator types the folder and Keelstead checks it. |
| Use this directory / Cancel | v0.4.7 | Select a reference only. No release mutation. |
| Save changes / Cancel / Escape | v0.3.14 | Folder changes only, after a review. Other runtime edits follow their field release. |
| Candidate saved → Test in staging, destination after promotion | v0.3.11 | Existing candidate flow first. Editable directory candidates in v0.3.14. |

### Site Routing editor and Caddyfile

[Audit section](v0.3.8-audit.md#site-routing-editor-and-caddyfile)

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Routing → Active / Draft changes, section summaries | v0.4.4 |  |
| General → Force HTTPS, Preferred domain, Domains & SSL | v0.4.4 | Typed rules only. |
| General → alias Redirect / Serve site, Alias redirect code | v0.4.4 |  |
| General → Index file | v0.4.4 |  |
| Routing rules → Add rule / Edit / Remove, Save / Cancel | v0.4.4 |  |
| Rule type → Redirect / Rewrite, Source path, Destination, Redirect status | v0.4.4 |  |
| Reverse proxy → Approved service | — | Dropped on 27 December 2026. Remove from the preview. |
| Proxy settings → Upstream HTTP version, Preserve original Host | v0.4.4 |  |
| Connection, Read, Write and Response header timeouts | v0.4.4 |  |
| Streaming, Response buffer | v0.4.4 |  |
| Headers → Send X-Real-IP / Send X-Forwarded-Server | v0.4.4 |  |
| Add header / Edit / Remove, Direction, Header name, Value, Save / Cancel | v0.4.4 |  |
| Performance → Compression, Maximum request body, Cache policy | v0.4.4 | Typed limits here. Cache engine policy in v0.4.7. |
| Logging → Access logs, JSON / Console, Access log retention | v0.4.4 | Typed log settings. Review cross-source reads in v0.4.7. |
| Error logs, Error retention, View logs | v0.4.7 |  |
| Caddyfile → Advanced → Editor, Generated Caddyfile, Copy Caddyfile | v0.4.4 | Generated view and sanitized copy only. Raw editor excluded. |
| Custom directives, Validate | Won't build |  |
| Insert snippet → Discourage indexing, Identify application, Disable camera and microphone | Won't build |  |
| Review changes, Keep editing, Apply changes | v0.4.4 |  |
| Advanced → History → View / Close, Revert, Replace draft / Cancel | v0.4.4 | Typed draft history only. |
| Discard draft → Cancel / Discard draft | v0.4.4 |  |

### Additions from the 24 December preview

These screens postdate the audit. The v0.4.1 rows were [released](v0.4.1.md) on 25 December 2026. The rest live in the sample review build only.

| Feature | Placement | Scope where narrower than the preview |
|---|---|---|
| Add site as one page, Site summary, **Create site and put it online** | v0.4.1 | Docker image first. The repository and ZIP choices stay visible and disabled until v0.4.5. |
| Laravel card and its defaults | v0.4.1 | Queue workers and scheduler use the existing definitions. |
| Create the database and variables with the site | v0.4.1 | One PostgreSQL database first. MySQL and typed names in v0.4.2. |
| Progress page, result on the page where the action started | v0.4.1 | Real job stages. |
| Work on another site during a deployment | v0.4.1 | The host switches releases one after another. Show **Waiting** and the reason. |
| Visit site, Recent activity | v0.4.1 |  |
| Deploy update page, Back up before updating | v0.4.1 | Image and release label first. |
| Failed update, Keep current version | v0.4.1 | Show the redacted error. |
| Save and restart, Save for later, Restart now, Restart required | v0.4.2 | Offer only **Save for later** while the same site has another change in progress. |
| Repository, Branch, Upload files | v0.4.5 |  |
| Changes ready to deploy, commit list | v0.4.5 |  |
| Database change note, Try in staging | v0.4.5 | List the migrations the release supplies. Do not describe them in invented words. |
| Missing setting, Save and try again | v0.4.5 | Only for settings the application declares. |
| Only me for now, Private preview, Open preview, Put online | v0.4.1 | Signed-in operator only, after its own security review. |
| Image tag or digest | v0.4.1 | Public images. Private images in v0.4.3. |
| `DATABASE_URL` set automatically | v0.4.1 | PostgreSQL, with Laravel's `DB_*` names. MySQL in v0.4.2. |

## Done means

- **v0.3.13.** On a prepared host, an operator registers an eligible site, deploys and activates it, stages and promotes a tested revision, rolls back, stops, starts and restarts the site, scales a worker group, manages scheduler and environment settings, provisions a database and schedules and verifies a backup without opening a terminal. Demonstrate recovery from a lost reply with no duplicate effect. Record Part C handoffs and failed reviews explicitly. A missing everyday action is an exception to this goal.
- **v0.4.** One Laravel application and one plain PHP application go from nothing to daily running without a terminal. Every control in their 11 tabs works, in no more steps than the preview. Include PHP files from a repository, from CI and from a ZIP, both database engines, a PHP upgrade and its reversal, certificate import and return to automatic HTTPS, cron jobs across a deploy, a protected site, file isolation and SFTP revocation.
- **v0.5 to v0.7.** Each remaining type passes the same [finish line](../ROADMAP.md#when-a-type-is-finished).
- **v0.8.2.** Demonstrate setup-code account creation, role denial, a delivered alert and every server page. Part C stays status-only and excluded controls stay out.
- **Coverage.** Reconcile all 278 Interactions rows and 86 Refined additions by name. Verify labels against the map at the next preview review. A planned label is never evidence that a feature has shipped.
