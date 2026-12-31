# Contributing to Keelstead

[Roadmap](ROADMAP.md) · [Naming conventions](CONVENTIONS.md) · [Security](SECURITY.md)

Keelstead is in early development. The public contribution process is still being prepared. No separate contributor license agreement has been adopted.

## Local checks

Run `go test ./...`, `go vet ./...` and `go test -race ./...` from the repository root. The default tests use temporary directories and generated identities and need no installed host services or production keys. On Linux, tests that open files through the strict inspector skip with `requires root` for non-root users. The inspector uses `O_NOATIME` even on root-owned parent directories such as `/tmp`. Run those tests as root in a disposable Linux environment for full coverage. Test the installed CLI separately on a disposable Ubuntu machine using the [installation guide](INSTALLATION.md). Use the [installer acceptance matrix](milestones/v0.1.1a.md#acceptance-evidence) for changes to packages, journaling or recovery.

For [v0.1.6](milestones/v0.1.6.md), cover inventory versions 1–16 using disposable state. Test runtime mismatches, failed settings activation, database isolation, interrupted commands and reuse of retired domains. Use synthetic secrets. Exercise complete static rollback after removing the source, SPA asset 404s, unhealthy proxy targets and route recovery. The isolated Caddy test includes SPA regression checks. Exercise a failed first write, identical retry, conflicting domain, service failure and pending recovery. Run the loopback readiness tests with `go test ./internal/site`.

The opt-in `TestIsolatedCaddy` test requires the Caddy executable, `ss` and a disposable network namespace with only loopback enabled. Run the compiled routing test binary as an unprivileged user inside that namespace with `KEELSTEAD_TEST_CADDY=1`. It uses a temporary Caddy home and opens fresh HTTPS connections to a neighboring site during 11 container switches. It also exercises a failed reload, restoration and conversion from an older managed Caddyfile.

The same test runs 30 switches each for static snapshots, two HTTPS origins sharing a socket and alternating HTTP and HTTPS origins. Concurrent requests to the changing and neighboring sites must succeed on the first attempt with the expected content and revision. Any reload during these switches fails the test. A local TLS fixture checks the upstream Host and server name. A name absent from the certificate must produce HTTP 502.

The opt-in `TestCommandDocker` test starts, stops and reads real commands, one with 1 GB of output. Run the compiled Linux engine test as root in a disposable Docker with `KEELSTEAD_TEST_COMMAND_IMAGE` set to an image there, by name and digest, that has a shell.

[folders/lab.sh](../scripts/acceptance/folders/lab.sh) tests the writable folders of a PHP site from files, its commands that create files and uploaded PHP files on a real Docker and PostgreSQL. It needs Podman, the offline ARM64 guest image, its nftables package in `NFT_DEB` and local images of `packaging/php`. It downloads nothing and stops when one of them is missing.

[files/lab.sh](../scripts/acceptance/files/lab.sh) puts two PHP projects online from their files with the real programs, Docker, Caddy, systemd and PostgreSQL: updates, staging, promotion, rollback, another PHP version, many deployments with steady disk use, and the agent killed at every step. It needs the same and `LAB_CADDY`, the Caddy of a real installation, the pinned `composer.phar` in `COMPOSER_PHAR`, and a local image with a Laravel application. Its programs are built from the source and know the local images. With `FILES_PACKAGE=1` it takes the programs of a release package and the published images, which must already be on this computer as archives with their real digests.

[archives/run.sh](../scripts/acceptance/archives/run.sh) lets the tests of a released version write backups and restores each of them with the current code. It needs Git with the tag of that version and the Go modules of both versions, and downloads nothing.

The [step C restore drill](milestones/v0.3.md#review-fixes-and-local-checks-for-c) needs a disposable PostgreSQL 16 container with root access, only loopback networking and an empty cluster. Before starting PostgreSQL, put a copy of the cluster’s `pg_hba.conf` at `/etc/postgresql/16/main/pg_hba.conf` owned by the postgres user. Start the cluster with `-c hba_file=/etc/postgresql/16/main/pg_hba.conf` and TCP disabled. Run the host test binary with `KEELSTEAD_TEST_BACKUP_LAB=1` and `-test.run '^Test(Snapshot|BackupPreemptionLab)' -test.v`. Check that `TestSnapshotPostgresRestore` ran. The test removes the two databases it created before restoring the archive into a fresh inventory. Discard the container after the run.

The [busy upload tests](../internal/host/backup_integration_test.go) require a disposable Linux container with only loopback networking, an empty PostgreSQL 16 cluster on its default Unix socket and no host data mounted. Compile the host tests for the container architecture and run the binary as root inside the container with `KEELSTEAD_TEST_BACKUP_LAB=1` and `-test.run '^TestBusy' -test.v`. The tests create temporary databases, restore a row and its matching file from site and host archives, and exercise promotion with simulated Docker and routing while real files arrive. Discard the container and its data after the run.

[`scripts/acceptance/ci-keys.sh`](../scripts/acceptance/ci-keys.sh) tries a CI key against a real SSH service in a throwaway container without a network: a terminal, tunnels, sockets, a file service and other commands. Set `IMAGE` to a local Ubuntu 24.04 image with `openssh-server` and `openssh-client`. Set `ENGINE=podman` if you use Podman.

[`scripts/acceptance/php-settings/lab.sh`](../scripts/acceptance/php-settings/lab.sh) reads every PHP setting back from the real server, on the web and on the command line, with uploads around the limit and a project that tries to set the same values. Set `IMAGES` to the local names of Keelstead's PHP images. Run it again for a new PHP version: it also compares the list of time zones.

Lint the template with `actionlint templates/ci/deploy.yml`. Run `python3 scripts/test_templates.py` on macOS, whose old bash goes on after a failed `[[ ]]`, and on Linux. It checks what the build and publish scripts refuse and accept, with stand-ins for the engine, and needs only Git and Python. Run the [example builds](CI-CD.md#run-the-templates-outside-github) from committed sources. Confirm a failed build prevents publication. Exercise the restricted deployment path with a dedicated key, including a lost reply, a wrong repository and reuse of a retired domain.

The optional Linux AMD64 integration test runs on a disposable Ubuntu 24.04 Docker host as root. It uses a temporary inventory and a real pinned image. Both failure tests deliberately probe a missing path. The replacement test uses real Docker containers and a simulated router to keep the fixture private. Run it separately from the default suite.

```bash
KEELSTEAD_TEST_DOCKER=1 go test -count=1 -run '^TestDocker(Private|Replacement)Failure$' -v ./internal/host
```

`python3 scripts/test_php_images.py` tests how the PHP and Node.js images are saved, published and checked, with small images and a registry on this computer. Set `TEST_REGISTRY`, such as `127.0.0.1:5000`, to keep them in a real registry that you can throw away.

## Publishing the PHP images

The images in [packaging/php](../packaging/php/Dockerfile) run the code of sites from files. Publish them only with the owner's yes. They go to `ghcr.io/keelstead/php`. In a copy of the repository the workflow uses the account that has the copy. Sites and backups keep the full address, so it can never change for an image that is in use.

1. Start the workflow **PHP images** by hand and tick its field **publish**. GitHub offers this only if the workflow file is on the default branch. Without the tick the run builds and tests the images and publishes nothing.
2. The run tests six images, for three PHP versions on two processors, and publishes exactly these. Each PHP version gets a tag that never moves, such as `8.5.14-20261228`, and then `8.5`. If the run stops halfway, run only its failed jobs again within a day. The run refuses to change a tag that never moves.
3. A new package is private. The owner makes it public in its settings on GitHub. This cannot be undone. **Not tried yet:** the exact names of these buttons, and whether the organization first has to allow public packages.
4. Download `published.json` from the run and check the public images without an account: `python3 packaging/php/images.py check published.json`. A refusal with *no access* means that the package is still private.
5. The check prints the three entries for [images.go](../internal/engine/images.go). Put them in front of older ones of the same PHP version, with the `Support` date that is there. Keelstead uses only the digest and no tag. Never remove an entry or an image that was in a release.

Before step 5 Keelstead has no PHP image. The list of PHP versions on the server is empty, and a site from files is refused with *This release of Keelstead has no image for this PHP version.* If the entries are there and the package is still private, the download fails. Sites from an image are not affected.

### The Node.js images

The images in [packaging/node](../packaging/node/Dockerfile) run finished Node.js builds. They are the official ones without npm, npx, yarn and corepack, and with OpenSSL. `packaging/node/build.sh 26` builds and tests one on your computer. Publish them in the same way, with the workflow **Node.js images**. They go to `ghcr.io/keelstead/node`, four images for two versions on two processors. Check them with `KIND=node python3 packaging/php/images.py check published.json`. An entry also needs `ABI`, the number after *modules* in the output of the build.

### The Python images and the image for Go

The images in [packaging/python](../packaging/python/Dockerfile) run Python projects. They are the official small ones without pip, with the client libraries of PostgreSQL and MySQL. `packaging/python/build.sh 3.14` builds and tests one. Publish them with the workflow **Python images** to `ghcr.io/keelstead/python`, six images for three versions on two processors, and check them with `KIND=python`.

The image in [packaging/go](../packaging/go/Dockerfile) runs finished programs, whatever Go version made them. It is Debian with certificates and time zones. `packaging/go/build.sh` builds and tests it. Publish it with the workflow **Image for Go** to `ghcr.io/keelstead/go`, and check it with `KIND=go`. Its version is that of Debian.

Keelstead uses the images that [images.go](../internal/engine/images.go) names. A version without an entry there is refused with `no_node_image`, `no_python_image` or `no_go_image`.

## Licensing contributions

Contributors or other applicable rights holders retain copyright in their work. The [project copyright notice](../README.md#licensing) credits the authors collectively. Contributing under the applicable license does not transfer ownership to Keelstead.

- **Software.** Submit original changes to the core, API, CLI, agent and dashboard under [AGPL-3.0-only](../LICENSE).
- **Documentation.** Submit original README and guide content under [CC BY 4.0](../LICENSE-DOCS). When reusing or adapting documentation, credit the creators, preserve supplied notices, link to the source and [license](https://creativecommons.org/licenses/by/4.0/), and indicate changes.
- **Branding.** Follow the [trademark and branding policy](../TRADEMARKS.md) for the Keelstead name, logo and official artwork.
- **Third-party material.** Identify its source and license, preserve required notices and verify compatibility before including it. Submit only material you have the right to contribute.

### Documentation credit

For an adaptation of this guide, a credit could read as follows.

> Adapted from [Contributing to Keelstead](CONTRIBUTING.md). Copyright © 2026 Michael Tawiah Sowah and Keelstead contributors. Licensed under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). The review checklist was shortened.

Use the actual document title, a source link that works for your readers and a description of any changes you made. Retain earlier change notices and other supplied notices as described in [CC BY section 3](https://creativecommons.org/licenses/by/4.0/legalcode.en#s3).

### Go source headers

Use this header for original Keelstead Go files created in 2026. Adjust the year for new files and preserve existing copyright and license notices.

```go
// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only
```

### Before the first external contribution

Before merging outside work, maintainers should decide whether to offer a separate proprietary license in the future. If so, obtain legal review and secure the necessary permissions from the relevant rights holders, for example through a contributor agreement that explicitly covers relicensing. See the [Open Source Guides discussion of license changes](https://opensource.guide/legal/).

## Proposing a change

1. Identify the operator problem and the earliest relevant milestone. Cross-reference an existing decision when the change affects scope.
2. Describe what happens during interruption, retry and recovery. State which data can change and who can authorize the operation.
3. Add a reproducible acceptance test using fixtures on disposable infrastructure. Record the platform, release digests, expected behavior and actual result.
4. Update the relevant guide. Keep release scope and estimates in the [roadmap](ROADMAP.md), command semantics in the [CLI reference](CLI.md) and build responsibilities in the [CI/CD guide](CI-CD.md). Preserve original research in the archive.

## Review expectations

- Keep host privileges separate from application code and browser input. Do not include credentials, unredacted customer data or private diagnostic logs in contributions.
- For deployment changes, cover the shared engine once and include preset-specific checks for PHP, Go and Docker Image. Demonstrate a successful deployment, an unhealthy candidate and an interrupted operation. Check neighboring sites, live data and scheduler ownership where applicable.
- For CLI changes, test invalid type options, masked output, command failures and retained resources after deletion. For CI changes, demonstrate a failed build makes no deployment request and a rejected digest leaves the route intact.
- For Go, report the compiler, target platform, main package and readiness result. For PHP, include versions and extensions. For generic images, record the digest and service contract. For static releases, test an asset, a missing path and any fallback. For proxies, test a failed target and route rollback.
- For database changes, document compatibility with the previous release. List impacted sites for each runtime update.
- Separate measurements from targets. Include enough setup information for another operator to repeat the result.

## Before public release

Include the applicable license texts and third-party notices with releases. Verify access to the corresponding source for the exact build, including the scripts needed to build and install it. For modified versions used over a network, check the source offer against [section 13 of the AGPL](../LICENSE).

Publish support expectations and a monitored private security contact before public beta. Verify the [planned addresses](CONVENTIONS.md#contact-addresses) before listing them as active channels. Community support is the proposed starting model. Do not promise response times until support capacity is known.
