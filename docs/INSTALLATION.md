# Install Keelstead on a fresh Ubuntu server

[CLI](CLI.md) · [Recovery policy](SECURITY.md#v01-secret-storage-and-recovery) · [v0.1.1a checklist](milestones/v0.1.1a.md)

**Development build.** Use a disposable Ubuntu 24.04 LTS VM with systemd, AMD64 or ARM64, root access, working DNS, trusted CA certificates and outbound access to the package repositories. Keep the provider console available. Installation changes system packages and networking. Existing hosting stacks and production servers are outside this test.

For the [human walkthrough](OPERATOR-CHECKLIST.md) before user invitations, build the intended commit from a clean checkout. A local Ubuntu VM with its own disk and systemd is suitable. The [accepted AI run](milestones/v0.1.6.md#independent-ai-walkthrough) used `d8fe9d4`. The current development CLI reports `v0.3.3-dev.9`.

The current installer sets up the CLI and hosting services. It leaves the [schema 25 migration](CLI.md#worker-inventory-upgrade) to an explicit administrator command. Enable the [optional local agent](JOBS.md#enable-the-agent) separately. Preserve a compatible full backup before the first queued operation upgrades the inventory to schema 24. For an existing agent follow the [upgrade order](JOBS.md#upgrade-order). The [Vue dashboard](ARCHITECTURE.md#dashboard-delivery) and API are planned. The Vue 3 + Nuxt UI + Vite build will ship as static files, so operators will not need to install Node.js to serve the dashboard.

## Updating existing v0.2 previews

Before [promoting](CLI.md#promote-a-tested-release), save a compatible host backup and retain this build. Promotion requires schema 19. Enabling a [production worker](CLI.md#production-processes) requires at least schema 20. Enabling the application scheduler requires schema 21. Keep a compatible backup before enabling it. Older binaries that lack the corresponding schema cannot read it. For [whole-host restore](BACKUP-RECOVERY.md#fresh-server-drill), complete a fresh installation with its own recovery export and stop before registering any sites. Both whole-host restore and [single-site import](BACKUP-RECOVERY.md#restore-a-site-without-overwriting-production) require at least schema 22. Before importing a site on an existing host, preserve its inventory and application data.

Save a compatible backup. After installing this CLI on an earlier development host, inspect [managed integration controls](CLI.md#staging-integration-controls). Remove conflicting keys and rebuild images that contain live service settings. Replace existing staging containers with a fresh deployment. An existing process keeps its original environment. Discard old private candidates. If a stopped preview predates these controls, preserve any test data you need and [recreate the preview](CLI.md#refresh-a-preview).

The next successful route change adds browser restrictions to existing previews. On a host with only static previews, deploy and activate the approved snapshot again. Verify the preview headers before admitting testers.

## Upgrading managed routes

Before moving to `v0.2.2-dev`, retain the previous binary, configuration, inventory and application data together. The first route change converts static and proxy routes from an exact earlier Keelstead Caddyfile to [per-site markers](DEPLOYMENT.md#switching-traffic). A promotion preview leaves the file in place. The CLI refuses unrecognized edits. Review any mismatch before proceeding.

Allow one reload for the whole conversion, even if the host has multiple sites. Opening or idle connections on any site can reset. After an interrupted switch, run `keelstead site reconcile` and check each site's HTTPS response and revision. If it reports an interrupted deletion, preview and confirm that deletion again. Keep the upgraded binary with the new configuration. An older binary cannot manage the marker format for static and proxy sites.

## Upgrading a v0.1.6 test host

Save a [compatible backup and binary](BACKUP-RECOVERY.md#choose-the-operation) first. The development CLI requires a new staging rule even if you only deploy production containers. Install the new binary, review the proposed policy, then apply and check it.

```bash
keelstead network protect
keelstead network protect --apply
keelstead doctor
```

The installer journal skips completed steps. The explicit upgrade replaces the original v0.1.6 rules file only when its contents, owner and mode match. Review custom changes manually. Applying this policy updates the Keelstead table without restarting Docker. Existing v0.1.6 production bridges keep their names. The [v0.2.1 VPS drill](milestones/v0.2.1.md#vps-upgrade-and-public-cutover) verified this upgrade and then advanced the inventory to schema 22 during a single-site restore. Before reverting the CLI, restore the matching inventory and policy together. Never remove staging protection while previews are running.

## Upgrading a v0.1.5 test host

Keep a current [backup and matching binary](BACKUP-RECOVERY.md) before any write. A v0.1.5 binary cannot open schema 12 or later. Finish outstanding deployments and one-off commands. Install the new CLI and ensure the Ubuntu `nftables` and `iproute2` packages are present. On an existing installation the completed installer journal skips setup. Preview the policy, check that the `10.246.0.0/16` application pool fits the host network, then apply it explicitly.

```bash
keelstead network protect
keelstead network protect --apply
keelstead doctor
```

Use the corrected development build from `a707d6e` or later. The earlier build restarted Docker when applying the policy. Check Docker's start time with `systemctl show docker --property=ActiveEnterTimestamp` before and after applying it. Reapplying the policy should leave the timestamp unchanged. See the [VPS upgrade results](milestones/v0.1.6.md#vps-upgrade).

The policy installs its own nftables table and systemd service. It leaves existing bridges in place. Restart each container site through `keelstead site restart DOMAIN` after confirming registry access and capacity. This creates a protected replacement. Check status and readiness before proceeding to the next site. Discard and recreate any old private candidates. The next route update migrates an exact v0.1.5 Caddyfile to include public redirects. Keep inbound SSH access and allow TCP 80 and 443 for public HTTP and HTTPS where appropriate. Existing operator edits still require review.

## 1. Prepare recovery on the workstation

Use a dedicated [age identity](https://age-encryption.org/) on a trusted computer. Keep the private identity in a protected store separate from the downloaded export. Give the server only the public recipient. For an existing identity, skip key generation.

```bash
umask 077
age-keygen -o "$HOME/keelstead-test.identity"
age-keygen -y "$HOME/keelstead-test.identity"
```

The default flow lets your workstation pull an encrypted file over SSH. The VPS never needs to connect to your computer. For a pre-mounted recovery volume, see [unattended setup](#unattended-setup).

## 2. Build and transfer the CLI

On the workstation, use Go 1.26.12 or newer. Set `TARGET` to a trusted root SSH alias and select the server architecture. These examples use an AMD64 server.

```bash
TARGET=keelstead-test
ARCH=amd64
CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -trimpath -o "bin/keelstead-linux-$ARCH" ./cmd/keelstead
shasum -a 256 "bin/keelstead-linux-$ARCH"
scp "bin/keelstead-linux-$ARCH" "$TARGET:keelstead.new"
ssh "$TARGET" 'sha256sum keelstead.new'
```

Compare the checksums before continuing. On a fresh host, put the binary on the executable path. If Keelstead is already installed, use the installed binary for a retry.

```bash
ssh "$TARGET" 'test ! -e /usr/local/bin/keelstead && install -m 0755 keelstead.new /usr/local/bin/keelstead'
ssh "$TARGET" 'keelstead version && keelstead install --dry-run'
```

The preview checks the OS, installation prerequisites, known packages and paths, and local TCP listeners on ports 80, 443, 2019, 5432 and 8080. It does not write a journal, fetch keys, run APT or start services. APT resolves exact package versions and dependency upgrades during installation. Package removals are disabled. Use a clean VM if existing software is detected.

## 3. Run the installer

```bash
ssh -t "$TARGET" 'keelstead install'
```

Paste the public recipient, review the proposed changes and confirm. The installer reads prompts from the terminal. It runs the following phases and then calls `doctor`.

| Phase | Changes |
|---|---|
| Repositories | Check signing key downloads against pinned SHA-256 values and configure source-specific APT keyrings for [Docker](https://docs.docker.com/engine/install/ubuntu/) and [Caddy](https://caddyserver.com/docs/install). |
| Configuration | Enable [Docker live restore](https://docs.docker.com/engine/daemon/live-restore/) and bind the initial Caddy response to `127.0.0.1:8080`. |
| Packages | Install Docker Engine, the Docker CLI, containerd, Caddy and Ubuntu PostgreSQL 16. SQLite is embedded. |
| Services | Enable and start Docker, Caddy and PostgreSQL through systemd. Verify Docker responds, Caddy is active and PostgreSQL accepts connections before initialization. |
| Initialization | Create the inventory, local encryption key and encrypted recovery export. |

Keelstead leaves SSH and UFW configuration alone. The installer also installs `iproute2` and `nftables` and enables `keelstead-network.service` before Docker at boot. [Bridge policy](SECURITY.md#private-container-settings) applies to new application bridges. Docker manages [bridge networking and firewall rules](https://docs.docker.com/engine/network/packet-filtering-firewalls/). Keep a second working SSH session during testing. The installer opens no dashboard and deploys no sites. Public activation is a separate command.

Exit code **3** means recovery confirmation is pending. Continue with the download. Exit code **1** means a check or operation failed. Read the output and fix the reported problem before retrying.

## 4. Download and confirm recovery

Run these commands on the workstation. Use a new, private directory outside the repository. The verification step discards decrypted bytes without displaying them. Keep the export in durable independent storage before confirming.

```bash
umask 077
EXPORT_DIR=$(mktemp -d "$HOME/keelstead-recovery.XXXXXXXX")
FILE="$EXPORT_DIR/recovery.age"
ssh -T "$TARGET" 'keelstead recovery export' > "$FILE" &&
  age --decrypt -i "$HOME/keelstead-test.identity" "$FILE" > /dev/null &&
  shasum -a 256 "$FILE"
```

After successful verification, confirm the checksum of the downloaded file. A matching checksum confirms byte equality. It cannot prove that storage will remain available.

```bash
CHECKSUM=$(shasum -a 256 "$FILE" | awk '{print $1}')
ssh "$TARGET" "keelstead recovery confirm --sha256 $CHECKSUM"
ssh "$TARGET" 'keelstead recovery status && keelstead doctor'
```

Before confirmation, interrupted transfers can be retried and return the same ciphertext. A wrong checksum leaves the export pending. Confirmation clears the pending copy in SQLite. Further downloads are unavailable. Keep the private identity and export separate and run the [recovery drill](SECURITY.md#recovery-drill).

## Unattended setup

On the server, create `install.yaml` with one public recipient. Replace the example value. Unknown fields and multiple YAML documents are rejected.

```yaml
recipient: "age1..."
# Optional, for an independently mounted recovery volume
# recovery_dir: /mnt/recovery
```

```bash
keelstead install --dry-run --config install.yaml
keelstead install --non-interactive --config install.yaml
```

Omit `recovery_dir` to use the same download and confirmation flow. With a [protected mount](SECURITY.md#preparing-recovery), the installer writes the encrypted file directly and checks the saved bytes. Verify off-host decryption independently. The private identity stays off the server in both modes.

## Interruptions and retries

The root-only journal at `/var/lib/keelstead-installer/install.json` records the current phase and public recovery settings. Use the same installation command and settings after an interruption. A retry checks files from prior configuration phases for changes. A completed install skips provisioning and runs diagnostics again. The journal and SQLite inventory have different roles. Inspect failures before changing either.

If a service fails, inspect its systemd status and journal. The installer stays at `services` until each check passes. For Caddy configuration errors, verify that the service account can traverse `/etc/caddy` and read `Caddyfile`. The installer sets new service configuration directories to `0755` even under a restrictive umask. Keelstead keeps its own inventory and key directories private.

If APT reports a partially configured package or a repository key changes, resolve the package or trust issue before retrying. The installer does not remove unrelated software, force a package repair or roll back every package change. A lost host key requires the [recovery procedure](SECURITY.md#recovery-drill).

## After installation

Check `keelstead version`. With `v0.1.6`, try the [local static exercise](milestones/v0.1.4.md#try-it-locally) or [Go exercise](milestones/v0.1.3.md#try-a-go-service) after recovery confirmation. Before upgrading an existing test server, [preserve compatible state](BACKUP-RECOVERY.md#choose-the-operation). Ordinary application operations can advance the inventory to schema 16. In v0.3.3-dev.9, [preparing and allocating staging](CLI.md#prepare-a-staging-copy) can advance it to 17 and 18 respectively. Back up the inventory and corresponding host state before these writes. The optional [CI setup](CI-CD.md#prepare-the-host) requires an operator-installed SSH grant. The installer leaves existing SSH access untouched. The first static publication creates `/srv/keelstead-public/` separately from private site storage. Provisioning a database updates the PostgreSQL 16 main cluster's `pg_hba.conf` and reloads its authentication rules.

The signed download bootstrap, upgrade and uninstall commands are future work. See the [roadmap](ROADMAP.md).
