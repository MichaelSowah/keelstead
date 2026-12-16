# Deploying and promoting releases with Keelstead

[Roadmap](ROADMAP.md) · [CLI](CLI.md) · [CI/CD](CI-CD.md) · [Runtime selection](RUNTIME-MANAGEMENT.md) · [Recovery](BACKUP-RECOVERY.md)

A release identifies the immutable artifact. A deployment records where, when and with what environment configuration the release ran. The same artifact can pass through staging and production without carrying staging values with it.

## Current development build

The [v0.1.3 CLI](CLI.md#private-candidates) registers PHP, Go and Docker Image sites and previews a digest-pinned deployment with `--dry-run`. A private deployment requires a separate repository approval. Under the inventory writer lock, `--private` rechecks host readiness and the current active revision. It journals intent, pulls the digest, verifies the image and starts a container on a dedicated bridge. It checks Docker's actual image ID, labels and loopback mapping before and after the HTTP probe. The deployment has a five-minute deadline. Activation is a separate [explicit operation](CLI.md#routing-and-rollback).

The private readiness probe accepts an allocated loopback port and the registered HTTP path. It sends the site's Host header, expects HTTP 200, ignores proxy environment settings and refuses redirects. Each attempt has two seconds, with a 250 ms pause between attempts and a 30 second overall limit. A shorter caller deadline takes precedence. A failed initial launch triggers a separate 30-second cleanup attempt. A failed recheck of an existing ready candidate leaves that instance in place for inspection.

## Switching traffic

The CLI renders the committed routes and proposed change under a single writer lock. For a new hostname it checks the existing startup file, backs it up at `/var/lib/keelstead/Caddyfile.previous`, validates the new configuration as Caddy, atomically replaces the file and reloads. A reload can interrupt new TLS handshakes.

For an existing hostname Caddy uses the filename `/etc/caddy/keelstead/DOMAIN/PORT-REVISION.live` to select the backend and revision header. Keelstead checks the previous filename and switches both values in one rename without reloading Caddy. Removing the file disables forwarding. Keep these directories under Keelstead's control.

Verification checks the certificate chain, hostname, HTTP 200, response revision and Docker binding. Only then does SQLite advance the revision. The old instance receives a graceful stop request with a 15-second deadline before removal. If interrupted, run `keelstead site reconcile` to restore the committed target or finish cleanup.

The candidate port is written into Docker's saved configuration. Port conflicts during startup abort the candidate. A local activation uses the Caddy CA and loopback port 8443 for a `.test` name. Public activation uses the hostname and port 443. DNS, public issuance and external reachability need separate verification. Public and local visibility cannot be interchanged during replacement.

A rollback pulls the preceding distinct release digest and follows the same checks as a new launch. It preserves the revision history. The following CI and multi-runtime workflows describe later work.

## Build once

For container deployments, use CI to compile a Go executable or package a PHP app with its locked dependencies, runtime and extensions. Resolve a supplied Docker image by digest. For static sites, capture the built files and their manifest. For a reverse proxy, version the approved route and validate the destination. Never rebuild a tested release during promotion.

A PHP image release might look like this.

```yaml
release_id: "<unique release ID>"
image: registry.example.com/team/api
digest: "sha256:<full verified digest>"
platform: linux/amd64
git_commit: "<source revision>"
php_version: "8.5"
runtime: frankenphp
```

Inject environment settings at startup. Generate [Laravel's configuration cache](https://laravel.com/docs/13.x/configuration) only after loading the target environment. [Vite replaces build-time variables](https://vite.dev/guide/env-and-mode). Use relative URLs or a public runtime configuration file for environment-dependent browser values. Never put credentials in public configuration.

## Deploying with the CLI

Complete [installation and recovery](INSTALLATION.md) first. Set the image variables to registry references pinned by digest from your build. These examples assume a new site, public DNS pointing at the server and an operator who intends to publish it. Inspect each candidate before running `activate`. For private testing, use a `.test` name and [local activation](../README.md#activate-local-https). The restricted CI handoff is planned for v0.1.5.

### Common container behavior

Specify the internal HTTP port and readiness path when creating any container site. The endpoint should return HTTP 200 only when the application can serve traffic. Keelstead tests the candidate privately, switches Caddy, verifies the public route and drains the previous instance. A failed candidate leaves the prior route serving. First-deploy failures leave the route inactive.

Changes to site settings stay pending until the next deployment or restart. For one-off commands, migration privileges, rollback and data retention, see the [CLI contract](CLI.md).

### PHP with FrankenPHP

```bash
keelstead site create orders.example.com --type=php --port=8080 --health=/health --database=postgresql
keelstead site env set orders.example.com APP_ENV=production
keelstead site authorize orders.example.com --repository="${ORDERS_IMAGE%@*}"
keelstead site deploy orders.example.com --image="$ORDERS_IMAGE" --private
keelstead site status orders.example.com
CANDIDATE=$(keelstead site status orders.example.com | awk '/^Candidate:/ {print $2}')
keelstead site activate orders.example.com --candidate="$CANDIDATE" --public --expected-revision=0
```

Build the selected PHP version into the image. Configure the app to read [PostgreSQL settings](CLI.md#database-commands). If readiness needs tables, run an approved [migration](CLI.md#one-off-application-commands) before private deployment. The example assumes a FrankenPHP image configured for HTTP on port 8080 with an application readiness handler at `/health`. These are example settings. Use the values the image actually serves.

### Go HTTP service

```bash
keelstead site create api.example.com --type=go --port=8080 --health=/health --database=postgresql
keelstead site authorize api.example.com --repository="${API_IMAGE%@*}"
keelstead site deploy api.example.com --image="$API_IMAGE" --private
keelstead site status api.example.com
CANDIDATE=$(keelstead site status api.example.com | awk '/^Candidate:/ {print $2}')
keelstead site activate api.example.com --candidate="$CANDIDATE" --public --expected-revision=0
```

The planned Go CI template resolves the source revision, compiler and main package before publishing. Verify the image platform and service contract on the host. Failed tests stop publication. Failed readiness prevents activation.

### Static Website (planned for v0.1.4)

```bash
keelstead site create www.example.com --type=static
keelstead site deploy www.example.com --dir=./dist
keelstead site create app.example.com --type=static --spa
keelstead site deploy app.example.com --dir=./build/web
```

Prepare each release in a fresh directory. Check its manifest, index and representative assets before changing the Caddy root. Never overwrite live files in place. After switching, verify the public paths. On failure, switch back to the prior directory. No application image, port or database is required.

### Docker Image

```bash
keelstead site create service.example.com --type=docker --port=8080 --health=/ready
keelstead site authorize service.example.com --repository="${SERVICE_IMAGE%@*}"
keelstead site deploy service.example.com --image="$SERVICE_IMAGE" --private
keelstead site status service.example.com
CANDIDATE=$(keelstead site status service.example.com | awk '/^Candidate:/ {print $2}')
keelstead site activate service.example.com --candidate="$CANDIDATE" --public --expected-revision=0
```

### Reverse Proxy (planned for v0.1.4)

```bash
keelstead site create proxy.example.com --type=proxy
keelstead site deploy proxy.example.com --upstream=https://origin.example.com
```

The proxy path manages the route only. Restoring a route cannot revert the service running at its destination.

## Proposed v0.2 promotion workflow

Continue with the PHP 8.4 site created above. Build a PHP 8.5 image in CI and supply its digest as `ORDERS_PHP85_IMAGE`. Staging uses a separate configuration. Promotion reuses the tested digest with production settings.

```bash
keelstead site clone orders.example.com staging.example.com
keelstead site deploy staging.example.com --image="$ORDERS_PHP85_IMAGE"
keelstead site status staging.example.com
keelstead site logs staging.example.com
keelstead site promote staging.example.com --to=orders.example.com
```

Apply these steps to each application type. Skip database, migration, worker and scheduler steps when the site has none. For a proxy, require a separate approved test upstream before activating staging. Promote a tested routing policy with the production target explicitly validated for that environment.

1. **Clone.** Capture the source deployment revision, artifact digest and configuration revision. Provision a restricted route and isolate all assigned resources. Use fixtures or sanitized data. Disable live callbacks, payments, email and scheduled work. Verify isolation before admitting testers.
2. **Test.** Exercise the relevant checks, such as a Go API request, PHP migration, static asset and deep link, container probe or proxy response. Record the exact digest and result. A different candidate invalidates that result.
3. **Check production.** Acquire the production operation lock and compare the live deployment and configuration revisions with the recorded baseline. Hold the lock through activation. If a hotfix or configuration change landed, stop before backups or migrations. Preserve staging, reconcile the changes and retest against a fresh baseline.
4. **Protect data.** Confirm a usable recovery point. For a schema change, verify migration history, take a pre-migration backup, run any outstanding approved migration once and record its outcome. Do not repeat a completed one-off migration. Old web and worker processes must tolerate the expanded schema. Defer column removal and incompatible changes until the rollback window closes. Plan separate maintenance for incompatible changes.
5. **Check readiness.** Verify the candidate with production settings, using an HTTP probe, file manifest and path checks, or approved upstream check as appropriate. Keep candidate schedules disabled. A failed candidate leaves the previous route intact.
6. **Switch ownership.** For sites with background work, stop the old scheduler and confirm it released ownership. Drain outgoing workers with a deadline. Switch the Caddy backend, document root or proxy route. Start any compatible workers and grant a single scheduler lease where required. If takeover fails, restore the prior route and process ownership when compatible. Record missed work for reconciliation.
7. **Verify.** Check the public route and active revision. Where applicable, verify workers, scheduler and a production record created after cloning. Commit the resulting deployment revision and retain the previous release and configuration for rollback.

## Failure rules

| Event | Operator-visible outcome |
|---|---|
| Staging came from revision 10, production is now 12 | Block promotion even if both revisions use the same image. Show the conflicting revision and require a refreshed baseline. |
| Migration result is uncertain | Pause and reconcile migration history before retrying. Keep the old compatible app available. |
| Reload or health check fails | Keep or restore the last healthy routes and verify actual traffic. |
| Process stops mid-switch | Compare the job journal with Caddy's active backend or file root, the recorded revision and any running processes. Resume safely or pause with an explicit recovery action. |
| Rollback requested | Check schema compatibility where applicable. Restore the prior image, static root or route. Preserve current uploads and database contents. Record a new deployment revision. |

A database restore is a separate operation with a named recovery point and destination. See the [restore procedure](BACKUP-RECOVERY.md).
