# Hosting PHP sites with Go, Docker Engine and PostgreSQL

**Architecture proposal for personal VPS hosting · 16 December 2026**

**Recommendation for version one.** Install the Go panel, Caddy, PostgreSQL and Docker Engine directly on Ubuntu. Run each site's PHP application in its own container. The operator chooses a PHP engine and version in the dashboard, and the panel manages Docker behind the scenes.

This hybrid approach follows the [original hosting panel plan](go-hosting-panel-plan.md). It simplifies running different PHP versions and testing upgrades in staging. Section 4 keeps the fully native design as a comparison. Section 6 describes how to measure the cost of each approach on a VPS.

## 1. What Docker Desktop tells us about a Linux server

Docker Desktop runs Linux containers inside a Linux virtual machine on macOS. Docker Engine installed directly on a Linux VPS uses the VPS kernel. That difference makes the Mac's memory footprint a poor predictor of what the server will use.

| Question | Docker Desktop on macOS | Docker Engine on a Linux VPS |
|---|---|---|
| Does Docker add a Linux VM? | Yes | No |
| Does it run a desktop application? | Yes | No |
| Which kernel do containers share? | The Docker VM's Linux kernel | The VPS's Linux kernel |
| What contributes to memory use? | Desktop services, the VM, Docker services and workloads | Docker services and workloads |
| What affects file performance? | File sharing between macOS and Linux, plus container storage | Storage driver, volume choice and underlying disk |

Docker Desktop's default VM memory limit on macOS is 50% of host RAM. That figure is a ceiling. Actual consumption varies with the workload. Docker also documents that writing to a container's writable layer introduces more overhead than writing to a volume. Use a volume for persistent, write-heavy data when comparing configurations.

Sources include [Docker's container overview](https://docs.docker.com/learn/content/what-is-a-container/), [Desktop resource settings](https://docs.docker.com/desktop/settings-and-maintenance/settings/) and [volume performance guidance](https://docs.docker.com/engine/storage/volumes/).

## 2. Containers, images and Docker

**A container is an isolated environment for running an application. Docker is one set of tools for building, running and managing containers.** Other tools can run the same kinds of container images.

Suppose production uses PHP 8.4 and you want to test PHP 8.5. The panel can start a staging container with a different PHP build on the same server. Production keeps its current version while you test the upgrade.

| Concept | What it means for the panel |
|---|---|
| Image | A reusable, read-only package containing a runtime, extensions and optionally application code. |
| Container | An instance of an image with its own configuration and writable layer. Each running instance consumes CPU time and memory. |
| Volume or mounted directory | Storage that can outlive a container, such as a site's uploaded files. |
| Virtual machine | A complete guest operating system with its own kernel. A Linux VPS can itself be a VM and host many containers. |

### One image, multiple environments

```text
FrankenPHP image with PHP 8.5 and pdo_pgsql
  ├── Production container → production uploads → production database
  └── Staging container    → staging uploads    → staging database
```

Containers on the same host can share read-only image layers on disk. Each running instance still needs memory for its own application processes. Linux containers share the host kernel, while a VM has its own kernel and generally offers a stronger isolation boundary. See [Docker's overview of images, containers and VMs](https://docs.docker.com/learn/content/what-is-a-container/).

Creating a second container only reproduces what the image contains. A staging clone also needs separate credentials, storage, database roles and a data copy or test fixtures. Keep live payments, email delivery and scheduled jobs disabled in staging by default. Promoting a tested image should preserve production data.

### Which Docker components do we need?

| Component | Role |
|---|---|
| Docker Engine | Runs on the VPS and manages images, containers, networks and volumes. |
| [Docker Go SDK](https://docs.docker.com/reference/api/engine/sdk/) | Lets the Go host agent call the Docker Engine API. |
| Docker CLI | Provides commands for local administration and troubleshooting. |
| Dockerfile | Describes how to build an image. |
| Docker Hub or another registry | Stores and distributes images. |
| Docker Compose | Optionally describes groups of related containers for development or testing. |
| Docker Desktop | Provides a desktop development environment. The VPS installation can omit it. |

### Why start with Docker Engine?

| Option | Implication for development |
|---|---|
| Docker Engine | Start here. One API covers container lifecycle, networking, storage, logs and statistics. |
| [Podman](https://docs.podman.io/en/latest/) | A daemonless alternative worth evaluating if the deployment model changes. |
| containerd | A lower-level option that gives the panel more responsibility for integrating networking and storage. |

Docker Engine already delegates container lifecycle management to containerd, which uses runc by default. The panel can use the Engine API and leave those details to Docker. See [Docker's runtime documentation](https://docs.docker.com/engine/daemon/alternative-runtimes/).

```text
Go host agent → Docker Engine API → containerd → runc → Linux kernel
```

## 3. Proposed hybrid server stack

| Component | Default choice |
|---|---|
| Operating system | Ubuntu 24.04 LTS on a fresh VPS |
| Dashboard | Statically generated Nuxt frontend using Nuxt UI, served by the Go API |
| Management services | Separate Go API and Go host agent |
| Panel state | SQLite, independent of the hosted applications' databases |
| HTTPS and routing | Native Caddy service |
| PHP | A [FrankenPHP image](https://frankenphp.dev/docs/docker/) or PHP-FPM image selected per site |
| Application database | Native PostgreSQL with separate databases and roles per environment |
| Other databases | Optional MySQL or MariaDB, or application-local SQLite |
| Process supervision | systemd for host services, Docker restart policies for containers |
| Cache | Optional Redis |
| Backups | Restic for files and off-server storage, paired with database-aware backups |
| Other runtimes | Optional Node.js and Python containers |
| Static websites | Served directly by Caddy |
| Containers | Docker Engine installed on the Linux host |

Use one native [PostgreSQL installation](https://www.postgresql.org/download/linux/ubuntu/) for the first server. Give each environment a separate database and restricted role. Only the host agent needs authority to provision new databases.

### How traffic and management stay separate

```text
Visitors → Caddy (HTTPS)
             ├── example.com      → FrankenPHP container (PHP 8.4) → site database
             ├── api.example.com  → FrankenPHP container (PHP 8.5) → API database
             └── shop.example.com → PHP-FPM container (PHP 8.3)    → shop database

Operator → Nuxt dashboard → Go API → SQLite
                              │
                       Local Unix socket
                              │
                          Go agent
                              ├── Docker Engine via Go SDK
                              ├── Approved systemd operations
                              ├── Caddy route configuration
                              └── Backups and database provisioning
```

Caddy terminates public HTTPS and routes requests to a private HTTP listener for each FrankenPHP service or a FastCGI socket for PHP-FPM. Website traffic stays independent of the management API. Stopping the dashboard or agent should leave deployed sites available.

Run the API as an unprivileged account without Docker access. Control of a standard rootful Docker daemon grants [root-level privileges](https://docs.docker.com/engine/install/linux-postinstall/). Keep the Docker socket accessible only to the host agent and trusted administrators. The agent should validate each operation and derive image references, mount paths, service names and resource limits from panel-managed records. Give each site separate storage and a restricted runtime identity.

### Keep Docker-specific code in the Go agent

Use a small Go interface for operations shared by site creation, staging, deployments and monitoring. The following sketch assumes the panel defines its own `ContainerConfig` and `Stats` types. Docker SDK types stay inside the Docker implementation.

```go
type ContainerRuntime interface {
    PullImage(ctx context.Context, image string) error
    CreateContainer(ctx context.Context, config ContainerConfig) (string, error)
    StartContainer(ctx context.Context, id string) error
    StopContainer(ctx context.Context, id string) error
    RestartContainer(ctx context.Context, id string) error
    RemoveContainer(ctx context.Context, id string) error
    GetStats(ctx context.Context, id string) (*Stats, error)
    GetLogs(ctx context.Context, id string) (io.ReadCloser, error)
}
```

```text
internal/runtime/
├── runtime.go     Interface and shared types
├── docker/        First implementation
├── podman/        Possible future implementation
└── containerd/    Possible future implementation
```

Build only the Docker implementation initially. When the operator changes PHP versions, the agent resolves the selected build to a tested image, records its exact digest, starts a replacement container and checks its health before routing traffic to it. Keep the previous image and configuration available for rollback. Database changes need a separate recovery plan.

## 4. Native alternative for multiple PHP versions

[FrankenPHP supports native Linux installation](https://frankenphp.dev/docs/) and embeds PHP. To run PHP 8.4 and 8.5 side by side without Docker, the panel could manage separate builds and start each site with the selected binary under systemd. The [static build documentation](https://frankenphp.dev/docs/static/) describes the PHP version setting.

An example installation layout follows. Version numbers illustrate the directory structure. The installer should fetch only the requested builds.

```text
/opt/panel/
├── bin/
│   ├── panel
│   ├── panel-api
│   └── panel-agent
├── runtimes/
│   ├── frankenphp/
│   │   ├── 8.3/
│   │   ├── 8.4/
│   │   └── 8.5/
│   ├── php-fpm/
│   │   ├── 8.3/
│   │   ├── 8.4/
│   │   └── 8.5/
│   └── node/
└── config/
```

### Installing or switching a runtime

1. Show installed versions, supported versions available for installation, and which sites use each build.
2. Check the application's PHP and extension requirements. Confirm that PostgreSQL sites have the required driver, such as `pdo_pgsql`.
3. Install the selected build on demand. Record its exact patch version and extension set so an update can be reproduced or reverted.
4. Use the same PHP version for web requests, Composer, CLI commands, queue workers and scheduled tasks.
5. Start the candidate service and run health checks before switching traffic. Keep the prior build available for rollback.
6. Remove unused runtimes only after checking active sites, staging environments and retained releases.

The ongoing cost of native packaging is maintaining build compatibility, security updates and extension coverage. For static builds, an extension change may require a replacement binary. A native prototype should start with a small set of tested builds.

## 5. Choosing between FrankenPHP and PHP-FPM

| Site requirement | Suggested starting point | What to verify |
|---|---|---|
| Conventional PHP application | FrankenPHP classic mode or PHP-FPM | Required extensions and request behavior |
| Framework designed for persistent workers | FrankenPHP worker mode | Request state resets and memory growth over time |
| Many infrequently visited sites | PHP-FPM with on-demand pools | Idle memory and first-request latency |
| WordPress | PHP-FPM initially | Plugin compatibility before switching engines |
| Application with unusual extensions | PHP-FPM or a tested custom FrankenPHP build | Extension availability for the chosen PHP version |

Expose thread and worker limits per site. FrankenPHP's defaults depend on available CPU cores. With several independent sites, the panel should budget memory across the whole server. See [FrankenPHP performance tuning](https://frankenphp.dev/docs/performance/) and [worker mode](https://frankenphp.dev/docs/worker/).

### Example site creation form

```text
Create website

Domain              api.example.com
Application         Glueful
PHP engine          FrankenPHP       [FrankenPHP / PHP-FPM]
PHP version         8.5              [Compatible builds]
Execution mode      Classic          [Classic / Worker]
Database            PostgreSQL       [PostgreSQL / MySQL / MariaDB / SQLite / None]
Redis               Enabled
Memory limit        256 MB
CPU limit           Automatic

                                      [Create website]
```

The values are illustrative. Offer worker mode only for applications that can safely handle persistent workers.

## 6. Memory targets and validation

**These figures are proposed idle memory budgets. No benchmark has been run.** They exclude Docker Engine, containerd, the operating system, application runtimes, databases, caches and hosted workloads.

| Management component | Target idle memory |
|---|---:|
| Go API, including SQLite | 20–40 MB |
| Go host agent | 15–30 MB |
| Caddy | 20–50 MB |
| Monitoring | 10–20 MB |
| **Panel, Caddy and monitoring subtotal** | **65–140 MB** |

Count monitoring once if it runs inside the agent. Measure the server before and after starting Docker Engine and containerd, then add the first site. Report total server memory separately so the operator can see how much capacity remains for sites.

### Resource controls

- Use on-demand PHP-FPM pools for suitable low-traffic sites.
- Set FrankenPHP thread and worker limits per application.
- Allow idle staging environments to suspend and resume on demand.
- Install optional services only when a site requires them.
- Limit concurrent builds, backups and staging clones.
- Track unused runtime builds and retain those needed for rollback.

### Benchmark plan

Run the same application on comparable 1 GB, 2 GB and 4 GB Linux VPS instances. Compare native FrankenPHP with Docker Engine running the same PHP version, extensions and worker settings. Keep PostgreSQL native in both runs to isolate the cost of containerizing the application.

| Test | Measurements |
|---|---|
| Panel installed, no sites | Baseline and incremental idle memory, CPU and disk use |
| One idle site, then several | Memory per additional site and first-request latency |
| Identical request load | Requests per second, median and 95th-percentile latency, errors and peak memory |
| Staging clone during live traffic | Disk I/O, memory pressure and impact on production requests |
| PHP version switch and recovery | Time to switch, failed requests and rollback time |
| Management services stopped | Continued website availability and ability to resume interrupted jobs |

Start with Docker Engine for application runtimes. Revisit that choice if measured overhead limits the number of sites a target VPS can support. Set a minimum VPS size only after testing a complete workload with PostgreSQL and at least one real application.
