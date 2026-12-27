# Who Keelstead is for

[Roadmap](ROADMAP.md) · [Demo walkthrough](archive/walkthrough.md)

## Who would switch?

A developer wants to test a PHP upgrade without putting live orders at risk. The deciding question is whether Keelstead can create a private copy, test a replacement image, detect a newer production hotfix and reverse a failed release while preserving current data.

The same team may run a Go API and a static frontend on that VPS. Each site needs its own history, readiness checks and rollback. The aim is to make the PHP upgrade easier to repeat and verify than a collection of manual scripts while giving other applications the same operational controls.

## Operator dashboard

The [planned dashboard](ARCHITECTURE.md#dashboard-delivery) uses **Vue 3 + Nuxt UI + Vite**. Caddy serves the static interface. The Go API handles login and management requests. The proposed first version is private to the operator through an SSH tunnel. Customer sites keep serving during management outages.

Show the active release and its staging baseline together. If a production hotfix makes promotion unsafe, explain what changed. Show why a job is waiting, whether cancellation is safe and when operator review is required.

## Application type

The first choice in Add Application is the type. The v0.3.5 dashboard lists and inspects the five existing types. [Node.js hosting](RUNTIME-MANAGEMENT.md#nodejs-hosting) adds a sixth CLI type in v0.3.6. [Add Application](milestones/v0.3.md#v038-dashboard-actions-and-api-contracts) brings all six to the dashboard in v0.3.8. Each form starts with a domain, then asks only for settings that apply to that type.

| Type | Inputs | Result |
|---|---|---|
| PHP (`php`) | Finished image, HTTP port, health path, runtime settings and optional database | Verify the PHP version and extensions before routing traffic to FrankenPHP. |
| Go (`go`) | Finished image, HTTP port, readiness path and optional database | Start the compiled service, check readiness and drain the prior instance after switching. |
| Static Website (`static`) | Publish directory or built bundle, index file and optional single-page app fallback | Caddy serves verified files. Hide database, runtime, worker and port controls. |
| Docker Image (`docker`) | Image reference, port, health path, environment settings and optional storage | Run an existing HTTP image without a language-specific build. |
| Reverse Proxy (`proxy`) | Approved upstream URL and health path | Manage a domain and route to a service the operator runs elsewhere. |
| Node.js (`node`, v0.3.6) | Pinned service image, HTTP port, readiness path and runtime settings | Run a server-rendered application or HTTP service with its own Node.js runtime. |

In v0.1, choose PHP versions, extensions, Go toolchains and package paths in the [CI templates](CI-CD.md). The [site CLI](CLI.md) consumes finished images. Plain PHP files from a repository or a ZIP arrive in [v0.4.5](ROADMAP.md#v04--php-end-to-end), and from CI in v0.4.6. npm and Go builds stay outside the server. Treat a static frontend and an API as independently versioned sites. Server-side rendering requires a running service.

## What belongs in the product

| Area | Operator experience |
|---|---|
| Sites | Choose an application type, assign domains, configure HTTPS, see deployment history and inspect logs. |
| Environments | Clone or refresh staging, see its production baseline, run checks, promote, roll back and expire temporary copies. |
| Builds and serving | Inspect verified image metadata, configure health checks or review a static bundle. Change build settings through CI. |
| Data | Provision isolated PostgreSQL databases, manage uploads, schedule off-site backups and restore onto a new host. |
| Operations | Inspect queue workers, schedules, health, disk use, failed jobs and recent changes. |
| Collaboration | Grant site-specific access and review who changed a release or configuration. |

The CloudPanel demo showed six creation workflows and ten PHP management tabs. Its version selector and the published product differed. The demo blocked remote backup configuration. Treat the [walkthrough](archive/walkthrough.md) as UI research. Verify real behavior separately.

## Comparison trial

Use one representative PHP application with test records and sample uploads on disposable infrastructure. Compare the same private upgrade, promotion, rollback and restore across all candidates. Keep the other application types in the platform's own [acceptance checks](milestones/v0.1.md).

| Candidate | Starting evidence | What the trial must establish |
|---|---|---|
| Existing manual process | Operator's current deployment steps | Time, interruptions and steps needed to recover after a failed upgrade |
| [Coolify](https://coolify.io/docs/applications/operations/resource-operations) | Application cloning supports named volumes with limitations | Can the operator coordinate a separate PostgreSQL copy and uploads without taking production down? |
| [Dokploy](https://docs.dokploy.com/docs/cli/environment) | Environment duplication and [registry-backed rollbacks](https://docs.dokploy.com/docs/core/applications/rollbacks) | What gets copied, what credentials need replacing and can the tested image be promoted unchanged? |

Record manual steps, interruptions, the outcome of a production hotfix, digest equality after promotion, survival of a post-clone order and time to recover on a fresh host. Hands-on Coolify and Dokploy results are pending.

Run the comparison alongside development. Record which steps an existing tool already handles well, where an integration would help and which gaps justify custom work.

## Distribution

The project domain is `keelstead.dev`. The [naming conventions](CONVENTIONS.md#project-and-domains) track the planned documentation, demo and installer addresses.

Keelstead is a free, self-hosted, open-source platform. The core, API, CLI, agent and dashboard use [AGPL-3.0-only](../LICENSE). The original documentation uses [CC BY 4.0](../LICENSE-DOCS). The [Keelstead name and official artwork](../TRADEMARKS.md) are reserved separately.

Each installation operates independently. The initial release assumes trusted operators. Public hosting for unrelated tenants needs its own isolation and abuse-handling design. Hosted services, billing and permanent pricing guarantees remain outside the initial commitment.
