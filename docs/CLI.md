# Keelstead CLI

[Roadmap](ROADMAP.md) · [CI/CD](CI-CD.md) · [Deployment](DEPLOYMENT.md) · [Security](SECURITY.md)

**v0.1.2** supports host setup, recovery, Docker deployment, HTTPS, rollback, live health, logs and lifecycle commands. See the [milestone](milestones/v0.1.2.md) for test coverage.

## Host setup

Read the [installation guide](INSTALLATION.md) before running the CLI as root on a fresh Ubuntu 24.04 LTS test host.

| Command | Behavior |
|---|---|
| `keelstead install --dry-run` | Print the proposed phases and check for conflicts without provisioning the host. |
| `keelstead install` | Review changes interactively, install dependencies, initialize state and run diagnostics. |
| `keelstead install --non-interactive --config install.yaml` | Apply the same phases using a public `recipient` and optional `recovery_dir`. |
| `keelstead init --recipient PUBLIC_KEY` | Initialize state separately and leave an encrypted export pending. Add `--recovery-dir /mnt/recovery` to write directly to protected mounted storage. |
| `keelstead init` | Prompt for a public recipient on a fresh terminal or retry existing host initialization. Preserve the key and server ID. |
| `keelstead recovery status` | Show pending download, confirmed download or mounted export status. |
| `keelstead recovery export` | Stream only the pending age ciphertext to redirected output. Run from a workstation over SSH without a pseudo-terminal. |
| `keelstead recovery confirm --sha256 CHECKSUM` | Compare the downloaded file's digest and clear the pending download on a match. |
| `keelstead doctor` | Check host paths and permissions, inventory, local key, recovery state, Docker Engine, Caddy and PostgreSQL. |
| `keelstead version` | Print the build version on the workstation or server. |

### Exit codes

| Code | Meaning |
|---|---|
| `0` | Success. Standalone `init` reports service failures separately from initialization. |
| `1` | Operation or readiness check failed. A service failure takes priority over a recovery warning in `doctor` and `install`. |
| `2` | Invalid command or arguments, or binary export to a terminal. |
| `3` | Recovery download awaiting confirmation. Follow the [workstation steps](INSTALLATION.md#4-download-and-confirm-recovery). |

## Site registration and preview

Complete recovery first. On a disposable test host, set `HELLO_IMAGE` to a fully qualified, lowercase registry and repository followed by `@sha256:` and 64 lowercase hexadecimal digits. The [walkthrough](milestones/v0.1.2.md#try-the-current-build) uses a synthetic reference. DNS and registry access are unnecessary for preview.

```bash
keelstead doctor
keelstead site create hello.example.com --type=docker --port=8080 --health=/health
keelstead site list
keelstead site status hello.example.com
keelstead site deploy hello.example.com --image="$HELLO_IMAGE" --dry-run
```

| Current command | Result |
|---|---|
| `site create DOMAIN --type=docker --port=PORT --health=PATH` | Save the site and creation job. Repeating the same request returns the original ID. Changing settings for a registered domain fails. The first creation upgrades the inventory to schema 2. |
| `site list` | Show domain, type, port, health path, revision, recorded state, observed container state and HTTP readiness. |
| `site status DOMAIN` | Show the active deployment, image, backend, live state, uptime, readiness and latest candidate details or failure. |
| `site deploy DOMAIN --image=IMAGE --dry-run` | Check the reference syntax, host state and services. Print the target platform and planned loopback binding. No image pull, candidate, port reservation, route or deployment job is created. |

Use an ASCII domain with at least two labels. Case and a final DNS dot are normalized. Supply an internal port from 1 through 65535 and an absolute HTTP path such as `/health`. Paths accept letters, digits, slashes, periods, underscores, hyphens and tildes. Queries, fragments, repeated slashes and dot segments are rejected.

All site commands require completed recovery. Preview and private launch also require all three services. The CLI rejects tags, unqualified names, missing digests and conflicting or omitted deployment modes with exit code `2`. The preview cannot verify actual image contents or application health.

## Private candidates

Use the [working AMD64 example](../README.md#launch-a-private-docker-site) or a trusted public image that supports the [current container restrictions](SECURITY.md#private-container-settings). The development CLI connects to the local Docker socket. Registry authentication and CI delegation are future work.

| Command | Result |
|---|---|
| `site authorize DOMAIN --repository=REGISTRY/PATH` | Bind the site to one exact repository as the host administrator. The first approval upgrades the inventory to schema 3. Repeating it is safe. Changing repositories is unsupported. |
| `site deploy DOMAIN --image=IMAGE --private` | Verify the repository, pull and inspect the pinned image, start one private instance and require HTTP 200. The optional `--expected-revision=0` guard defaults to zero. |
| `site discard DOMAIN --candidate=ID` | Remove the named current private container and bridge after verifying ownership. Keep the registration, cached image and history. |

Successful launches print a loopback URL reachable on the server. The current route and revision stay unchanged. Repeating a launch checks the existing candidate. Discard unfinished candidates by their exact ID before trying a different digest. Retry an interrupted cleanup at `removing` with `site discard`.

## Routing and rollback

Read the current revision and candidate ID with `site status`. First activation expects revision zero. For a replacement, supply the current `--expected-revision=N` to both `deploy --private` and `activate`. Stale requests fail before switching. The first activation fixes the site's visibility.

| Command | Behavior |
|---|---|
| `keelstead site activate DOMAIN --candidate=ID --local --expected-revision=N` | Serve a `.test` site on `127.0.0.1:8443` using the local Caddy CA. See the [tested example](../README.md#activate-local-https). |
| `keelstead site activate DOMAIN --candidate=ID --public --expected-revision=N` | Expose the application over public HTTPS for an owned hostname. See the [tested example](../README.md#activate-public-https). |
| `keelstead site rollback DOMAIN --expected-revision=N` | With two or more successful revisions and no open candidate, launch the preceding distinct digest as revision N+1. The registry must still supply the image. |
| `keelstead site reconcile` | Resume an interrupted start or stop, restore the last committed route, finish retirement or remove incomplete launches. Ready private candidates remain available. |

Public activation requires an owned hostname with correct DNS and external connectivity for [automatic HTTPS](https://caddyserver.com/docs/automatic-https). The CLI leaves DNS and firewall configuration to the operator. HTTP redirects are disabled. Verification connects locally to Caddy with the site's hostname and requires a trusted certificate, HTTP 200 and the expected revision header. Test external reachability independently.

If verification fails, the CLI restores the previous routes and keeps the candidate private for inspection. Unexpected Caddyfile edits block replacement. Resolve the discrepancy before retrying. After an interrupted switch, run `site reconcile` before changing candidates.

## Operate a site

Run these commands against a Docker site. Status and list observe the active container, or a ready private candidate before the first activation. `unknown` means Docker inspection failed. `missing` means Docker could not find the recorded ID. Readiness is one direct HTTP check on the verified loopback binding. It does not check public DNS or TLS.

| Command | Behavior |
|---|---|
| `keelstead site logs DOMAIN [--tail=100] [--follow]` | Show the latest candidate failure if recorded, then the selected container's stdout and stderr. Tail accepts 0–10000 lines. Ctrl+C ends follow mode. Run again after replacement to follow the new instance. |
| `keelstead site stop DOMAIN` | Disable forwarding, verify HTTPS 503, then stop the active container with a 15-second grace period. The container, revision and release remain recorded. |
| `keelstead site start DOMAIN` | Start the same container, check its binding and readiness, restore forwarding and verify HTTPS. |
| `keelstead site restart DOMAIN` | Launch a fresh instance at the active digest. Keep the original serving through readiness, switch and verify, then retire it. This needs registry access and advances the revision. |

Start, stop and restart accept `--expected-revision=N` with a positive revision. Omit it to target the current deployment under the writer lock. The first journaled start or stop upgrades inventory to schema 5. Repeating a successful start or stop is safe. Start a stopped site before activation, restart or rollback. Resolve open candidates before restarting. After an interruption run `keelstead site reconcile` and check status again.

Log filtering masks common sensitive fields and oversized lines. Treat application output as sensitive even after filtering. Historical container logs and Caddy logs are outside this command.

The remaining sections describe planned interfaces.

## Planned database commands

Database management follows in v0.1.3. PostgreSQL itself is installed during host setup.

| Command | Behavior |
|---|---|
| `keelstead database create SITE NAME` | Provision an isolated PostgreSQL database and restricted role for an eligible site. Store connection settings securely. |
| `keelstead database list` | List managed databases and their owning environments. |
| `keelstead database status SITE NAME` | Check availability and the assigned role's access. |

## Site creation and deployment

Use `keelstead site create SITE --type=TYPE` followed by `keelstead site deploy SITE` with one matching input. In v0.1, a site is addressed by its domain. Each type has a distinct set of valid options.

| Type | Creation options | Deployment input |
|---|---|---|
| `php` | Explicit `--port` and `--health` for FrankenPHP, optional `--database=postgresql` | `--image` with a verified PHP image reference |
| `go` | Explicit `--port` and `--health`, optional `--database=postgresql` | `--image` with the compiled Go service |
| `docker` | Explicit `--port` and `--health`, optional `--database=postgresql` | `--image` with a prebuilt HTTP service |
| `static` | Optional `--spa` for client-side routing | `--dir` pointing to the built files on the server |
| `proxy` | Optional `--health` path for an approved upstream | `--upstream` with the destination URL |

All container types require an image pinned by digest. The port is the container's internal HTTP port. Keelstead allocates a private host binding. The health path must be a read-only endpoint served by the application. Check for HTTP 200 within a bounded startup window before switching traffic. Reject invalid options before provisioning resources.

## Environment settings and secrets

```bash
keelstead site env set orders.example.com APP_ENV=production
keelstead site env set orders.example.com APP_KEY --secret
keelstead site env import orders.example.com --stdin < ./production.env
keelstead site env list orders.example.com
keelstead site env unset orders.example.com LEGACY_FLAG
```

Use `KEY=value` for non-sensitive settings only. The `--secret` form reads from a hidden prompt. Import reads literal key-value pairs from protected input, treats values as sensitive and rejects an invalid batch atomically. Never evaluate input as shell code. Listing shows names, revision and pending status with values masked.

Each change creates a pending configuration revision. Deploy or restart to apply it through readiness checks. Failure leaves the active configuration intact. A rollback that references a retired credential must stop for operator review.

## One-off application commands

```bash
keelstead site run orders.example.com -- php artisan about
keelstead site run orders.example.com --image="$ORDERS_IMAGE" --migration -- php artisan migrate --force
```

By default, run the active image and its active configuration. An explicit verified candidate digest selects that image and the pending settings, if any. This allows an initial migration before the web service can pass readiness. Pass arguments after `--` directly to a short-lived, restricted application container. Never execute them in a host shell. Return the process exit status and record the outcome without persisting sensitive arguments.

Only an authorized operator can request `--migration`. Confirm a recoverable backup for existing data, use the migration identity, serialize the operation and record the result. Never retry an uncertain migration automatically. The deployment-only CI identity cannot invoke `run`.

## Delete a site

`keelstead site delete SITE` previews the affected resources and requires confirmation of the target. Canceling leaves the site unchanged. Successful deletion retires the site and its route. Reusing the domain must never attach retained data to a new site automatically.

| Resource | Default result |
|---|---|
| Public route, running containers and scheduled work | Remove or stop after confirmation |
| Managed database, uploads and persistent storage | Retain under the original site ID with application access disabled |
| Backups and retained releases | Preserve under existing retention rules |
| Deployment history and audit events | Archive |
| Application secrets | Retain encrypted and inactive |
| External proxy destination | Leave untouched |

Permanent removal is a separate, explicitly confirmed operation outside the v0.1 delete command.

## Later commands

The [v0.2 milestone](milestones/v0.2.md) adds `keelstead site clone`, `keelstead site promote`, `keelstead site backup` and `keelstead site restore`. See [promotion](DEPLOYMENT.md) and [recovery](BACKUP-RECOVERY.md) for their proposed workflows.
