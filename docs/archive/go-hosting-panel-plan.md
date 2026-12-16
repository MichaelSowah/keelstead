# A Go hosting panel for personal servers

**CloudPanel demo review, architecture and development plan** · 16 December 2026

The goal is to take a fresh VPS, deploy a PHP application with PostgreSQL, and test a PHP upgrade on a private copy of the site before changing production. The operator should be able to run several sites on different PHP versions and recover a failed deployment even when the dashboard is unavailable.

**Recommendation.** Build the API and host service in Go, serve a static Nuxt UI dashboard, and let Caddy route traffic to independent FrankenPHP containers. Start with one operator on a fresh Ubuntu 24.04 LTS server. Keep the panel’s own state in SQLite so it can start even when an application database is offline.

**Planning estimate.** Allow 5–8 weeks for a narrow personal MVP and 17–28 weeks for the broader implementation below, assuming one experienced developer working full time. The first milestone is a working command-line prototype on a disposable VPS.

## 1. CloudPanel live demo walkthrough

[Open the public demo](https://demo.cloudpanel.io/)

The walkthrough covered all six creation forms, all five example site types, all ten PHP site tabs, the dashboard, account settings and all eight admin navigation items. I inspected forms and changed temporary selections. I did not save settings, create accounts, issue certificates, restart services or run a backup. No production behavior was tested.

### Dashboard and site creation

The [dashboard](https://demo.cloudpanel.io/dashboard) showed Ubuntu 22.04, 2 CPUs, 4 GB RAM, a hostname, Hetzner instance and region information and the public IP. The four chart headings were CPU, disk, memory and load average. The time selector ranged from 30 minutes to 12 hours. These are demo values and say nothing about the minimum machine size.

The [site list](https://demo.cloudpanel.io/) pairs each domain with a site user and application type. The [creation wizard](https://demo.cloudpanel.io/site/new) starts by asking what to create. Every form includes a domain, a site user and a password generator.

| Form opened | Additional controls observed |
|---|---|
| WordPress | Site title, separate admin identity and password, email, multisite switch |
| PHP | Generic or framework and CMS presets, PHP version. Includes Laravel, Symfony, Drupal, WordPress and WooCommerce. |
| Node.js | Node version and application port |
| Python | Python version, documentation link and application port |
| Static HTML | Only the shared fields |
| Reverse proxy | Destination URL |

I selected Laravel 13. The PHP menu still offered 7.1–7.4 and 8.0–8.2. [Laravel 13 requires PHP 8.3 or later](https://laravel.com/docs/13.x/deployment), and [CloudPanel's published stack](https://www.cloudpanel.io/docs/v2/technology-stack/) lists versions through 8.5. The demo illustrates the workflow but cannot establish current installer compatibility. I did not submit the form.

I opened the settings of all five existing sites. The Node.js and Python examples exposed runtime and port settings. The reverse proxy exposed its destination. The static site omitted the database tab. Only the PHP example showed a Varnish tab. There was no existing WordPress example to inspect.

### PHP site controls

| Screen | What I found |
|---|---|
| [Settings](https://demo.cloudpanel.io/site/www.domain.com/settings) | Domain, document root, site user and SSH keys, PHP version, memory, execution and input timeouts, input variables, POST and upload limits, extra directives, PageSpeed and deletion |
| [Vhost](https://demo.cloudpanel.io/site/www.domain.com/vhost) | Editable NGINX configuration including redirects, routing and FastCGI handling |
| [Databases](https://demo.cloudpanel.io/site/www.domain.com/databases) | Separate database and user lists. The creation form combines database name and initial user credentials. Adding another user required an existing database, and the example had none. |
| [Varnish](https://demo.cloudpanel.io/site/www.domain.com/varnish-cache) | Server, lifetime, cache tag prefix, excluded parameters and URLs, purge by URL or tag and full purge |
| [SSL/TLS](https://demo.cloudpanel.io/site/www.domain.com/certificates) | Certificate type, domains, expiry and installation status. Opened both the multi-domain Let's Encrypt form and the manual certificate and chain import form. |
| [Security](https://demo.cloudpanel.io/site/www.domain.com/security) | IP and bot entries, HTTP Basic Auth with IP exceptions and Cloudflare-only traffic option |
| [SSH/FTP](https://demo.cloudpanel.io/site/www.domain.com/users) | Separate add-user forms. SSH includes keys and FTP includes a home directory. |
| [File manager](https://demo.cloudpanel.io/site/www.domain.com/file-manager) | Directory tree, owner, permissions, size and date. Opened the new file, folder and upload menu. |
| [Cron jobs](https://demo.cloudpanel.io/site/www.domain.com/cron-jobs) | Eight presets plus the five schedule fields and a command |
| [Logs](https://demo.cloudpanel.io/site/www.domain.com/logs) | Switched from NGINX to PHP-FPM and saw current and dated error logs. Line count choices range from 10 to 10,000. |

### Administration

| Screen | What I found |
|---|---|
| [Users](https://demo.cloudpanel.io/admin/users) | Admin, User and Site Manager roles, account status, time zone and site assignments. Personal account settings also expose two-factor authentication. |
| [Events](https://demo.cloudpanel.io/admin/events) | Empty event list. The demo did not show how much detail each event records. |
| [Instance](https://demo.cloudpanel.io/admin/services) | 11 service rows with status and restart controls. Seven PHP-FPM versions, NGINX, MySQL, Redis and Varnish. A separate reboot action and settings for time zone and ProFTPD were visible. |
| [Backups](https://demo.cloudpanel.io/admin/remote-backup) | S3, Wasabi, DigitalOcean Spaces, Dropbox, Google Drive, SFTP and custom rclone. Selecting S3 and continuing returned “Disabled in Demo!” |
| [Security](https://demo.cloudpanel.io/admin/firewall) | Firewall rules with presets, port range, IPv4 and IPv6 source options, and a separate panel-wide Basic Auth control |
| [Settings](https://demo.cloudpanel.io/admin/settings) | Panel domain and database server registry. The example listed MySQL 8.0.31. The add-server form asked for host, user, password, port and certificate. I saw no PostgreSQL selector. |
| [Hetzner](https://demo.cloudpanel.io/admin/hetzner/settings) | Provider token field, scheduled snapshots from hourly to daily, 1–30 day retention choices, manual snapshot action and empty snapshot list |
| [Support](https://www.cloudpanel.io/contact/) | Opens CloudPanel's external contact page |

I did not find controls for FrankenPHP, installing a missing PHP version, cloning to staging or promoting a release in the inspected screens. Other releases, the CLI and external integrations may differ.

## 2. Go architecture and server permissions


Use one Go codebase with two separately supervised services. Keep website traffic independent of both. Start with a single fresh Linux distribution, a single operator and a small catalog of tested PHP images. Provide a local CLI for recovery.

| Component | Responsibility and boundary |
|---|---|
| Go dashboard API | Serve a static Nuxt frontend, authenticate the operator, store desired settings and jobs in SQLite and display progress. Run under an unprivileged account without Docker access. |
| Go host service | Accept a small set of operations over a permission-restricted [Unix socket](https://pkg.go.dev/net#ListenUnix). Independently validate site ownership, runtime choices and resource limits. Derive paths and container settings itself. Avoid arbitrary shell commands, host mounts, raw Docker options and unrestricted service names. |
| Caddy | Keep serving the last working routes when the panel is down. Its [config API](https://caddyserver.com/docs/api#post-load) rolls back a rejected configuration. Application health and database migration safety need separate checks. |
| Site runtime | One [versioned FrankenPHP image](https://frankenphp.dev/docs/docker/) per environment, including the PostgreSQL driver. Use the same PHP build for web requests, CLI, workers and scheduled jobs. Run application code and builds without host administration rights. |
| PostgreSQL | One shared server initially. Give each environment its own database, restricted role and credentials. Keep provisioning rights out of site containers. |

The [Docker Go SDK](https://docs.docker.com/reference/api/engine/sdk/) handles container lifecycle. Treat the service controlling a standard rootful Docker daemon as [root-equivalent](https://docs.docker.com/engine/install/linux-postinstall/). A local socket narrows access, but a compromised dashboard could still request every operation exposed through it. Keep host reboot, firewall editing and unrestricted config editing outside the first release.

### How requests reach the server

```text
Operator → Nuxt UI → panel-api (unprivileged) → SQLite
                          │
                   Local Unix socket
                          │
                     panel-agent
                     ├── Docker Engine → site containers
                     ├── Caddy configuration
                     ├── Database provisioning
                     └── Approved systemd operations

Visitors → Caddy over HTTPS → site container → site database
```

The two Go processes run as separate systemd services. The dashboard authenticates the operator and records requests. The host service controls how approved work runs. If either process stops, Caddy and the deployed sites should continue serving visitors. The first prototype must demonstrate this.

### Go implementation choices

| Task | Proposed implementation |
|---|---|
| Management API | Go standard HTTP library, optionally Chi for routing |
| Host services | [go-systemd](https://pkg.go.dev/github.com/coreos/go-systemd/v22/dbus) for service status and approved actions |
| Container management | [Docker Engine Go SDK](https://docs.docker.com/reference/api/engine/sdk/) |
| Monitoring | gopsutil for host metrics, Docker statistics for site resource usage |
| Database management | pgx for PostgreSQL and go-sql-driver for optional MySQL support |
| Configuration | Generate and validate Caddy routes using its [configuration API](https://caddyserver.com/docs/api) |
| Jobs | Persistent SQLite records and Go workers with progress, retries and per-site locking |
| Recovery | Local CLI that can inspect and recover jobs when the web UI is unavailable |

### Native services and containers

| Location | Components |
|---|---|
| Native on the host | Go API, Go agent, CLI, Caddy, SQLite, PostgreSQL, backups and monitoring |
| Optional native services | MySQL or MariaDB, Redis |
| Per-environment containers | FrankenPHP initially, optional PHP-FPM, Node.js and Python later |
| Directly through Caddy | Static files and reverse proxy routes |

Keeping the panel independent of hosted PHP applications lets the operator fix a failed PHP upgrade from the dashboard. Running one container per environment costs memory. Measure idle and peak usage on the intended VPS before deciding how many sites to host together.

## 3. Runtime management

Provide a server-wide catalog of supported PHP versions and a per-site selector. Show whether each version is installed, how many sites use it and whether the application is compatible. Pull a tested image only when it is needed. Prevent removal while a site or retained rollback release depends on it.

| Example runtime | Sites using it | Available action |
|---|---:|---|
| FrankenPHP with PHP 8.5 | 4 | View sites |
| FrankenPHP with PHP 8.4 | 2 | View sites |
| FrankenPHP with PHP 8.3 | 0 | Install |

These counts are illustrative. Build the catalog from tested [FrankenPHP images](https://frankenphp.dev/docs/docker/) and the [PHP support schedule](https://www.php.net/supported-versions.php). Check the application’s Composer requirements and extensions before offering a version. Include `pdo_pgsql` for PostgreSQL sites.

### Per-site settings

- Retain `memory_limit`, `max_execution_time`, `max_input_time`, `max_input_vars`, `post_max_size` and `upload_max_filesize`.
- Default to classic mode. Offer [worker mode](https://frankenphp.dev/docs/worker/) for compatible applications, with a worker entry point, worker count, recycling policy and per-site restart.
- Expose tested extensions, OPcache controls, CPU and memory limits, logs and application health checks.
- Use the selected build for HTTP requests, Composer, CLI tasks, queue workers and cron jobs.
- Start a candidate release, run health checks, then switch the route. Retain the previous release for rollback.

## 4. Staging, deployment and recovery

The most useful first workflow is testing a PHP upgrade against a copy of an existing site.

1. **Choose the source.** Select the deployed release, staging domain, target PHP version and whether to copy uploads or use sample data.
2. **Create an isolated environment.** Provision a private route, distinct database and role, storage, cache namespace and staging credentials. Do not copy production secrets wholesale.
3. **Prepare data.** Use test data by default. When real data is necessary, coordinate the database export with uploads and sanitize sensitive records before granting access.
4. **Disable external effects.** Keep email delivery, live payments, webhooks, queue workers and scheduled jobs off until configured for testing. Restrict access and discourage indexing.
5. **Verify and promote.** Check the candidate and promote the tested code and runtime while retaining live data. Handle schema migrations separately. A code rollback cannot automatically undo a database migration.
6. **Refresh or remove staging.** Confirm the destination before replacing staging data. Support automatic expiry for temporary environments.

Keep off-server backups separate from staging copies. Back up database contents, uploads and the configuration needed for recovery. Test restoration on another machine and record the recovery time.

## 5. Dashboard and roadmap

The navigation below describes the broader product. Show only controls relevant to each application and installed service.

```text
Dashboard
Sites
  ├── Overview, domains and SSL/TLS
  ├── Runtime and environment variables
  ├── Deployments and environments
  ├── Databases, workers and scheduled tasks
  └── Files, backups, logs and settings
Server
  ├── Overview, runtime manager and services
  ├── Database servers and storage
  └── Monitoring, firewall and updates
Administration
  ├── Users and activity log
  └── Backup destinations, integrations and settings
```

| Stage | Deliverables |
|---|---|
| Prototype | Installer, CLI, two PHP versions, PostgreSQL, Caddy HTTPS and a failed deployment test |
| Personal MVP | Single-operator dashboard, PHP provisioning, basic Git deployments, logs, private staging and basic backup and restore |
| Production readiness | Tested recovery, job resumption, health checks, release rollback, worker management, scheduled tasks, monitoring and alerts |
| Broader coverage | Additional runtimes, file management, roles, provider integrations, preview environments, site migration and multi-server management |

For the dashboard, add network traffic, disk I/O, per-site CPU and memory usage, service health and database performance to the four charts observed in the demo. Start with generic PHP and the application framework used most often. Candidate presets include Glueful, Laravel, Symfony, WordPress and Nuxt.

## 6. Development estimates

These estimates assume one experienced full-time developer using AI-assisted development and existing infrastructure tools. They include no measured implementation or benchmark data.

| Workstream | Estimated weeks |
|---|---:|
| Go architecture, installer and CLI | 1–2 |
| Dashboard, authentication and monitoring | 1–2 |
| Website provisioning and runtime management | 2–3 |
| Caddy, domains and HTTPS | 1–2 |
| PostgreSQL and MySQL management | 1–2 |
| Git deployments and application management | 2–3 |
| Staging and environment cloning | 2–3 |
| Backup and recovery | 2–3 |
| File management, users, cron and logs | 2–3 |
| Reliability testing, upgrades and hardening | 3–5 |
| **Total** | **17–28** |

The milestone ranges below are elapsed time from project start. They overlap with the workstreams above and should not be added together.

| Milestone | Elapsed time |
|---|---:|
| Working technical prototype | 1–2 weeks |
| Personal hosting MVP | 5–8 weeks |
| Dependable personal hosting platform | 3–5 months |
| Broad CloudPanel feature coverage | 5–8 months |
| Mature multi-server product | 9–15+ months |

The largest uncertainties are recovery after interrupted operations, framework-specific staging behavior, permissions for file and user management, and keeping existing sites online during upgrades. Revisit the estimate after the prototype.

## 7. First implementation and acceptance tests

Build the CLI and agent first. These commands illustrate the proposed interface and are not yet implemented.

```bash
panel init
panel runtime install php 8.5 --engine=frankenphp
panel database install postgresql

panel site create api.example.com \
    --runtime=frankenphp \
    --php=8.5 \
    --database=postgresql

panel site clone api.example.com staging.example.com
panel site deploy api.example.com
panel site backup api.example.com
panel site rollback api.example.com
```

### Tests on a disposable VPS


1. Deploy two PHP sites on different versions and confirm their web, CLI and scheduled jobs agree on the version. Check memory usage with both running.
2. Request an incompatible PHP version. Reject it before changing traffic. Then deploy a broken release and verify that both original sites keep serving requests.
3. Clone one release to a private staging domain with a separate database, storage, cache namespace and credentials. Start with test data. For real data, use a [consistent PostgreSQL export](https://www.postgresql.org/docs/current/app-pgdump.html), coordinate uploaded files and sanitize sensitive records before allowing access. Keep outbound integrations, workers and schedules disabled by default.
4. Stop the panel during a clone. After restart, resume or clean up without duplicating resources. Record a job ID, progress and outcome. Verify that both live sites remained reachable.
5. Promote the tested release while preserving live data. Require a separate plan for any schema migration. Prove that code can be reverted without losing new records.
6. Restore an off-server backup onto a fresh machine and verify database records, uploads, routes and application health. Record recovery time and the age of the most recent recovered data.
