# Keelstead CLI

[Roadmap](ROADMAP.md) · [CI/CD](CI-CD.md) · [Deployment](DEPLOYMENT.md) · [Security](SECURITY.md)

**v0.1.1 development build.** Only `version`, `init` and `doctor` are implemented. Site, database and CI deployment commands below describe later checkpoints.

## Host setup

Build on a development machine with Go 1.26.3 or newer. Set `GOARCH=arm64` instead for an ARM64 server.

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o bin/keelstead-linux-amd64 ./cmd/keelstead
```

Transfer the matching binary to a disposable Ubuntu 24.04 LTS host. Install Docker Engine, native Caddy and PostgreSQL separately. Keelstead checks those services and leaves their configuration alone.

Prepare [recovery storage](SECURITY.md#v01-secret-storage-and-recovery) first. Use one public age recipient and a root-owned directory with mode `0700` on an independent, writable off-server filesystem. Keep the private identity off the host. Verify the mount and its persistence yourself. Use its absolute path without symlinks.

Run these commands on the server, adjusting the binary name for the target architecture. An interactive first run prompts for the public recipient and directory.

```bash
sudo install -m 0755 ./keelstead-linux-amd64 /usr/local/bin/keelstead
keelstead version
sudo keelstead init
sudo keelstead doctor
```

For unattended initialization, set `AGE_RECIPIENT` to the public key and supply both options.

```bash
sudo keelstead init --recipient "$AGE_RECIPIENT" --recovery-dir /mnt/recovery
```

Initialization prints the server ID and the encrypted export path. After an interruption, remount the same storage and repeat `sudo keelstead init`. A completed installation verifies its existing identity and key even with the recovery volume disconnected. Changing either recovery option is refused.

| Exit code | Meaning |
|---|---|
| `0` | Command succeeded. For `init` this means inventory and recovery succeeded. Service failures appear as warnings and require attention before deployment. |
| `1` | Initialization failed or a required `doctor` check failed. |
| `2` | Invalid command or arguments. |

Use `doctor` for readiness checks. It reads the inventory, verifies the local key against an encrypted record, queries the local Docker daemon, checks the Caddy systemd unit and probes PostgreSQL over its Unix socket. Verify off-host recovery separately. Site routing checks follow in v0.1.2.

## Planned first deployment

Start with a prebuilt HTTP service. Point the domain at the test server and supply `HELLO_IMAGE` as a complete registry reference ending in `@sha256:` followed by 64 hexadecimal digits. The sample service must listen on port 8080 and return HTTP 200 on `/health`. During initialization, choose a protected off-server recovery destination when prompted.

```bash
keelstead init
keelstead doctor
keelstead site create hello.example.com --type=docker --port=8080 --health=/health
keelstead site deploy hello.example.com --image="$HELLO_IMAGE"
keelstead site status hello.example.com
keelstead site logs hello.example.com
```

Creation records the site. The first successful deployment activates the public HTTPS route. To test failure handling, deploy a second image that fails readiness. The command must return a nonzero status and the first release must keep serving. Explicit rollback requires a previous successful release.

## Host and database commands

The CLI location is `/usr/local/bin/keelstead`. See [host paths](CONVENTIONS.md#host-paths) for the configuration file, inventory and site storage used by `keelstead init`. Database commands are planned for v0.1.3.

| Command | Behavior |
|---|---|
| `keelstead init` | Initialize local state and [key recovery](SECURITY.md). Report service readiness. Repeated runs preserve the inventory and key. |
| `keelstead version` | Show the installed Keelstead version. |
| `keelstead doctor` | Report service readiness, host paths, permissions and local key verification without changing state or printing credentials. |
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

## Operate a site

| Command | Behavior |
|---|---|
| `keelstead site list` | List sites, types, active revisions and status. |
| `keelstead site status SITE` | Show active and pending configuration revisions, release identity, last job, health and failure reason. |
| `keelstead site logs SITE` | Show redacted deployment events and application or Caddy logs. |
| `keelstead site stop SITE` | Disable the route and stop any managed application processes. Preserve data and release history. |
| `keelstead site start SITE` | Reactivate the last successful release after readiness checks. |
| `keelstead site restart SITE` | Replace the running container using the active image and latest settings. Keep the old instance serving until the candidate passes. |
| `keelstead site rollback SITE` | Revert to the previous successful deployment if its configuration and schema are compatible. Record a new revision and preserve current data. |

Start and stop affect only the managed route for static and proxy sites. Restart, environment settings and one-off commands require a container-backed site.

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
