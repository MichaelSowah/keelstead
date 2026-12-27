# Keelstead application types, builds and runtimes

[Roadmap](ROADMAP.md) · [CLI](CLI.md) · [CI/CD](CI-CD.md) · [Deployment](DEPLOYMENT.md)

## Select the application type first

The [v0.1.6 build](milestones/v0.1.6.md) accepts all five types. Containers use an internal HTTP port, a readiness path and an approved image pinned by digest. Caddy serves [static releases](DEPLOYMENT.md#static-website) and forwards requests to [approved origins](DEPLOYMENT.md#reverse-proxy) without a per-site container. Use the [CI templates](CI-CD.md#choose-a-template) for Go and FrankenPHP.

| v0.1 type | Operator input | Release identity |
|---|---|---|
| Go (`go`) | Verified Go service image, port and readiness path | Linux image digest, target architecture and verified build metadata when available |
| PHP (`php`) | Verified FrankenPHP image, port and readiness path | Image digest, PHP version, extensions and execution mode |
| Static Website (`static`) | Built publish directory or bundle, index file and optional SPA fallback | File manifest and bundle digest |
| Docker Image (`docker`) | Digest-pinned image, port, health path and optional storage | Platform-specific image digest |
| Reverse Proxy (`proxy`) | Authorized upstream URL, health path and routing policy | Routing policy digest and environment-specific upstream revision |

## Go services

Use an absolute executable path as the container entrypoint. Keelstead reads Go build information from that regular file (up to 128 MiB), checks the reported OS and architecture when present, and records the compiler version. A shell wrapper fails the Go check.

The first three steps belong to the Go CI template. The host performs the final step.

1. Select the module directory containing `go.mod` and a main package such as `./cmd/api`. Use `.` for a main package at the module root. Read the [Go toolchain directives](https://go.dev/doc/toolchain). The `go` directive sets the minimum version. The optional `toolchain` directive suggests a toolchain. Resolve a compatible supported compiler, record the actual version and fail clearly if none is available.
2. Run module checks and `go test ./...` in CI, then compile the selected package for Linux and the destination CPU architecture. Record build flags and dependencies. For cgo builds, verify the target libraries are present in the final image.
3. Package the executable and required runtime files in a minimal image with a restricted identity. The production host does not need a Go compiler. Publish the image by digest with its source revision and toolchain metadata.
4. Inject environment-specific settings at startup. Map the service's configured port privately and check a readiness path such as `/health`. Keep the current release active if the candidate fails. On success, switch the route and allow in-flight requests to finish before stopping the old process.

Choose `go` for the Go service preset and build metadata. An existing generic HTTP image can use `docker`. Display only verified compiler and source information.

## Static Website

Accept a plain HTML directory or the output of a CI build, such as `dist/` or `build/web/`. Publish only the selected output. Check the index file and record checksums before switching Caddy's [file server](https://caddyserver.com/docs/caddyfile/directives/file_server) to the new read-only directory.

Ordinary sites return 404 for missing files. For client-side routing, offer an explicit [single-page app fallback](https://caddyserver.com/docs/caddyfile/patterns#single-page-apps-spas) to the index for navigation paths. Serve real files first. Missing assets and API paths must never receive the HTML fallback. Use a running service for server-side rendering.

## Node.js hosting

The [v0.3.6 CLI](milestones/v0.3.6.md#release-notes) adds a preset for hosted HTTP services, including server-rendered web applications. Build and test the service in CI. Package Node.js and its runtime dependencies in the pinned application image. Apply the same readiness, isolation, promotion and rollback checks as other container sites.

**Requires [inventory schema 26](CLI.md#inventory-schema-26).** Register the application with `--type=node`. Use [the CI template](CI-CD.md#nodejs-image-lab) for Node.js 26 by default or 24 explicitly. Specify a port from 1 through 65535 and a valid health path returning 200. Bind the application to `0.0.0.0` inside the container. Keelstead publishes only to host loopback. The existing container limits, non-root UID 65532, read-only filesystem and temporary storage apply. `--spa` is reserved for static sites.

After approval, digest verification and HTTP readiness, the engine inspects the candidate identity and runs `/usr/local/bin/node --version` inside it as UID 65532. Runtime inspection has a 20-second deadline and a bounded output stream. A missing executable, nonzero exit, timeout or version outside the stable `v24.x.y` and `v26.x.y` lines fails the candidate. A successful probe records the full version, for example `Node.js v26.15.1`. Direct launch and init wrappers are supported. The probe reports image metadata and cannot establish which process serves HTTP. Keep deployment approval tied to the repository and digest.

A static export still uses Static Website. Keelstead's own [Vue 3 + Nuxt UI + Vite dashboard](ARCHITECTURE.md#dashboard-delivery) uses Node.js only during development and builds. Serving it requires no Node.js installation on the host.

## PHP and FrankenPHP

Package PHP 8.4 or 8.5 and the required extensions in your image. Keelstead compares `frankenphp version` with both `php -r` and `frankenphp php-cli -r`. Both probes must report the same PHP version, `Core` and `json`. Managed PostgreSQL requires `pdo_pgsql` in both. The [tested image settings](milestones/v0.1.3.md#php-fixture) cover the non-root runtime and temporary files. In v0.1 the server verifies the resulting image and records its runtime. It rejects version overrides on deployment. To upgrade, publish a replacement image and deploy it by digest. In v0.2, test that replacement in private staging first.

Configure the image and the site with matching values for `--port` and `--health`. The PHP application should serve the readiness path without authentication redirects or writes. For example, use port 8080 and `/health` when the image implements that contract.

### Initial PHP catalog

The [planned Keelstead runtime repository](CONVENTIONS.md#source-and-images) is `ghcr.io/keelstead/frankenphp`. When those builds are available, record the base image digest separately from the finished application digest. Staging and production use the finished application digest for promotion.

Start with tested [FrankenPHP images](https://frankenphp.dev/docs/docker/) for PHP 8.4 and 8.5, subject to the [PHP support schedule](https://www.php.net/supported-versions.php) and application requirements. Record exact parent digests, extension lists, build dates and supported architectures. Include `pdo_pgsql` for PostgreSQL applications.

Default to classic mode. Enable [worker mode](https://frankenphp.dev/docs/worker/) after the application passes request-state and long-running memory tests. Run Composer checks, web processes, scheduled tasks and queue workers against matching PHP builds. Keep queue consumers distinct from FrankenPHP request workers.

The first catalog should display compatible versions, installed images, dependent sites, patch availability and rollback references. Prevent cleanup of builds required by running sites, pending jobs or retained releases. Test PHP-FPM for applications that require it when expanding the matrix.

## Patch and retention workflow

1. Track PHP runtimes and extensions, Go toolchains and dependencies, and parent image updates. Recompile Go applications when the compiler or linked dependencies need a patch. Rebuild affected images and retain previous working digests.
2. Find affected releases by recorded build inputs and parent digests. A [pinned image](https://docs.docker.com/build/building/best-practices/) keeps its original runtime until the application is rebuilt.
3. Rebuild source-managed applications in CI. For external images, request a replacement from the publisher and show which sites remain affected.
4. For static sites, rebuild and verify the published bundle when frontend dependencies change. For proxies, revalidate the approved upstream. Stage replacements and report each active release and any outstanding updates.

## Container memory

The [memory command](CLI.md#persistent-uploads-and-memory) sets equal Docker memory and memory-plus-swap limits for new containers. The PHP template sets two FrankenPHP threads and a 64 MiB PHP request limit in its final image. At the default 256 MiB, this leaves 128 MiB for runtime overhead and temporary data if both requests reach their limits. Review custom images separately. Changing a container limit does not rewrite its PHP configuration.

From schema 31 on, each version records the limit it ran with. [Change memory and restart in one step](CLI.md#port-health-path-and-grace-period) to check the new limit before anything is saved.

Before creating a container, Keelstead requires enough available memory for the new limit plus a 256 MiB host reserve. Total physical memory must also fit the active and new limits plus the reserve. This check uses a point-in-time reading. Measure neighboring workloads and PostgreSQL under load.

The [Step B memory check](milestones/v0.3.3.md#step-b-review) budgets each replica separately, plus the single scheduler. At 256 MiB each, six workers and one scheduler have combined limits of 1,792 MiB (1.75 GiB). Add the web process, deployment overlap, other workloads and host reserve when increasing desired capacity. Deployments, promotions, rollbacks, starts and reconciliation retain per-site checks and available-memory checks. Host-wide overcommit is a warning during emergency rollback. Configured limits differ from measured usage.

Worker creation stays serial while the one-second startup checks overlap. Before each Docker start, Keelstead reserves the full limits of workers still in that observation window. If the next worker only fits without those reservations, it waits for the window to finish and reads `MemAvailable` again. Scheduler startup waits for the final worker checks. A memory refusal during scale-up leaves an existing scheduler running.

After a route commit, a memory refusal can trigger early cleanup of the previous web container. Keelstead retries that start once after confirmed removal. Cleanup runs once per pass. A failed removal leaves the route journal open for reconciliation. A persistent memory shortage leaves traffic on the committed revision and reports the affected processes.

Before enabling a worker or scheduler, Keelstead counts the limits of desired containers across the host, including missing workers. For a matching Docker name, it takes the larger of the live and configured limits. Live one-offs and draining containers continue to count until they exit. A growth request must fit both total memory and currently available memory for the additional containers plus the reserve. The host writer serializes these changes. A rollback can complete with a capacity warning in CLI output or the queued result. The warning check runs after a successful switch and is best effort.

## Capacity test

Use the [Linux sampler](../scripts/acceptance/capacity.py) on a disposable host with Python 3 and curl. Omit hostnames for idle samples. Named sites receive repeated read-only GET requests at `/` through loopback HTTPS with the Caddy CA. Supply only local test fixtures. The sampler reports successful requests, errors, p95 latency, average CPU use, peak used memory excluding available memory, process RSS totals and device I/O. Shared pages can appear in several RSS values, so do not sum them to estimate host memory.

```bash
python3 scripts/acceptance/capacity.py --seconds 10
python3 scripts/acceptance/capacity.py --seconds 30 api.keelstead.test php84.keelstead.test php85.keelstead.test
```

Measure the intended VPS with neighboring PHP and Go services and a static site. Record the idle host, Docker Engine and Keelstead baseline. Then measure production plus staging and peak overlap with a worker and a backup running. Include Go service memory during drain and disk usage for retained static bundles.

Record resident memory, CPU, disk I/O, latency, errors and worker restarts. Set PHP memory, thread count, worker count and container memory together. Reserve space for PostgreSQL, Caddy, the operating system, application overhead and temporary copies. Use [FrankenPHP's tuning guidance](https://frankenphp.dev/docs/performance/) as a starting point. Reduce concurrency or postpone a clone when capacity is insufficient. No minimum RAM figure has been verified.
