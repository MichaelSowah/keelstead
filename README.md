# Keelstead

Keelstead is a free, open-source, self-hosted platform for deploying, managing and upgrading web applications on your own servers. The goal is commercial-grade reliability from the first deployment through recovery on a replacement server.

Use Keelstead to rehearse a PHP upgrade. Clone a site into private staging, test a newer PHP version, promote the exact image that passed and roll back the code while keeping new orders and uploads. Go and Node.js services, static websites, prebuilt HTTP images and reverse proxies share the same release history and routing controls.

**[v0.8.1 released and tagged](docs/milestones/v0.8.1.md#package-identity) · 1 January 2027.** Accounts for a team, alerts and the server itself in the dashboard. Give each person a role and the sites they may see, and read in the audit trail who changed what. Get an email or a Slack message when a backup fails or a site is down. Open the dashboard at a domain of your own, change the firewall, limit the disk of a site and send backups to S3, SFTP or WebDAV. Read the [upgrade guide](docs/UPGRADE-v0.8.1.md) first: already the first start of the new programs is one-way.

**[v0.7.1 released and tagged](docs/milestones/v0.7.1.md#package-identity) · 1 January 2027.** WordPress, Docker applications and reverse proxies, each from one form. Create a WordPress site, log in to it from Keelstead, and manage its plugins and themes in wp-admin or as versions with rollback. Run a ready-made application from its Docker image and keep its data. Give a service on this server, in a private network or at a provider its own domain. Read the [upgrade guide](docs/UPGRADE-v0.7.1.md) first: the new inventory version is one-way.

**[v0.6.1 released and tagged](docs/milestones/v0.6.1.md#package-identity) · 31 December 2026.** Python and Go sites from files, without a Docker image. Send a Python project with Django, FastAPI or Flask as a ZIP or take it from GitHub, and Keelstead installs its packages in a locked container. Send a finished Go program as a ZIP, or let GitHub Actions build and deploy it. Both use databases, staging, cron jobs, workers and rollback as for PHP. Your server compiles nothing. Read the [upgrade guide](docs/UPGRADE-v0.6.1.md) first: the new inventory version is one-way.

**[v0.5.2 released and tagged](docs/milestones/v0.5.2.md#package-identity) · 31 December 2026.** Static sites from finished files, single-page applications included. Send a ZIP, take the files from GitHub, or let GitHub Actions build and deploy them. Edit the files in a working copy, in the page or with SFTP, and publish them as a new version that you can roll back. Your server builds nothing. Read the [upgrade guide](docs/UPGRADE-v0.5.2.md) first: the new inventory version is one-way.

**[v0.5.1 released and tagged](docs/milestones/v0.5.1.md#package-identity) · 31 December 2026.** Node.js sites from a finished build. Send a ZIP, or let GitHub Actions build and deploy it. Choose Node.js 24 or 26 and the start command, and use databases, staging, cron jobs, workers and rollback as for PHP. Your server builds nothing and never runs npm. Read the [upgrade guide](docs/UPGRADE-v0.5.1.md) first: the new inventory version is one-way.

**[v0.4.8 released and tagged](docs/milestones/v0.4.8.md#package-identity) · 30 December 2026.** Corrections from the first real applications. An application whose pages need its database can now go online at the first try. Import a whole `.env` file, edit files in the page with a code editor, and open staging and restored copies from the dashboard. Every page can be read in dark mode. The [upgrade](docs/UPGRADE-v0.4.8.md) changes only the programs.

**[v0.4.7 released and tagged](docs/milestones/v0.4.7.md#package-identity) · 30 December 2026.** Manage a site's uploads in the dashboard and give a colleague SFTP access to one site. Put a password on a site, block addresses or bots, or let in only Cloudflare. Search and export every log, choose how long browsers keep files, and back up hourly, daily or weekly. Read the [upgrade guide](docs/UPGRADE-v0.4.7.md) first: the new inventory version is one-way.

**[v0.4.6 released and tagged](docs/milestones/v0.4.6.md#package-identity) · 29 December 2026.** Let GitHub Actions deploy a site: make a key in the dashboard, copy the workflow and push. A key reaches only its own site, and you can stop it at any time. Set the threads, limits and directives of PHP with a review, and go back with a rollback. Read the [upgrade guide](docs/UPGRADE-v0.4.6.md) first: the new inventory version is one-way.

**[v0.4.5 released and tagged](docs/milestones/v0.4.5.md#package-identity) · 29 December 2026.** Send the PHP files you wrote, from GitHub or as a ZIP. Keelstead installs the Composer packages and puts each version online with a ready-made PHP image. Change the PHP version, keep uploads between versions and roll back. Read the [upgrade guide](docs/UPGRADE-v0.4.5.md) first: the new inventory version is one-way.

**[v0.4.4 released and tagged](docs/milestones/v0.4.4.md#package-identity) · 27 December 2026.** Give a site more than one domain, change the main one and use your own certificate. Set redirects, rewrites, headers and access logs, with a review before each change. Run your own commands with a deployment, as cron jobs or as workers. Read the [upgrade guide](docs/UPGRADE-v0.4.4.md) first: the new inventory version is one-way.

**[v0.4.3 released and tagged](docs/milestones/v0.4.3.md#package-identity) · 27 December 2026.** Protect the dashboard with two-factor login. Use private Docker images with one saved login per registry. Change the port, health path, memory limit and grace period of a running site, and go back with a rollback. Read the [upgrade guide](docs/UPGRADE-v0.4.3.md) first: the new inventory version is one-way.

**[v0.4.2 released and tagged](docs/milestones/v0.4.2.md#package-identity) · 27 December 2026.** Create PostgreSQL and MySQL databases with the names you choose, several for one site. Give a person or a tool its own database user and connect from your own computer. Change a variable with **Save and restart**. Includes security fixes. Read the [upgrade guide](docs/UPGRADE-v0.4.2.md) first: the new inventory version is one-way.

**[v0.4.1 released and tagged](docs/milestones/v0.4.1.md#package-identity) · 25 December 2026.** Add a PHP or Laravel site with its database from one page, look at it privately without a domain, then put it online. Restart, deploy, stop and roll back in one step. Read the [upgrade guide](docs/UPGRADE-v0.4.1.md) first: the new inventory version is one-way.

**[v0.3.14 released and tagged](docs/milestones/v0.3.14.md#package-identity) · 24 December 2026.** Every site type can use a folder inside its release, such as `public` for Laravel. A reverse proxy can serve uploaded files before its application. Read the [upgrade guide](docs/UPGRADE-v0.3.14.md) first: the new inventory version is one-way.

**[v0.3.13 released and tagged](docs/milestones/v0.3.13.md#package-identity) · 23 December 2026.** The dashboard can create PostgreSQL databases, schedule daily backups, verify archives, preview retention, cancel waiting jobs and copy uploads privately to staging.

**[v0.3.12 released and tagged](docs/milestones/v0.3.12.md#package-identity) · 22 December 2026.** The dashboard can manage worker groups and a production scheduler, update settings and write-only secrets, and enable persistent uploads.

**[v0.3.11 released and tagged](docs/milestones/v0.3.11.md#package-identity) · 22 December 2026.** The dashboard can create a private staging copy, check it against production and promote the tested release with a safety backup.

**[v0.3.7 released and tagged](docs/milestones/v0.3.7.md#vps-rehearsal) · 19 December 2026.** The local root CLI can [permanently remove](docs/CLI.md#inspect-retired-environments) a retired leaf environment after a verified backup. The [v0.3.8 dashboard](docs/milestones/v0.3.8.md) adds server and site views. [v0.3.9](docs/milestones/v0.3.9.md) adds Add Application and rollback. It is tagged. **[v0.3.10 released and tagged](docs/milestones/v0.3.10.md#package-identity) · 21 December 2026.** It adds deployment and lifecycle controls.

v0.3.6 adds [Node.js 24 and 26](docs/DEPLOYMENT.md#nodejs-http-service) as a sixth application type. Node.js runs inside each application image. Creating or importing a Node.js site requires an explicit [inventory upgrade to schema 26](docs/CLI.md#inventory-schema-26) after a fresh, verified full backup.

<details>
<summary>Previous milestones</summary>

[v0.1 is closed](docs/milestones/v0.1.md). The [independent AI walkthrough](docs/milestones/v0.1.6.md#independent-ai-walkthrough) was accepted on 16 December 2026. [v0.2 closed](docs/milestones/v0.2.md#final-acceptance) after a PHP source hotfix through CI, interrupted promotion, Go request draining and private recovery on a fresh inventory. [v0.2.1 closed](docs/milestones/v0.2.1.md#vps-upgrade-and-public-cutover) after a verified VPS upgrade and two public HTTPS recovery drills. [v0.2.2 closed](docs/milestones/v0.2.2.md#vps-acceptance) after 62 live switches with zero Caddy reloads and verified restores from backups taken during uploads. [Routine releases on existing routes](docs/DEPLOYMENT.md#switching-traffic) avoided reloads for all five site types in v0.2.2. [v0.3.1 closed](docs/milestones/v0.3.1-review.md) after 31 live agent interruptions and clean Linux AMD64 and ARM64 scans. [v0.3.2 closed](docs/milestones/v0.3.md#final-acceptance-on-17-december-2026) after a single-site restore and 41 successful rollbacks while other sites were busy. [v0.3.3 closed](docs/milestones/v0.3.3.md#final-acceptance) after the seven-worker VPS drill. The [release checklist](docs/milestones/v0.3.3.md#release-checklist) records clean Linux scans on later source. The [v0.3.4 Step A fixes](docs/milestones/v0.3.4-step-a-recheck.md) passed independent recheck. [Operator login and session controls](docs/milestones/v0.3.4-step-b.md) passed independent review. [Step C](docs/milestones/v0.3.4-step-c.md) passed independent review for authenticated environment and job reads. [Step D](docs/milestones/v0.3.4-step-d.md) passed independent review for single-environment backups. [v0.3.4 closed](docs/milestones/v0.3.4-step-e.md#live-vps-rehearsal) after both Linux scans and a live upgrade and rollback with both sites online. The dashboard shell passed review. [Step B](docs/milestones/v0.3.5-step-b.md) passed independent review. [Step C](docs/milestones/v0.3.5-step-c.md) passed independent review. The [v0.3.5-rc.1 lab results](docs/milestones/v0.3.5-rc.1.md) and [reviewer runbook](docs/REHEARSAL-v0.3.5.md) passed independent review. The [live rehearsal and rollback](docs/milestones/v0.3.5-rehearsal.md) passed. **[v0.3.5 released and tagged](docs/milestones/v0.3.5.md#release-notes)** on 18 December 2026 after an independent rebuild matched all three checksums.

</details>

For upgrades from dev.9, follow the [tested runbook](docs/UPGRADE-v0.3.4.md) and drain the queue before the [schema 4 upgrade](docs/JOBS.md#upgrade-order). A [human operator walkthrough](docs/OPERATOR-CHECKLIST.md) is required before inviting the first real users. No stable public release is available.

The v0.3.6 CLI supports private previews for all six application types. [PHP, Go, Node.js and Docker](docs/CLI.md#preview-a-container-site) use the production image digest with separate settings, blocked outbound traffic and empty databases and uploads by default. For data-dependent migration tests, operators can [seed a fresh stage with masked PostgreSQL data](docs/CLI.md#seed-staging-with-masked-postgresql-data). [Static sites](docs/CLI.md#preview-a-static-site) get an independent copy. [Reverse proxies](docs/CLI.md#preview-a-reverse-proxy) require a dedicated test upstream. Review [integration isolation](docs/SECURITY.md#application-integration-isolation) before testing real applications.

The local build can deploy a site while a [standalone backup](docs/BACKUP-RECOVERY.md#concurrent-captures) copies another site. An eligible [emergency rollback](docs/JOBS.md#which-control-to-use) can stop a promotion during its safety backup. The CLI creates [encrypted site and host backups](docs/BACKUP-RECOVERY.md#encrypted-backups) with [daily scheduling](docs/BACKUP-RECOVERY.md#scheduled-backups) and optional [verified off-site transfer](docs/BACKUP-RECOVERY.md#off-site-storage). Operators can [reconcile migration history](docs/CLI.md#reconcile-migration-history) across production and staging. [Production promotion](docs/CLI.md#promote-a-tested-release) rechecks the tested revision, backs up production and switches web traffic while preserving live data. PHP, Go and Docker sites support [graceful worker handoff and a single production scheduler](docs/CLI.md#production-processes). A [whole-host restore](docs/BACKUP-RECOVERY.md#fresh-server-drill) rebuilds sites on a separate, private server with fresh credentials for managed databases and background processes suspended.

When a host capture fails, check [backup history](docs/BACKUP-RECOVERY.md#attempts-and-local-retention) for skipped sites and individual archives. [Restore one site](docs/BACKUP-RECOVERY.md#restore-a-site-without-overwriting-production) under a private name to check a pre-migration backup. [Public cutover](docs/BACKUP-RECOVERY.md#public-cutover) requires separate confirmation.

## Local jobs

The optional [local agent](docs/JOBS.md) queues backups, digest-pinned container deployments, emergency rollbacks, candidate discards, migrations and promotions. Use `keelstead job submit` with JSON on stdin. Keep the request UUID to check the result after disconnecting. An uncertain outcome holds affected work for review. If traffic switched before a worker failed, inspect the committed revision before acting. Direct CLI recovery remains available.

**Before enabling jobs**, save a compatible host backup. The first queued operation can advance the inventory to schema 24. Follow the [upgrade order](docs/JOBS.md#upgrade-order) when replacing the CLI and agent.

## Operator dashboard preview

The [v0.3.5 dashboard package](docs/milestones/v0.3.5.md#release-notes) serves **Vue 3 + Nuxt UI + Vite** with local icons and compiled theme CSS. Caddy forwards `/` and `/api/v1/` to the same Go service. Default Go builds return a 503 placeholder. Through the SSH tunnel, operators can sign in, page through Sites, inspect Overview, confirm a backup for one environment, follow the job and sign out. If the response is lost, retry from the same tab to recover the original job. The candidate adds job totals, page sizes, Add Application and rollback. Registration stops at revision 0. The first deployment stays in the CLI. Review the [queue 5 transition](docs/JOBS.md#upgrade-order) before changing versions. The dashboard needs no full Nuxt application, server-side rendering or Node.js process on the VPS.

The [v0.3.3 development build](docs/milestones/v0.3.3.md) supports named worker groups after the [explicit inventory upgrade](docs/CLI.md#worker-inventory-upgrade). [Scale groups](docs/CLI.md#production-processes) from 1 to 32 replicas each, subject to memory and the release network's total capacity. New bridges fit up to 59 workers alongside web and scheduler. Older bridges keep their size until redeployment. The scheduler waits for all desired workers before starting. A later worker failure leaves a healthy scheduler running. After public cutover, [resume selected groups](docs/BACKUP-RECOVERY.md#resume-suspended-workers) explicitly. [Node.js hosting](docs/milestones/v0.3.6.md) requires inventory 26 or later. Dashboard registration requires inventory 27.

## Build the CLI

With Go 1.26.12 or newer, run these commands from the repository root on macOS or Linux.

```bash
go test ./...
go build -o bin/keelstead ./cmd/keelstead
./bin/keelstead version
```

## Try the installer

Follow the [installation guide](docs/INSTALLATION.md) to prepare an age recipient and copy the CLI to a fresh Ubuntu 24.04 LTS test server. Preview the changes before applying them.

```bash
sudo keelstead install --dry-run
sudo keelstead install
```

The installer sets up Docker Engine, Caddy and PostgreSQL 16, initializes the inventory and runs diagnostics. By default, download the encrypted recovery export from your workstation and confirm its checksum. Exit code `3` means that step is pending. Independent mounted storage is also supported.

The [v0.1.1a test results](docs/milestones/v0.1.1a.md#acceptance-evidence) cover interruptions, recovery, reboot and the first VPS installation.

## Launch a private Docker site

Use a disposable Ubuntu AMD64 host with `v0.1.6` or `v0.3.4-rc.1` and confirmed recovery. The example uses the tested Linux AMD64 digest of [NGINX Unprivileged](https://github.com/nginx/docker-nginx-unprivileged). Before upgrading an existing host, [save compatible state](docs/BACKUP-RECOVERY.md#choose-the-operation). Ordinary deployments can advance the inventory to schema 16. Preparing a clone advances it to 17 and allocating staging advances it to 18. Promotion needs schema 19, workers need schema 20 and application schedulers need schema 21. Whole-host and single-site recovery write schema 22. Schemas 17–22 require a development build that supports them. Before deploying with the development CLI on a v0.1.6 host, [upgrade the bridge policy](docs/INSTALLATION.md#upgrading-a-v016-test-host).

```bash
keelstead doctor
SITE=hello.keelstead.test
IMAGE='docker.io/nginx/nginx-unprivileged@sha256:71d2ce6de87c7c4ead9f956db54d6002bf9eb4c60041ad49e4dc7c6fc659a2bc'
keelstead site create "$SITE" --type=docker --port=8080 --health=/
keelstead site authorize "$SITE" --repository=docker.io/nginx/nginx-unprivileged
keelstead site deploy "$SITE" --image="$IMAGE" --dry-run
keelstead site deploy "$SITE" --image="$IMAGE" --private
keelstead site list
keelstead site status "$SITE"
```

The preview makes no changes. The private launch pulls the pinned image through the Docker Go SDK, verifies the repository digest and platform, starts a restricted container and waits for HTTP 200. Use the reported loopback URL on the host. Caddy stays unchanged. See [private candidates](docs/CLI.md#private-candidates) for retries and cleanup.

## Activate local HTTPS

Continue from the fresh candidate above on the server. The `.test` route uses Caddy's local CA and listens on loopback. The example verifies the certificate for this request without installing it into the system trust store.

```bash
CANDIDATE=$(keelstead site status "$SITE" | awk '/^Candidate:/ {print $2}')
keelstead site activate "$SITE" --candidate="$CANDIDATE" --local --expected-revision=0
keelstead site status "$SITE"
curl --noproxy '*' --fail --include --resolve "$SITE:8443:127.0.0.1" \
  --cacert /var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt \
  "https://$SITE:8443/"
```

Look for HTTP 200 and `X-Keelstead-Revision: 1` on a new site. Use the current revision for both the next private deployment and activation. See [routing and rollback](docs/CLI.md#routing-and-rollback) for public hostnames and recovery.

## Activate public HTTPS

Use a separate hostname you own. Point its DNS directly at the server and allow inbound TCP 443 for the TLS challenge and HTTPS traffic. Repeat the [private launch](#launch-a-private-docker-site) with `SITE` set to that hostname instead of the local `.test` name. Check the candidate before exposing it to the internet.

```bash
CANDIDATE=$(keelstead site status "$SITE" | awk '/^Candidate:/ {print $2}')
keelstead site activate "$SITE" --candidate="$CANDIDATE" --public --expected-revision=0
keelstead site status "$SITE"
```

From another machine, run `curl -fsSi https://your-hostname.example/` with your hostname. Expect HTTP 200 and `X-Keelstead-Revision: 1`. Public hostnames also return HTTP 308 on port 80 when inbound HTTP is allowed. Local test hostnames stay private.

## Operate a deployed site

```bash
keelstead site list
keelstead site status "$SITE"
keelstead site logs "$SITE" --tail=20
```

Use `site restart` for a rolling replacement. It starts a new container at the same digest and advances the revision. Use `site stop` to return HTTP 503 and stop the container. Use `site start` to bring it back at the same revision. See [lifecycle commands](docs/CLI.md#operate-a-site) for revision guards and recovery.

## Run PHP and Go

Choose the runtime in the image you build. Keelstead checks the running candidate before activation. Follow the [deployment examples](docs/DEPLOYMENT.md#php-with-frankenphp) or try the [local Go exercise](docs/milestones/v0.1.3.md#try-a-go-service). A site can have one [managed PostgreSQL database](docs/CLI.md#database-commands). Use `site env` for encrypted settings, `site run` for one-off commands and `site delete` to preview retirement.

## Application types

Use [Static Website](docs/DEPLOYMENT.md#static-website) to publish a build directory and [Reverse Proxy](docs/DEPLOYMENT.md#reverse-proxy) for an existing HTTP service. Caddy serves both directly. Each release goes through explicit activation and HTTPS verification.

| Application type | CLI value | What Keelstead deploys |
|---|---|---|
| PHP | `php` | A prebuilt FrankenPHP image with verified PHP version, extensions, port and readiness path |
| Go | `go` | A Go HTTP service compiled in CI and packaged in a container, with a configurable port and health check |
| Static Website | `static` | HTML, CSS, JavaScript and assets served directly by Caddy from a versioned directory |
| Python | `python` | A Django, FastAPI, Flask or other HTTP project on schema 38 |
| Node.js | `node` | A digest-pinned HTTP service or server-rendered app on schema 26 |
| Docker Image | `docker` | A prebuilt HTTP service image with a configured port and health check |
| Reverse Proxy | `proxy` | A Caddy route to an existing upstream service |

Choose **Static Website** for plain HTML or an exported React, Vue, Nuxt or Flutter Web build. It needs no app container, listening port or database. Choose **Go** for a Go API, even when the frontend is a separate static site. The two can deploy and roll back independently.

## Deploy from CI

The [application templates](templates/ci) test Node.js 24 or 26, Go, or PHP 8.4 and 8.5, build a Linux image, check HTTP readiness and record the published digest. A separate deployment job uses an SSH grant bound to one site. Operators can inspect accepted requests with `keelstead ci history DOMAIN`. See the [setup guide](docs/CI-CD.md) and [independent operator walkthrough](docs/OPERATOR-CHECKLIST.md).

## Deployment milestones

The [first VPS demonstration](docs/milestones/v0.1.2.md#evidence-so-far) verified HTTPS, failed deployment handling, replacement and rollback with pinned NGINX images. The [v0.1.3](docs/milestones/v0.1.3.md) and [v0.1.4](docs/milestones/v0.1.4.md) exercises covered PHP, Go, PostgreSQL, static sites and proxy rollback. The [v0.1.6 test record](docs/milestones/v0.1.6.md) covers failed route recovery, interrupted migrations, uploads, memory limits, bridge isolation and HTTP redirects.

Start with the [CLI reference](docs/CLI.md), [CI/CD workflow](docs/CI-CD.md) and [v0.1 checklist](docs/milestones/v0.1.md). The [roadmap](docs/ROADMAP.md) covers later presets for Python, PHP-FPM and Docker Compose.

## Documentation

| Question | Document |
|---|---|
| How do I install Keelstead and confirm recovery? | [Installation](docs/INSTALLATION.md) |
| What can I test in the current build? | [v0.1.6 recovery tests](docs/milestones/v0.1.6.md) and [CI exercises](docs/milestones/v0.1.5.md) |
| How do I configure a site, run a command or retire it? | [CLI](docs/CLI.md) |
| How does a build reach the server? | [CI/CD](docs/CI-CD.md) |
| Who would use it and why switch? | [Product](docs/PRODUCT.md) |
| Which domains, package names, services and paths does Keelstead use? | [Naming conventions](docs/CONVENTIONS.md) |
| How do sites stay online when Keelstead is down? | [Architecture](docs/ARCHITECTURE.md) |
| How do we isolate sites and protect credentials? | [Security](docs/SECURITY.md) |
| What happens when a hotfix lands during staging? | [Deployment](docs/DEPLOYMENT.md) |
| How do we build Go services, select PHP versions and publish static files? | [Runtime management](docs/RUNTIME-MANAGEMENT.md) |
| Can we recover on a clean server? | [Backup and recovery](docs/BACKUP-RECOVERY.md) |
| How do we propose and test changes? | [Contributing](docs/CONTRIBUTING.md) |
| What should work first? | [v0.1 deployment engine](docs/milestones/v0.1.md) and [v0.2 staging and recovery](docs/milestones/v0.2.md) |

The [archive](docs/archive/README.md) preserves the research and earlier designs.

## Licensing

Copyright © 2026 Michael Tawiah Sowah and Keelstead contributors. All rights reserved except as granted under the applicable licenses.

| Material | Terms |
|---|---|
| Keelstead Core, API, CLI, Agent and Dashboard | [GNU Affero General Public License v3.0 only](LICENSE) (`AGPL-3.0-only`) |
| Original documentation, including this README and the guides in `docs/` | [Creative Commons Attribution 4.0 International](LICENSE-DOCS) (`CC-BY-4.0`) |
| [Composer](https://getcomposer.org), the unchanged file `composer.phar` in the release packages | [MIT](packaging/composer/LICENSE), © Nils Adermann, Jordi Boggiano. The libraries inside keep their own licenses. |
| [uv](https://docs.astral.sh/uv/), the unchanged program `uv` in the release packages | [MIT](packaging/uv/LICENSE), © Astral Software Inc. and OpenAI, or Apache-2.0. The libraries inside keep their own licenses. |
| [WP-CLI](https://wp-cli.org), the unchanged file `wp-cli.phar` in the release packages | [MIT](packaging/wp-cli/LICENSE), © WP-CLI Development Group. The libraries inside keep their own licenses. |
| Keelstead name, logo and official brand assets | All rights reserved. See the [trademark and branding policy](TRADEMARKS.md). |

When sharing the documentation, credit Michael Tawiah Sowah and Keelstead contributors. See the [attribution example and contribution terms](docs/CONTRIBUTING.md#licensing-contributions).

You can use Keelstead commercially. If you modify Keelstead and let users interact with that version over a network, [AGPL section 13](LICENSE) requires you to prominently offer those users the corresponding source for your version at no charge. Applications you host keep their own licenses. Third-party materials remain subject to their respective terms.
