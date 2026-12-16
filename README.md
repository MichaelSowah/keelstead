# Keelstead

Keelstead is a free, open-source, self-hosted platform for deploying, managing and upgrading web applications on your own servers. The goal is commercial-grade reliability from the first deployment through recovery on a replacement server.

The defining workflow is a safe PHP upgrade. Clone a site into private staging, test a newer PHP version, promote the exact image that passed and roll back the code while keeping new orders and uploads. Go services, static websites, prebuilt HTTP images and reverse proxies share the same release history and routing controls.

**Project status** · The v0.1.1a development build is installed on the first test VPS. The project domain is `keelstead.dev`. No stable release is available.

## Build the CLI

With Go 1.26.3 or newer, run these commands from the repository root on macOS or Linux.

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

The [v0.1.1a test results](docs/milestones/v0.1.1a.md#acceptance-evidence) cover interruptions, recovery, reboot and the first VPS installation. Site deployment starts in v0.1.2.

## Application types planned for v0.1

| Application type | CLI value | What Keelstead deploys |
|---|---|---|
| PHP | `php` | A prebuilt FrankenPHP image with verified PHP version, extensions, port and readiness path |
| Go | `go` | A Go HTTP service compiled in CI and packaged in a container, with a configurable port and health check |
| Static Website | `static` | HTML, CSS, JavaScript and assets served directly by Caddy from a versioned directory |
| Docker Image | `docker` | A prebuilt HTTP service image with a configured port and health check |
| Reverse Proxy | `proxy` | A Caddy route to an existing upstream service |

Choose **Static Website** for plain HTML or an exported React, Vue, Nuxt or Flutter Web build. It needs no app container, listening port or database. Choose **Go** for a Go API, even when the frontend is a separate static site. The two can deploy and roll back independently.

## Planned first deployment

In v0.1, CI builds PHP and Go applications and pushes the images to a registry. The host accepts a finished image by digest. The first demonstration uses a simple HTTP container. Set `HELLO_IMAGE` to the complete digest-pinned reference from CI.

```bash
keelstead doctor
keelstead site create hello.example.com --type=docker --port=8080 --health=/health
keelstead site deploy hello.example.com --image="$HELLO_IMAGE"
keelstead site status hello.example.com
```

The demonstration passes when the service responds over HTTPS and a deliberately unhealthy second release leaves the first online. Private staging and promotion follow in v0.2.

Start with the [CLI reference](docs/CLI.md), [CI/CD workflow](docs/CI-CD.md) and [v0.1 checklist](docs/milestones/v0.1.md). The [roadmap](docs/ROADMAP.md) covers later presets for Node.js, Python, PHP-FPM and Docker Compose.

## Documentation

| Question | Document |
|---|---|
| How do I install Keelstead and confirm recovery? | [Installation](docs/INSTALLATION.md) |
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
| Keelstead name, logo and official brand assets | All rights reserved. See the [trademark and branding policy](TRADEMARKS.md). |

When sharing the documentation, credit Michael Tawiah Sowah and Keelstead contributors. See the [attribution example and contribution terms](docs/CONTRIBUTING.md#licensing-contributions).

You can use Keelstead commercially. If you modify Keelstead and let users interact with that version over a network, [AGPL section 13](LICENSE) requires you to prominently offer those users the corresponding source for your version at no charge. Applications you host keep their own licenses. Third-party materials remain subject to their respective terms.
