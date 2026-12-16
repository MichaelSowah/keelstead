# Commercial-grade hosting platform

**Product direction and engineering roadmap · 16 December 2026**

Build a self-hosted platform for deploying, managing and recovering applications across Linux servers. The first installations will run on the owner's servers. The product should let an operator delegate work to a team, manage several servers from one dashboard and recover a site on a replacement machine.

**The first workflow to prove is a PHP upgrade.** An operator can clone a live site into private staging, test a newer PHP version, promote the exact release that passed, roll back without losing new production records and restore the site on a fresh server.

This roadmap sets the product direction for new work. Where it differs from earlier notes, use the decisions here. The CLI is the first engineering milestone. The dashboard, API, permissions, monitoring and recovery tools are part of the commercial release.

## 1. Product scope

| Area | What operators should be able to do |
|---|---|
| Sites and domains | Create sites, connect domains, manage HTTPS, inspect routes and view logs |
| PHP runtimes | Choose FrankenPHP or PHP-FPM per site, select a compatible PHP version and manage tested extensions, resource limits and workers |
| Databases and cache | Provision PostgreSQL databases and restricted roles, add MySQL or MariaDB where required, and configure optional Redis |
| Deployments | Deploy from Git through CI or supply a registry image, review history, run health checks and roll back |
| Environments | Clone, refresh and expire staging sites, create branch previews and promote tested releases |
| Operations | Monitor server and site resources, inspect scheduled jobs and queues, receive alerts and track long-running tasks |
| Team access | Assign roles by site and server, require strong authentication and review an audit trail of changes |
| Recovery | Schedule off-server backups, verify restores, recover interrupted operations and migrate sites between servers |
| Fleet management | Enroll servers, inspect capacity, coordinate upgrades and keep sites serving during management outages |

The first commercial release targets trusted teams operating their own infrastructure. Public hosting for unrelated customers would require a separate isolation review, tenant quotas, abuse handling and support procedures. Billing and reseller features depend on the business model.

## 2. Architecture decisions

| Decision | Implementation |
|---|---|
| Operating system | Start with a fresh Ubuntu 24.04 LTS VPS. Publish and test a supported platform matrix before adding distributions. |
| Management software | Build the CLI, API and agent in Go around shared packages for sites, releases, jobs, routing, databases and recovery. |
| Application hosting | Install Docker Engine on Linux. Start with one FrankenPHP container per environment and two tested PHP versions. Add PHP-FPM and more runtimes after the release workflow is reliable. |
| Routing | Run Caddy on the host. Expose site backends only on loopback and let Caddy handle public HTTPS. |
| Database | Run PostgreSQL natively. Give production and staging separate databases, roles and credentials. |
| Management state | Use SQLite locally for single-server inventory, release history and durable jobs. Keep application data separate. Define ownership and synchronization of fleet records before adding a central controller. |
| User interface | Build a Nuxt and Nuxt UI dashboard over a versioned Go API. Keep the CLI available for automation and recovery. |

### How the management software evolves

The first prototype uses a local operator CLI and systemd timers. Keep privileged host operations in a small package. Run application builds, migrations and application commands under restricted identities. The prototype needs no network-facing management service.

Before enabling remote management, separate the unprivileged API from the host agent. The agent validates the requested site, image, limits and operation independently. Keep Docker access out of the dashboard and application containers. Control of a standard rootful Docker daemon grants [root-level privileges](https://docs.docker.com/engine/install/linux-postinstall/).

```text
Management
  Nuxt dashboard / CLI → Go API → authorized operation → Go host agent
                            │                              ├── Docker Engine
                       Job history                         ├── Caddy routes
                       Audit events                        └── Database and backup jobs

Website traffic
  Visitors → Caddy → production container → production database and uploads
  Testers  → private route → staging container → staging database and uploads
```

Stopping the API, dashboard or agent must leave existing websites reachable. A server reboot must restore the last working routes and running applications without waiting for an operator to open the dashboard.

## 3. Define the release before writing the deployment code

Build application code, locked dependencies, frontend assets, PHP and extensions into one immutable image in CI. This keeps build workloads off small production servers. Publish the image to a registry and record its digest. A tag helps humans find a build. The digest identifies the artifact to deploy.

An illustrative release record follows.

```yaml
release_id: rel_20261216_001
git_commit: a3f9c21
image: registry.example.com/team/api
digest: "sha256:<full-image-digest>"
php_version: "8.5"
runtime: frankenphp
created_at: "2026-12-16T10:00:00Z"
```

Keep secrets, environment settings, uploads and live database contents outside the image. Store each deployment's release ID, environment, configuration revision, migration status, operator and health result.

**Choosing PHP 8.5 means selecting or building a compatible PHP 8.5 release.** Check Composer requirements and extensions such as `pdo_pgsql`. Show build progress when an image is missing. Run web requests, CLI tasks, workers and scheduled jobs from the same release.

### Clone, test, promote and recover

1. **Clone privately.** Create a protected staging domain, separate storage and credentials. Use test fixtures or a sanitized [PostgreSQL export](https://www.postgresql.org/docs/current/app-pgdump.html) coordinated with uploaded files. Keep production available during the copy.
2. **Prevent live side effects.** Disable outbound email, live payments, webhooks, schedules and queue consumers by default. Check that staging cannot write to production storage or databases before admitting testers.
3. **Test the candidate.** Deploy the new PHP image to staging. Exercise login, database writes, uploads and application-specific tasks. Record the tested digest and results.
4. **Promote the digest.** Start a candidate with production configuration, verify readiness and switch the route. Preserve production records and uploads, including changes made since cloning.
5. **Roll back the application.** Retain the previous image and configuration revision. Revert traffic if health checks fail. Require a separate migration plan whenever the previous release cannot run against the new schema.
6. **Prove recovery.** Restore off-server backups to a fresh VPS. Verify database records, uploads, configuration, image availability and HTTPS. Record elapsed recovery time and the age of the latest recoverable data.

## 4. Operational details to settle in the prototype

| Concern | Decision and acceptance test |
|---|---|
| PostgreSQL connectivity | Mount the host's PostgreSQL socket directory into the site container. Use a restricted role and password authentication for each environment. Verify access after a PostgreSQL restart and confirm staging cannot access production data. Retain TCP as an option for remote databases. See [socket connections](https://www.postgresql.org/docs/current/libpq-connect.html) and [local authentication](https://www.postgresql.org/docs/current/auth-pg-hba-conf.html). |
| Published ports | Bind application ports to `127.0.0.1` on the host. Verify that public requests reach sites through Caddy only. Account for [Docker's interaction with UFW](https://docs.docker.com/engine/network/packet-filtering-firewalls/). |
| Caddy restarts | Generate a complete configuration from approved state, validate it, save it atomically and reload. Retain the last working file and restore it if activation fails. Test a reboot with management services stopped. Use one authoritative startup path to avoid mixing a stale file with [Caddy's saved API configuration](https://caddyserver.com/docs/api). |
| Memory | Set PHP memory, maximum threads, workers and container limits together. Reserve headroom for runtime overhead and temporary overlap during deployments. Measure one real app on the intended VPS under idle, peak, staging-copy and upgrade loads. See [FrankenPHP tuning](https://frankenphp.dev/docs/performance/). |
| Interrupted jobs | Save job IDs and completed steps. Serialize conflicting operations per site. Interrupt a clone and a promotion mid-operation, then confirm retries leave one valid environment and a working route. |
| Backup integrity | Store backups away from the VPS and keep recovery credentials independently available. Include panel state and a way to retrieve retained images. Verify recovery on a clean machine before treating a backup as usable. |

## 5. Delivery milestones

| Milestone | Scope | Exit test |
|---|---|---|
| **v0.1 · Deployment engine** | Go CLI, SQLite, host setup, Docker Engine, Caddy, PostgreSQL and two PHP versions | Run two sites on different PHP versions. A failed deployment leaves both sites reachable. |
| **v0.2 · Staging and recovery** | Private clones, release promotion, rollback, scheduled backups and restore | Complete the PHP upgrade workflow with one real application, then restore it onto a clean VPS. |
| **v0.3 · Operator dashboard** | Nuxt UI, versioned API, separate agent, job progress, logs, resource charts and site controls | Complete the same workflow through the dashboard and CLI. Restart management services without interrupting traffic. |
| **v0.4 · Team operations** | Site and server roles, two-factor authentication, audit history, alerts, worker management, scheduled tasks and runtime catalog | Demonstrate role boundaries, trace each deployment to its operator and detect a failed backup. |
| **v1.0 · Commercial release** | Multi-server inventory, site migration, documented installation and upgrades, support diagnostics and recovery guides | Pass the release checks below on the supported server configurations. |

Schedule PHP-FPM, MySQL or MariaDB, Redis, file management, Node.js, Python and additional provider integrations according to the workloads the platform will host. Keep these capabilities on the product roadmap. Record exactly which combinations have passed testing before advertising support.

### Proposed CLI

These examples describe the planned interface. They are not installed commands.

```bash
panel init
panel site create api.example.com --php=8.4 --database=postgresql
panel site deploy api.example.com --image=registry.example.com/team/api:1.0-php8.4
panel site clone api.example.com staging.example.com
panel site deploy staging.example.com --image=registry.example.com/team/api:1.1-php8.5
panel site status staging.example.com
panel site logs staging.example.com
panel site backup api.example.com
panel site promote staging.example.com --to=api.example.com
panel site rollback api.example.com
panel site restore restore.example.com --backup=backup_20261216_001
```

Also provide `panel site list` and a deletion workflow that identifies the target environment and explains which data will be retained.

## 6. Effort and release criteria

The earlier 5–8 week estimate compressed several substantial workflows. The revised estimate below applies only to the CLI and recovery milestones through v0.2. It assumes one experienced developer working full time on one application stack.

| Workstream | Working days |
|---|---:|
| Go project, CLI and SQLite | 3–5 |
| Server initialization | 3–5 |
| Docker integration | 4–6 |
| Caddy and HTTPS | 3–5 |
| PostgreSQL provisioning | 3–5 |
| Image deployment and rollback | 5–8 |
| Staging and promotion | 5–8 |
| Backup and restoration | 5–8 |
| Failure testing and recovery | 5–10 |
| **Total through v0.2** | **36–60 days, roughly 7–12 weeks** |

The [original plan](go-hosting-panel-plan.md) used 9–15+ months as a rough planning range for a mature multi-server product. Re-estimate v0.3 through v1.0 after the first recovery drill, once the supported runtimes, fleet size, availability targets and support obligations are defined.

### Commercial release checks

- [ ] Publish supported OS, runtime and database versions, upgrade procedures and compatibility limits.
- [ ] Demonstrate fresh installation, upgrade from the previous release and recovery from an interrupted upgrade.
- [ ] Verify site and server permissions across both the API and dashboard. Record administrative changes without logging secrets.
- [ ] Test failed deployments, incompatible schema changes, disk pressure and management outages while serving real traffic on a test server.
- [ ] Set recovery time and acceptable data-loss targets. Demonstrate a complete restore within those targets.
- [ ] Document resource requirements from a representative workload, including production and staging running together.
- [ ] Have a second operator follow the installation, migration and recovery guides without help from the developer.

## 7. Compare existing platforms before duplicating work

Use the same representative app to test Coolify and Dokploy on disposable infrastructure. Record operator steps, production interruptions, manual work, recovery time and whether promotion preserves the tested digest. These are documentation findings. No hands-on trial of either platform has been completed.

| Platform | Documented capability | What to check in the trial |
|---|---|---|
| [Coolify](https://coolify.io/docs/applications/operations/resource-operations) | Application configuration and optional named-volume cloning. Copying volume data stops the source temporarily. External databases and bind mounts are excluded. | Can a separate PostgreSQL copy and uploads be coordinated without interrupting production? |
| [Dokploy](https://docs.dokploy.com/docs/cli/environment) | Environment duplication and [registry-backed rollbacks](https://docs.dokploy.com/docs/core/applications/rollbacks) | Which data and credentials are duplicated? Can the same tested artifact be promoted and recovered on another host? |

Use the results to decide which components to integrate and which to build. The product goal stays the same regardless of how much infrastructure can be reused.

## Related design documents

- [CloudPanel live demo walkthrough](walkthrough.md) records the screens inspected and the limits of the demo.
- [Original Go hosting panel plan](go-hosting-panel-plan.md) preserves the initial feature inventory, estimates and architecture.
- [Docker and native hosting comparison](native-first-hosting-panel.md) explains images, containers, PHP runtime options and the broader benchmark plan.
