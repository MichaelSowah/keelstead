# Keelstead architecture

[Roadmap](ROADMAP.md) · [Deployment](DEPLOYMENT.md) · [Security](SECURITY.md)

## One server first

Keep site traffic independent of the management software. If Keelstead is offline, management operations can wait. Existing traffic, database access and supervised application processes must continue.

```text
Visitors ── HTTPS ── Caddy ┬── loopback ─── Go / PHP / Docker HTTP service
                          ├── file server ─ static release directory
                          └── proxy ─────── approved upstream
Testers  ── HTTPS ── Caddy ── restricted staging route for the same type

CI deploy job ── restricted SSH request ──┐
Operator ─────── local CLI ──────────────┴── shared Go packages
                                                ├── SQLite inventory and job journal
                                                ├── Docker Engine and site storage
                                                ├── Caddy configuration
                                                ├── Native PostgreSQL
                                                └── systemd timers and off-site backups
```

The [installer](INSTALLATION.md) configures Docker Engine, Caddy and PostgreSQL 16 on Ubuntu 24.04 LTS. The development CLI captures [encrypted backups](BACKUP-RECOVERY.md#encrypted-backups) under the inventory writer lock, then releases it before optional HTTPS transfer. Systemd timers invoke the same CLI with immutable server and environment IDs. Keelstead is written in Go. Each hosted Go service gets its own application identity, build, resources and route.

## Application types and serving modes

Use three deployment mechanisms for five application types. The container engine handles PHP, Go and Docker Image through one operation. The static publisher selects a versioned directory. The proxy handler selects an approved upstream. All three share inventory, operation locks, routing, release history and recovery.

### Shared container engine

The [v0.1.6 implementation](milestones/v0.1.6.md) supports private candidates, HTTPS activation, rollback and [lifecycle operations](CLI.md#operate-a-site). `internal/site` validates the HTTP contract and probes the application. `internal/host` checks the server and orchestrates jobs. `internal/inventory` persists sites, approvals, releases and attempts. `internal/engine` uses the [Docker Go SDK](https://docs.docker.com/reference/api/engine/sdk/) over the local socket. The following steps describe the target activation sequence.

1. Accept a site, approved image reference pinned by digest and configuration revision. Use the [CI/CD handoff](CI-CD.md) or [local CLI](CLI.md). No source checkout, compilation or CI credentials are required on the VPS.
2. Validate type-specific metadata and architecture. Start a restricted candidate with the selected environment, resource limits and a distinct loopback binding.
3. Probe its configured internal HTTP port and readiness path, then switch Caddy and verify the public response. Keep the previous release available until verification succeeds.
4. Record the new revision and drain the old instance. A failed switch reinstates the prior route and leaves data intact. Use the same activation sequence for rollback.

### Application-specific preparation

| Application type | Preparation | Activation and rollback |
|---|---|---|
| PHP (`php`) | CI packages PHP, dependencies and extensions into a FrankenPHP image. | Validate the delivered runtime and use the shared engine with the configured port and health path. |
| Go (`go`) | Compile the module's selected main package in CI. Package the binary and runtime dependencies into a Linux image. | Start an independent service, probe its configured HTTP path and switch the backend. Drain the old process. |
| Docker Image (`docker`) | Resolve the supplied image for the server architecture. | Use the same container lifecycle with operator-specified settings. |
| Static Website (`static`) | Validate a built file tree, record its digest and stage a read-only directory. | Point Caddy at the verified directory. Roll back by selecting the previous directory. |
| Reverse Proxy (`proxy`) | Validate the upstream and route policy. | Switch to the healthy destination or reinstate the previous route. The upstream remains externally managed. |

Only container-backed types allocate application ports and containers. Provision database access, persistent uploads and background processes only when requested. Static and proxy status checks reach the active route through local TLS. Caddy log integration remains future work. Keep all release artifacts available until their rollback and backup references expire.

The [earlier runtime comparison](archive/native-first-hosting-panel.md) explains Docker Desktop, Docker Engine, container images and a fully native alternative. The first deployment uses the Docker Go SDK. Keep Docker-specific types inside its implementation. Additional runtime providers can wait for a concrete use case.

## Process boundaries

| Stage | Design |
|---|---|
| v0.1–v0.2 | The local `keelstead` CLI invokes shared Go packages. A deployment-only SSH request calls the same validated operation. Limit privileged actions to host management. Run one-off commands in short-lived application containers. Timers invoke the same operations in v0.2. |
| [v0.3.1 development](JOBS.md) | The CLI explicitly submits typed jobs to `keelstead-agent` over a restricted Unix socket. The minimal Go agent executes jobs locally using shared host operations. The existing writer lock also protects direct CLI recovery. |
| [v0.3.4 Step D](milestones/v0.3.4-step-d.md) | Caddy serves opt-in loopback HTTPS and passes HTTP over a Unix socket to `keelstead-api`. The unprivileged service has no IP networking. The agent owns authentication, audit and idempotency in queue schema 4. Password hashing runs in a separate one-shot service. The agent checks the session before an environment or job read and again before returning data. Only named response fields cross the socket. |
| [v0.3.5 Step A](milestones/v0.3.5-step-a.md) | Add the static Vue dashboard to the management listener introduced in v0.3.4. Keep `/api/v1/` on the same origin. Remote operators use an SSH tunnel. |
| v1.x | A controller can coordinate multiple hosts. Hosts retain the last working configuration. Define ownership, conflict resolution and offline behavior before introducing remote writes. |

Use one writer for each resource change. Local CLI, timer and API actions must share locking, validation and job history. Verify permissions through the [security model](SECURITY.md).

### Dashboard delivery

**Vue 3 + Nuxt UI + Vite** powers the dashboard shell. Use build-time Nuxt UI component resolution and generated CSS. The [browser test](milestones/v0.3.5-browser.md) found that the runtime installer injects styles blocked by the policy. Generate [Vite's static output](https://vite.dev/guide/static-deploy.html) on the build machine. The [release build](milestones/v0.3.5.md#build-and-release) requires verified assets. Default Go builds need no Node.js or generated files. The dashboard runs in the browser without Nitro, server-side rendering or a Node.js process on the VPS.

```text
Operator browser → SSH tunnel → loopback Caddy → HTTP Unix socket → keelstead-api
                                            Dashboard and assets ← embedded files
                                                /api/v1/ requests → restricted socket
                                                                            ↓
Local CLI ──────────────────────────────────────→ root-only agent.sock → keelstead-agent
```

The [delivery design](milestones/v0.3.5.md#delivery-and-isolation) embeds the verified static build in `keelstead-api`. Keep this listener separate from customer routes. Serve the application shell only for known dashboard navigation paths. Missing assets return 404 and API errors keep their status and JSON response. Deliver no secrets in the bundle. [Node.js hosting](RUNTIME-MANAGEMENT.md#nodejs-hosting) is independent of the dashboard.

### Concurrent backups

The [coordinator](../internal/host/admission.go) keeps locked tickets under the private data directory in `.admission/`. A standalone backup holds the backup slot and snapshots SQLite and shared configuration under the writer. The [capture owner](../internal/host/reservations.go) publishes its reserved environment IDs and domains before releasing the writer. The directory lock serializes ticket scans, reservation changes, rollback signals and ticket removal. Process exit drops ownership. The next scan removes an abandoned ticket. Restore changes the local `restore.epoch` so older direct waiters cannot act on the replacement inventory.

Before committing a command, migration, power or route journal entry, the [inventory](../internal/inventory/store.go) publishes its job UUID on the active writer ticket. [Rollback preflight](../internal/host/preemption.go) can wait only when that exact entry has a live owner. Process exit drops the ticket lock. A different writer on the same site cannot claim the old entry. Rollback requires a settled journal before requesting backup cancellation and checks settlement again under the writer. No ticket data enters the backup or changes the inventory schema.

The [copy](../internal/host/snapshot.go) reads its private inventory, releases each completed site, and briefly takes the physical writer for scratch creation and publication. This path bypasses ordinary waiters that can depend on the capture itself. Publication checks the capture owner and host identity. Reconcile skips live reservations and the active request journal. Queue state and tickets stay out of the archive. A promotion keeps the writer throughout its own safety backup and takes no standalone slot.

The [promotion decision](../internal/host/safety.go) uses the ticket directory lock for cross-process rollback requests and a [per-execution mutex](../internal/agent/promotion.go) for submissions to the same agent. The writer is already held. The decision serializes the final cancellation check with the journal commit. A queued cancellation records a terminal outcome. Otherwise `site.promote.intent` links the first planned action to the verified archive UUID before a migration, static copy or candidate starts. A crash with only that intent requires review if the terminal asked for the promotion. One from the dashboard is recovered when the agent starts: what is left of it is removed, and the job fails if the journal proves that nothing switched.

### Queued work and recovery

The [local agent](JOBS.md) separates the durable request queue from the inventory's operation journals. The queue records intent, priority and cancellation. The journals and observed system state establish what happened. A CLI disconnect leaves the submitted job observable.

The agent commits `running` to `queue.db` under the host writer lock. Schema 23 records the request in `request_journal`. Schema 24 stores a keyed input fingerprint alongside it. Before accepting a missing queue ID, the agent checks this record for a matching outcome, even if the live revision has changed. Each related `jobs.request_id` is committed with its operation row, and each backup attempt carries the same UUID. The agent commits the inventory outcome before acknowledging it in the queue. There is no cross-database transaction. Restart recovers a final result from the journal or checks the linked route commit and places a review hold on the affected environments. A committed change with incomplete follow-up returns `switched` and the new revision. Only requests that never crossed the running boundary are eligible for dispatch again.

The most recent initialization or [host restore](../internal/host/restore.go) journal UUID identifies the inventory. A [single-site import](../internal/host/import.go) replaces the file with an extended snapshot of the same inventory. Existing site identities, holds and queued bindings survive. For compatibility, an older binding to a site import UUID is valid only if that import follows the current host identity in the journal. Recheck server, environment, configuration and revision before execution. Host restore invalidates old work. Never import runnable requests from a backup. See [holds after restore](JOBS.md#holds-after-restore).

The queue uses its own [SQLite user version](https://www.sqlite.org/pragma.html#pragma_user_version). Under the singleton lock, the agent reads that version before changing journal mode, running migrations or recovering interrupted work. Version 0 covers new and unversioned files. Version 2 replaces the single-executor index with a unique index per operation class. The agent upgrades schema 0 or 1 transactionally and recovers both running requests independently. Version 3 introduced operator accounts and audit. Version 4 stores browser backup keys as keyed digests, keeps actor and terminal results through job pruning, and orders revocation against dispatch. Drain versions 2 and 3 before upgrade. A newer schema stops startup. The inventory and socket protocol evolve independently.

## Host layout

Use the [standard host paths](CONVENTIONS.md#host-paths). The CLI checks the generated server ID and key version in `/etc/keelstead/keelstead.yaml` against the inventory in `/var/lib/keelstead/keelstead.db`. Keep temporary sockets under `/run/keelstead/` so they can be recreated after a reboot.

Separate site files under `/srv/keelstead/sites/` by stable site and environment IDs. Public builds use `/srv/keelstead-public/SITE_ID/DIGEST/public/` so Caddy can read them while private directories remain mode `0700`. The adjacent manifest lists file paths, sizes and SHA-256 hashes. The release digest covers the serialized manifest. For a proxy, the digest covers the origin URL, pinned address and health path. Changing a domain leaves storage in place. Keep writable uploads separate from read-only release files so rolling back a release preserves new uploads.

## State model

Before SQLite exists, the installer persists the current phase and public recovery settings in a private JSON journal. A directory lock serializes provisioners. A repeat invocation resumes the recorded phase or skips provisioning when complete. Host diagnostics and recovery readiness are checked separately.

The first SQLite schema covers one server, its initialization job and encrypted records. The CLI takes an exclusive writer lock on the inventory directory. The job advances from `planned` to `exporting`. An export to mounted storage goes directly to `complete` after verification. A download goes through `awaiting_confirmation` until the operator supplies a matching checksum. A retry resumes the unfinished job with the same IDs. See [key recovery](SECURITY.md#what-initialization-writes) for the export sequence.

For a new Docker Image site on an empty host, the first `site create` transaction creates the `sites` table, sets `user_version` to 2, registers the site with a server foreign key and writes a completed `site.create` job. A failed transaction rolls back all four changes. Site queries and previews use a read-only connection. The first `site authorize` transaction adds site policies, immutable releases and private candidates in schema 3. The first activation adds a route journal in schema 4. The first start or stop job adds the stopped flag in schema 5. PHP and Go registration and the new application operations can apply multiple migrations in one transaction. Schema 6 adds presets and runtime evidence, 7 adds encrypted configuration revisions, 8 adds managed databases and 9 adds retirement records. Existing Docker Image sites retain their preset. Schema 10 stores the five types directly and makes container ports optional. It adds SPA mode, per-site origin approvals and verified route artifacts tied to candidate jobs. Schema 11 links an accepted CI candidate to a deployment key fingerprint and fixed visibility in the same transaction. `ci history` joins these records to the latest route attempt. The v0.1.6 CLI reads versions 1–16. A new container launch or policy change can upgrade the entire inventory. Schema 12 maps each existing target to a production environment, 13 enables uploads, 14 adds memory limits, 15 records migration identity and 16 records each deployment's Docker image ID. The v0.1.5 CLI reads versions 1–11. The v0.1.4 CLI accepts versions 1–10. The v0.1.3 CLI accepts versions 1–9. The v0.1.2 CLI reads versions 1 through 5. The v0.1.1a binary accepts version 1 only.

The `v0.3.4-rc.1` CLI and agent read schemas 1–25. Both refuse schema 26 even for read-only access. The v0.3.6 Step A CLI and agent read through 26. The [inventory upgrade](CLI.md#inventory-schema-26) applies the [schema 26 rebuild](../internal/inventory/node_schema.go) from 25 under exclusive admission. It extends the sites type constraint with `node` while preserving the worker threshold, queue schema and existing rows. Runtime activation is a later step. The [explicit worker upgrade](CLI.md#worker-inventory-upgrade) writes schema 25. The first queued operation on older inventories can advance them to 24. The `v0.3.2-dev.7` CLI reads through 24. The `v0.2.2-dev` CLI reads schemas 1–22. Ordinary deployments still target 16. [Clone preparation](CLI.md#prepare-a-staging-copy) writes `clone_baselines` in schema 17. The first allocation advances the inventory to 18. It rechecks the committed source, creates a staging UUID linked to the production application, and binds the saved baseline in one transaction. A failed allocation transaction leaves the old inventory intact. The migration preserves earlier environment IDs, migration records and baselines. Only live environments occupy a staging slot.

In [schema 25](../internal/inventory/worker_groups.go), `worker_groups` stores desired commands and `worker_replicas` identifies slots and their observed containers. A migrated group starts with its old generation UUID as its stable ID. The scheduler has a separate primary key per environment. The `processes` view exposes each slot and the single scheduler for runtime checks. Backup and restore read group definitions directly. Reconciliation verifies the site and role labels, generation, active deployment and container identity. A renamed or extra worker blocks replacement. A confirmed missing or drained legacy worker gives way to the group and slot name.

[Private recovery](BACKUP-RECOVERY.md#fresh-server-drill) advances a private inventory copy to at least schema 22. `restored_sites` ties each recovered ID to the original domain, server and backup. `suspended_processes` keeps process definitions outside the active scheduler view. Keelstead authenticates the source records, replaces the server proof and seals settings and database passwords with the target key. Deployment IDs survive, while active Docker IDs, ports and routes come from the target. A pending marker blocks normal operations during provisioning. Verified local routes precede atomic inventory replacement. This is a one-way import into a disposable host. A failure after provisioning begins requires a clean target.

[Single-site recovery](BACKUP-RECOVERY.md#restore-a-site-without-overwriting-production) builds a private copy of the target inventory, imports the active release into a new identity and publishes the inventory before deploying the recovered site locally. [Public cutover](BACKUP-RECOVERY.md#public-cutover) uses the route journal to switch to the saved production hostname and clear recovery status together after HTTPS verification. Worker and scheduler activation stay separate.

Container allocation runs under the same writer lock. A managed database gets a fresh staging database and roles. Enabled uploads get a separate directory keyed by application and environment UUID. A provisioning retry reuses the recorded identities. Stage settings and database credentials are encrypted under the staging UUID and label. Earlier records can still be read under the legacy label for that exact UUID. Staging never reads production credentials.

A [private container launch](CLI.md#preview-a-container-site) checks the approved repository and baseline before starting the production digest with staging settings. It shares the normal candidate journal, health checks and cleanup. PHP and Go run the same runtime checks as production. The stage has its own [outbound policy](SECURITY.md#staging-visibility) and activation history. Its revision advances independently of production.

A [staging proxy](CLI.md#preview-a-reverse-proxy) uses its own approved test origin. Approval, preparation, activation and rollback recheck the source and enforce separate URLs and pinned addresses across non-retired environments. Routes continue to serve the last approved pin if the production baseline changes.

Application processes receive [managed staging controls](CLI.md#staging-integration-controls). Web and one-off commands share the same environment builder and Docker configuration checks. Browser restrictions apply to every preview type. The next route change recognizes the exact previous managed Caddyfile and installs preview headers. Manual edits still stop the switch.

Static file copying follows allocation under the same host lock. The CLI verifies the original manifest, copies files under the staging UUID and checks the digest and index hash before recording a private candidate. A failed copy leaves a registered stage without a route. An operator can retry against the same baseline. The separate local activation verifies HTTPS before committing the route. Retirement records the old environment and baseline as retired and releases the staging slot.

The private job advances through `pulling`, `creating`, `starting`, `probing` and `ready`. A release is identified by repository digest and Linux platform. A candidate records the local Docker image ID for ownership checks. A verified pull on a different store may resolve to a new local ID without changing historical deployments. The job ID also identifies the candidate and its Docker resources. Cleanup records `removing` before any removal, then `failed` or `discarded`. A private launch leaves the active revision unchanged. The table below describes the full target model. In [v0.1.6](milestones/v0.1.6.md), each `sites.id` remains the target UUID for settings, credentials, CI grants, databases, jobs and routes. `environments.application_id` groups targets under the original production UUID. Production keeps the same UUID in both fields. A sibling has its own target UUID and hostname. This preserves the existing authenticated secret scope, which includes the target UUID. Sibling registration is internal. Private cloning stays in v0.2.

The first [promotion](CLI.md#promote-a-tested-release) candidate ensures at least schema 19 in the transaction creating that candidate. The `promotions` table binds its ID to a baseline, staging deployment and revision, pre-switch backup, confirmation and schema policy. Route jobs use `site.promote`. A promotion candidate cannot be activated by an ordinary command after an interruption. The writer lock spans the checks, backup, migrations, preparation, route switch and verification.

Schema 20 stores one [production worker](CLI.md#production-processes) command per environment with a generation UUID, grace period, desired state and drain marker. The writer records intent before Docker operations. A stable name and verified server, environment, role, generation, deployment and image identity protect retries. Keelstead requests SIGTERM with no forced Docker stop deadline, bounds its own wait, and removes only the verified stopped container. Before a route commit, recovery uses the previous deployment. After commit it uses the new one. The same policy applies to CI, promotion, restart and rollback. A failed background start can be repaired independently of route cleanup.

Schema 21 adds the scheduler role and a `scheduler_owners` view. The unique committed revision determines the only eligible deployment per production environment. Draining, stopped, retired and disabled schedulers have no eligible owner. Under the host writer lock, Keelstead checks the stable Docker name and lists scheduler labels, including renamed and stopped containers. It refuses conflicting identities. The old scheduler exits before the worker drains. Only after a verified route commit does the replacement start, following the worker. This single-host guarantee excludes application-internal timers and external cron jobs. Operator-managed failover requires fencing the old server first.

With schema 25 the host writer records all targeted drain flags in one SQLite transaction before the first signal. A failed scheduler stop restores the flags of unsignalled workers and preserves their bindings. Worker drains run concurrently. Successful exits clear individual bindings. Each start sees the latest sibling identities. After the shared observation window Keelstead verifies each wanted worker again before starting the single scheduler. Worker readiness controls scheduler startup. Scaling and reconciliation report unhealthy workers while preserving a scheduler already running on the committed release. Pending drains and disables still run. An outstanding surplus drain stays visible while other slots recover.

On schema 25, each site's `records.json` contains one definition per worker group and one per configured scheduler, ordered by role and group name. The manifest checksum covers the command, generation, enabled state, timeout and desired count. Replacing a replica, restarting it or finishing a drain leaves that definition unchanged. The complete archive also includes the inventory snapshot and capture metadata, so compare the site's record digest when checking for configuration changes.

A host restore suspends these definitions without copying replica bindings. A newer generation with the same name supersedes an older saved command. Under the writer, [worker recovery](../internal/inventory/suspended.go) consumes exactly one eligible definition, allocates a new group ID, generation and slots, and checks capacity before committing. Failure rolls back the transaction. Docker starts only after commit. Reconciliation can then fill missing slots without consuming another definition.

Before commit, a failed drain leaves the old route in charge. Recovery has a separate two-minute deadline and skips outstanding drains on that first attempt. After a crash, reconciliation retries unfinished drains. After commit, the journal stays open through web cleanup and a [memory retry](RUNTIME-MANAGEMENT.md#container-memory). Successful cleanup lets the journal close even if a worker still needs repair.

Each activation records a `switching` job before file replacement. A single SQLite transaction marks the route committed, advances the active revision, clears the candidate slot and marks the job `draining`. Job completion follows cleanup. During recovery, `site reconcile` reinstates the last committed configuration for a pending switch. For an interrupted drain, it verifies the committed route before removing only the previous owned container and bridge.

| Record | Fields and invariant |
|---|---|
| Server | Globally unique server ID, OS, architecture, supported capabilities. A replacement machine receives its own ID. |
| Site | Site ID, owning server ID, application type (`php`, `go`, `static`, `docker` or `proxy`), environments and default resource policy. |
| Environment | Environment ID, site ID, unique domain, active and pending configuration revisions, active deployment revision, memory limit, storage, credentials and optional database. A clone records its source environment and baseline revisions. |
| Release | Artifact kind and digest, source revision when available and type-specific metadata. Images include platform and build identity. Static bundles include a file manifest. Proxy releases version the routing policy, with the approved destination stored in environment configuration. |
| Deployment | A unique revision joining an environment, release, configuration revision, migration result, operator and health verdict. A rollback creates a new revision. |
| Job | Operation ID, request identity, target, expected revision, completed steps, retries and result. Record one-off exit status without logging raw arguments or secret values. |
| Migration attempt | Job, logical migration, environment, database, image digest, configuration revision, safe command identity, timestamps and outcome. An uncertain result requires reconciliation against the application database. |
| Backup | Backup ID, source revision, recovery point, component manifest, verification status and retention. |

Use globally unique IDs from the first installation. Store control records in SQLite, separate from site databases. Persist the intended change before invoking external services. Inspect actual state on restart and resume only repeatable steps. Never replay an uncertain migration automatically. [Migration reviews](CLI.md#reconcile-migration-history) append a separate completed job targeting the original migration UUID. The original result and command fingerprint remain intact. Scoped backups include reviews and legacy jobs. Retiring a site removes active routing and processes while retaining data under its original ID according to the [deletion policy](CLI.md#delete-a-site).

## Routing and restart behavior

Use Caddy for public site traffic. Bind container ports on host loopback and keep backend mappings stable across restarts. Preserve static document roots and approved proxy targets in the saved configuration. See [Docker port publishing](https://docs.docker.com/engine/network/port-publishing/) and [firewall interaction](https://docs.docker.com/engine/network/packet-filtering-firewalls/).

Keelstead serializes host changes. A new hostname requires a validated Caddyfile and a reload. Existing hostnames use a root-owned directory under `/etc/caddy/keelstead/`. Caddy reads the revision and either a loopback port or a release digest from one filename per request. A digest selects a static snapshot or a site-specific proxy binding with an approved URL and pinned address. One atomic rename switches the target and revision together. An empty directory disables forwarding and returns HTTP 503. The [routing procedure](DEPLOYMENT.md#switching-traffic) covers rollback and recovery.

**From v0.4.4** a site can have settings of its own: redirects, rewrites, headers, compression, the largest request and an access log. The inventory keeps a typed document and never Caddyfile text. Keelstead writes the file from it, in a fixed order: access (empty until v0.4.7), redirects, one rewrite, application. The Caddyfile that the dashboard and `keelstead site routing show` display is written from the same document a second time, and a test compares it with the real file. A draft lives in `activity.db`, outside the inventory and the backups. Applying it reloads Caddy once. Later deployments and rollbacks need no reload.

**Cron jobs, from v0.4.4.** The agent starts them, not systemd, because a timer catches up missed runs. A start writes its record to `activity.db` first and names the container after it, under the lock `cron.lock`. A change of the version writes a pause into the inventory and then reads the open records, while a start writes its record and then reads the pause. So one of the two always sees the other, whatever is killed. A run holds no lock on the host.

Use the same saved startup file for reboot. Avoid mixing that policy with an independent [Caddy API resume configuration](https://caddyserver.com/docs/api). Configure Docker restart policies and host service ordering. Prove a cold boot with the management services disabled.

## Local database access

Mount the PostgreSQL socket directory only into services with an assigned database. Use role-specific password authentication and database permissions. PostgreSQL accepts an [absolute directory path as a local socket host](https://www.postgresql.org/docs/current/libpq-connect.html). Verify reconnection after PostgreSQL restarts. Support a separate TCP connection configuration for future remote database hosts.
