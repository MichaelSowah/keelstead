# Keelstead

Keelstead is a free, self-hosted platform for deploying, managing and upgrading web applications on your own servers. The goal is commercial-grade reliability from the first deployment through recovery on a replacement server.

The defining workflow is a safe PHP upgrade. Clone a site into private staging, test a newer PHP version, promote the exact image that passed and roll back the code while keeping new orders and uploads. Go services, static websites, prebuilt HTTP images and reverse proxies share the same release history and routing controls.

**Project status** · Planning. No software has been released. Examples use the proposed `keelstead` command.

## Application types planned for v0.1

| Application type | CLI value | What Keelstead deploys |
|---|---|---|
| PHP | `php` | A prebuilt FrankenPHP image with verified PHP version, extensions, port and readiness path |
| Go | `go` | A Go HTTP service compiled in CI and packaged in a container, with a configurable port and health check |
| Static Website | `static` | HTML, CSS, JavaScript and assets served directly by Caddy from a versioned directory |
| Docker Image | `docker` | A prebuilt HTTP service image with a configured port and health check |
| Reverse Proxy | `proxy` | A Caddy route to an existing upstream service |

Choose **Static Website** for plain HTML or an exported React, Vue, Nuxt or Flutter Web build. It needs no app container, listening port or database. Choose **Go** for a Go API, even when the frontend is a separate static site. The two can deploy and roll back independently.

## First deployment

In v0.1, CI builds PHP and Go applications and pushes the images to a registry. The host accepts a finished image by digest. The first demonstration uses a simple HTTP container. Set `HELLO_IMAGE` to the complete digest-pinned reference from CI.

```bash
keelstead init
keelstead site create hello.example.com --type=docker --port=8080 --health=/health
keelstead site deploy hello.example.com --image="$HELLO_IMAGE"
keelstead site status hello.example.com
```

The demonstration passes when the service responds over HTTPS and a deliberately unhealthy second release leaves the first online. Private staging and promotion follow in v0.2.

Start with the [CLI reference](docs/CLI.md), [CI/CD workflow](docs/CI-CD.md) and [v0.1 checklist](docs/milestones/v0.1.md). The [roadmap](docs/ROADMAP.md) covers later presets for Node.js, Python, PHP-FPM and Docker Compose.

## Documentation

| Question | Document |
|---|---|
| How do I configure a site, run a command or retire it? | [CLI](docs/CLI.md) |
| How does a build reach the server? | [CI/CD](docs/CI-CD.md) |
| Who would use it and why switch? | [Product](docs/PRODUCT.md) |
| How do sites stay online when Keelstead is down? | [Architecture](docs/ARCHITECTURE.md) |
| How do we isolate sites and protect credentials? | [Security](docs/SECURITY.md) |
| What happens when a hotfix lands during staging? | [Deployment](docs/DEPLOYMENT.md) |
| How do we build Go services, select PHP versions and publish static files? | [Runtime management](docs/RUNTIME-MANAGEMENT.md) |
| Can we recover on a clean server? | [Backup and recovery](docs/BACKUP-RECOVERY.md) |
| How do we propose and test changes? | [Contributing](docs/CONTRIBUTING.md) |
| What should work first? | [v0.1 deployment engine](docs/milestones/v0.1.md) and [v0.2 staging and recovery](docs/milestones/v0.2.md) |

The [archive](docs/archive/README.md) preserves the research and earlier designs. Decisions about a public license and long-term pricing are still open.
