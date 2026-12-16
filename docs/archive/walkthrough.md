# CloudPanel live demo walkthrough and Go design notes

16 December 2026 · [Public demo](https://demo.cloudpanel.io/) · Personal VPS hosting

The walkthrough covered all six creation forms, all five example site types, all ten PHP site tabs, the dashboard, account settings and all eight admin navigation items. I inspected forms and changed temporary selections. I did not save settings, create accounts, issue certificates, restart services or run a backup. No production behavior was tested.

## Dashboard and site creation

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

## PHP site controls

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

## Administration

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

## Proposed design for a personal server

Use one Go codebase with two separately supervised services. Keep website traffic independent of both. Start with a single fresh Linux distribution, a single operator and a small catalog of tested PHP images. Provide a local CLI for recovery.

| Component | Responsibility and boundary |
|---|---|
| Go dashboard API | Serve a static Nuxt frontend, authenticate the operator, store desired settings and jobs in SQLite and display progress. Run under an unprivileged account without Docker access. |
| Go host service | Accept a small set of operations over a permission-restricted [Unix socket](https://pkg.go.dev/net#ListenUnix). Independently validate site ownership, runtime choices and resource limits. Derive paths and container settings itself. Avoid arbitrary shell commands, host mounts, raw Docker options and unrestricted service names. |
| Caddy | Keep serving the last working routes when the panel is down. Its [config API](https://caddyserver.com/docs/api#post-load) rolls back a rejected configuration. Application health and database migration safety need separate checks. |
| Site runtime | One [versioned FrankenPHP image](https://frankenphp.dev/docs/docker/) per environment, including the PostgreSQL driver. Use the same PHP build for web requests, CLI, workers and scheduled jobs. Run application code and builds without host administration rights. |
| PostgreSQL | One shared server initially. Give each environment its own database, restricted role and credentials. Keep provisioning rights out of site containers. |

The [Docker Go SDK](https://docs.docker.com/reference/api/engine/sdk/) handles container lifecycle. Treat the service controlling a standard rootful Docker daemon as [root-equivalent](https://docs.docker.com/engine/install/linux-postinstall/). A local socket narrows access, but a compromised dashboard could still request every operation exposed through it. Keep host reboot, firewall editing and unrestricted config editing outside the first release.

## First proof on a disposable VPS

1. Deploy two PHP sites on different versions and confirm their web, CLI and scheduled jobs agree on the version. Check memory usage with both running.
2. Request an incompatible PHP version. Reject it before changing traffic. Then deploy a broken release and verify that both original sites keep serving requests.
3. Clone one release to a private staging domain with a separate database, storage, cache namespace and credentials. Start with test data. For real data, use a [consistent PostgreSQL export](https://www.postgresql.org/docs/current/app-pgdump.html), coordinate uploaded files and sanitize sensitive records before allowing access. Keep outbound integrations, workers and schedules disabled by default.
4. Stop the panel during a clone. After restart, resume or clean up without duplicating resources. Record a job ID, progress and outcome. Verify that both live sites remained reachable.
5. Promote the tested release while preserving live data. Require a separate plan for any schema migration. Prove that code can be reverted without losing new records.
6. Restore an off-server backup onto a fresh machine and verify database records, uploads, routes and application health. Record recovery time and the age of the most recent recovered data.
