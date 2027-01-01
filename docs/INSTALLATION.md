# Install Keelstead on a fresh Ubuntu server

[CLI](CLI.md) · [Recovery policy](SECURITY.md#v01-secret-storage-and-recovery) · [v0.1.1a checklist](milestones/v0.1.1a.md)

**Development build.** Use a disposable Ubuntu 24.04 LTS VM with systemd, AMD64 or ARM64, root access, working DNS, trusted CA certificates and outbound access to the package repositories. Keep the provider console available. Installation changes system packages and networking. Existing hosting stacks and production servers are outside this test.

For the [human walkthrough](OPERATOR-CHECKLIST.md) before user invitations, build the intended commit from a clean checkout. A local Ubuntu VM with its own disk and systemd is suitable. The [v0.3 closing acceptance](ACCEPTANCE-v0.3.md) followed this guide with v0.3.14 on complete Ubuntu machines.

The current installer sets up the CLI and hosting services. A new server starts at the [current inventory](#the-inventory-of-a-new-server). Enable the [optional local agent](JOBS.md#enable-the-agent) separately. Preserve a compatible full backup before the first queued operation upgrades the inventory to schema 24. For an existing agent follow the [upgrade order](JOBS.md#upgrade-order). The API is optional and the [Vue dashboard](ARCHITECTURE.md#dashboard-delivery) is planned. The Vue 3 + Nuxt UI + Vite build will ship as static files, so operators will not need to install Node.js to serve the dashboard.

## Updating existing v0.2 previews

Before [promoting](CLI.md#promote-a-tested-release), save a compatible host backup and retain this build. Promotion requires schema 19. Enabling a [production worker](CLI.md#production-processes) requires at least schema 20. Enabling the application scheduler requires schema 21. Keep a compatible backup before enabling it. Older binaries that lack the corresponding schema cannot read it. For [whole-host restore](BACKUP-RECOVERY.md#fresh-server-drill), complete a fresh installation with its own recovery export and stop before registering any sites. Both whole-host restore and [single-site import](BACKUP-RECOVERY.md#restore-a-site-without-overwriting-production) require at least schema 22. Before importing a site on an existing host, preserve its inventory and application data.

Save a compatible backup. After installing this CLI on an earlier development host, inspect [managed integration controls](CLI.md#staging-integration-controls). Remove conflicting keys and rebuild images that contain live service settings. Replace existing staging containers with a fresh deployment. An existing process keeps its original environment. Discard old private candidates. If a stopped preview predates these controls, preserve any test data you need and [recreate the preview](CLI.md#refresh-a-preview).

The next successful route change adds browser restrictions to existing previews. On a host with only static previews, deploy and activate the approved snapshot again. Verify the preview headers before admitting testers.

## Upgrading managed routes

Before moving to `v0.2.2-dev`, retain the previous binary, configuration, inventory and application data together. The first route change converts static and proxy routes from an exact earlier Keelstead Caddyfile to [per-site markers](DEPLOYMENT.md#switching-traffic). A promotion preview leaves the file in place. The CLI refuses unrecognized edits. Review any mismatch before proceeding.

Allow one reload for the whole conversion, even if the host has multiple sites. Opening or idle connections on any site can reset. After an interrupted switch, run `keelstead site reconcile` and check each site's HTTPS response and revision. If it reports an interrupted deletion, preview and confirm that deletion again. Keep the upgraded binary with the new configuration. An older binary cannot manage the marker format for static and proxy sites.

## Upgrading to v0.4.2

Earlier versions left one Linux setting off, and a visitor who connected while Caddy reloaded its routes could be dropped. After installing the new programs, `keelstead doctor` warns about it and exits with **3**. Review the change, apply it and check again. Nothing restarts.

```bash
keelstead network protect
keelstead network protect --apply
keelstead doctor
```

This writes `/etc/sysctl.d/60-keelstead.conf` with [`net.ipv4.tcp_migrate_req`](https://docs.kernel.org/networking/ip-sysctl.html) on. Keelstead checks all its network files first and changes nothing if someone changed one of them. Returning to v0.4.1 needs no change here.

Two limits to know:

- **HTTP/1.1 is not fully covered.** Browsers use HTTP/2 or later on an HTTPS site, and those visitors are kept. A new HTTP/1.1 connection, for example from a webhook or a monitor, can still be dropped while Caddy reloads.
- **It applies to every program on the server,** not only to Caddy. It matters where several listeners share one port. Linux then moves waiting connections from a listener that closes to another one, and its documentation warns that this may crash a program if the two have different settings. If the server runs other services that share a port, check that their listeners are set up alike before you apply it.

## Upgrading to v0.4.5

Keelstead installs the Composer packages of PHP projects. That needs the Composer program of the release package and network rules of its own. Without them everything else keeps working, `keelstead doctor` warns, and only Composer is refused. In the unpacked package:

```bash
sha256sum -c SHA256SUMS
install -D -m 0644 composer.phar /usr/local/lib/keelstead/composer.phar
keelstead network protect
keelstead network protect --apply
keelstead doctor
```

This writes `/etc/keelstead-composer.nft` and `keelstead-composer.service`. The rules of the sites stay as they are, and nothing restarts. The new service also loads the rules of the sites again after a restart or reload of `nftables.service`. Until you run this, `keelstead doctor` warns. Repeat the first `install` with every release that brings another Composer: Keelstead accepts only the exact file of its own release.

## Upgrading to v0.6.1

Keelstead installs the packages of Python projects with [uv](https://docs.astral.sh/uv/). It is one more file of the release package. Without it everything else keeps working, `keelstead doctor` warns, and only Python packages are refused. In the unpacked package:

```bash
sha256sum --strict -c SHA256SUMS
install -D -o root -g root -m 0755 uv /usr/local/lib/keelstead/uv
keelstead doctor
```

It uses the network rules of [v0.4.5](#upgrading-to-v045), which stay as they are. Repeat the `install` with every release that brings another uv: Keelstead accepts only the exact file of its own release.

## Upgrading to v0.7.1

Keelstead manages WordPress with [WP-CLI](https://wp-cli.org). It is one more file of the release package. Without it everything else keeps working, `keelstead doctor` warns, and only new WordPress sites and changes to them are refused. In the unpacked package:

```bash
sha256sum --strict -c SHA256SUMS
install -D -o root -g root -m 0644 wp-cli.phar /usr/local/lib/keelstead/wp-cli.phar
keelstead doctor
```

Repeat the `install` with every release that brings another WP-CLI: Keelstead accepts only the exact file of its own release.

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

**With a release package**, compare its SHA-256 with the [release record](milestones/v0.8.1.md#package-identity) and use it instead of building. It also holds the agent, the API and their units.

```bash
TARGET=keelstead-test
PACKAGE=keelstead-v0.8.1-linux-amd64.tar.gz
shasum -a 256 "$PACKAGE"
ssh "$TARGET" 'umask 077 && mkdir keelstead-package && tar -xzf - -C keelstead-package' < "$PACKAGE"
ssh "$TARGET" 'cd keelstead-package && sha256sum -c SHA256SUMS && test ! -e /usr/local/bin/keelstead && install -m 0755 keelstead /usr/local/bin/keelstead'
ssh "$TARGET" 'cd keelstead-package && install -D -m 0644 composer.phar /usr/local/lib/keelstead/composer.phar && install -D -m 0755 uv /usr/local/lib/keelstead/uv && install -D -m 0644 wp-cli.phar /usr/local/lib/keelstead/wp-cli.phar'
ssh "$TARGET" 'keelstead version && keelstead install --dry-run'
```

**To build from source**, follow the rest of this step.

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

To install Composer packages for PHP projects, also copy `composer.phar` to `/usr/local/lib/keelstead/`, owned by root. [This file](../internal/composer/program.json) names its version, address and SHA-256. For Python projects do the same with `uv`, executable, from the archive that [this file](../internal/wheel/program.json) names. For WordPress copy `wp-cli.phar`, which [this file](../internal/wordpress/program.json) names.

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
| Services | Enable and start Docker, Caddy and PostgreSQL through systemd. Verify Docker responds, Caddy is active and PostgreSQL accepts connections before initialization. Turn on [one Linux setting](#upgrading-to-v042) so visitors are not dropped when routes change. |
| Initialization | Create the inventory, local encryption key and encrypted recovery export. |

Keelstead leaves SSH and UFW configuration alone until you turn on the [firewall](SECURITY.md#the-firewall-of-the-server) in the dashboard. The installer also installs `iproute2` and `nftables` and enables `keelstead-network.service` before Docker at boot. [Bridge policy](SECURITY.md#private-container-settings) applies to new application bridges. Docker manages [bridge networking and firewall rules](https://docs.docker.com/engine/network/packet-filtering-firewalls/). Keep a second working SSH session during testing. The installer opens no dashboard and deploys no sites. Public activation is a separate command.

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

## The inventory of a new server

A new installation starts at the current inventory, 40. [WordPress](DEPLOYMENT.md#wordpress), Node.js sites, [Python sites](DEPLOYMENT.md#python-http-service), [Go sites from a finished program](DEPLOYMENT.md#a-go-site-from-a-finished-program), [release folders](CLI.md#release-folders), the [one-form site setup](CLI.md#inventory-schema-29), [several databases for one site](CLI.md#inventory-schema-30), [two-factor login](SECURITY.md#two-factor-login), [cron jobs](CLI.md#cron-jobs), [PHP sites from files](CLI.md#inventory-schema-33), [CI set up in the dashboard](CLI.md#inventory-schema-34), [Node.js sites from a finished build](DEPLOYMENT.md#a-nodejs-site-from-a-finished-build) and [static sites from finished files](DEPLOYMENT.md#a-static-site-from-finished-files) work at once. No upgrade or backup is needed first.

- **A new server cannot run a release older than v0.8.1.** Older programs refuse inventory 40 and queue 8. There is no earlier state to go back to.
- **An existing server keeps its version.** Installing newer programs or running `keelstead init` again changes nothing. Follow the upgrade guide [to v0.4.1](UPGRADE-v0.4.1.md), then [to v0.4.2](UPGRADE-v0.4.2.md), then [to v0.4.3](UPGRADE-v0.4.3.md), then [to v0.4.4](UPGRADE-v0.4.4.md), then [to v0.4.5](UPGRADE-v0.4.5.md), then [to v0.4.6](UPGRADE-v0.4.6.md), then [to v0.4.7](UPGRADE-v0.4.7.md), then [to v0.4.8](UPGRADE-v0.4.8.md), then [to v0.5.1](UPGRADE-v0.5.1.md), then [to v0.5.2](UPGRADE-v0.5.2.md), then [to v0.6.1](UPGRADE-v0.6.1.md), then [to v0.7.1](UPGRADE-v0.7.1.md) and then [to v0.8.1](UPGRADE-v0.8.1.md).
- **To receive a [whole-host restore](BACKUP-RECOVERY.md#run-the-private-restore),** stop here. Add no site, take no backup and submit no job first.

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

Check `keelstead version`. With `v0.1.6`, try the [local static exercise](milestones/v0.1.4.md#try-it-locally) or [Go exercise](milestones/v0.1.3.md#try-a-go-service) after recovery confirmation. Before upgrading an existing test server, [preserve compatible state](BACKUP-RECOVERY.md#choose-the-operation). Ordinary application operations can advance the inventory to schema 16. In v0.3.4-rc.1, [preparing and allocating staging](CLI.md#prepare-a-staging-copy) can advance it to 17 and 18 respectively. Back up the inventory and corresponding host state before these writes. The optional [CI setup](CI-CD.md#prepare-the-host) requires an operator-installed SSH grant. The installer leaves existing SSH access untouched. The first static publication creates `/srv/keelstead-public/` separately from private site storage. Provisioning a database updates the PostgreSQL 16 main cluster's `pg_hba.conf` and reloads its authentication rules.

The signed download bootstrap, upgrade and uninstall commands are future work. See the [roadmap](ROADMAP.md).

## Optional management probe

**Development only · v0.3.4-rc.1.** For an existing dev.9 host follow the [upgrade and rollback runbook](UPGRADE-v0.3.4.md) first. This installs the [management service](milestones/v0.3.4-step-d.md). A signed-in operator can inspect environments, request a single-environment backup and inspect their own backup jobs. The agent upgrades a drained schema 2 or 3 queue to schema 4. Keep a matching offline copy before starting it. The probe URL still serves a fixed health response. The base installer leaves it off. Before upgrading a review host, disable any earlier probe, follow the [agent upgrade order](JOBS.md#upgrade-order) and keep an independent root SSH session open. Preserve a verified full backup and compatible state. Never import the source host's management policy onto a restore target.

Use the matching Linux development package on a disposable Ubuntu 24.04 system. After initialization and recovery confirmation, verify the package against the independently supplied checksum. Install the matching CLI and agent using the [agent instructions](JOBS.md#enable-the-agent). Then, as root from the unpacked package, check that `keelstead-api` is an unused local identity or the dedicated account from a prior installation. Never reuse another service's account.

```bash
sha256sum -c SHA256SUMS
./keelstead-api version
install -m 0755 keelstead-api /usr/local/bin/
install -D -m 0644 keelstead-api.sysusers /etc/sysusers.d/keelstead-api.conf
install -D -m 0644 keelstead-api.tmpfiles /etc/tmpfiles.d/keelstead-api.conf
systemd-sysusers /etc/sysusers.d/keelstead-api.conf
systemd-tmpfiles --create /etc/tmpfiles.d/keelstead-api.conf
install -m 0644 keelstead-api.service keelstead-api.socket /etc/systemd/system/
install -m 0644 keelstead-password.socket keelstead-password@.service /etc/systemd/system/
install -m 0644 keelstead-archive.socket keelstead-archive@.service /etc/systemd/system/
install -m 0644 keelstead-files.socket keelstead-files@.service /etc/systemd/system/
install -m 0644 keelstead-sftp.service /etc/systemd/system/
install -m 0644 keelstead-firewall-undo.service keelstead-firewall-undo.timer /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now keelstead-password.socket keelstead-archive.socket keelstead-files.socket
keelstead agent status
keelstead doctor
# First setup only, from an interactive root terminal
keelstead operator create
keelstead api enable
```

Use [operator reset or revoke](CLI.md#management-probe) for an existing account. The password socket serves root and stays available for offline recovery. Its isolated helper runs once per password. The archive socket, from v0.4.5, starts a helper of its own for each ZIP or GitHub archive. systemd gives that helper a user of its own for as long as it runs, so there is no account to create. Without it every site keeps working, but no PHP files can be unpacked, and `keelstead doctor` says so. The file socket, from v0.4.7, starts a helper for each work with the files of a site. Its user `keelstead-files` comes from the same sysusers file as the user of the API service, so install that file again when you upgrade. Without the helper only the page **Files** does not open. Do not enable `keelstead-sftp.service`: the agent starts it with the first [SFTP account](SECURITY.md#sftp-accounts) and after each restart of the server, once the folders are in place. It uses the OpenSSH server that Ubuntu already has, at port 2222. If your provider has a firewall, or you use UFW, open that port yourself. Do not enable the two `keelstead-firewall-undo` units, from v0.8.1, either: the agent does that with the first [firewall change](SECURITY.md#the-firewall-of-the-server) that could lock you out. Keep the two runtime directories owned by root. Do not start the service directly or edit the Caddyfile. Caddy connects to a systemd socket. The API service can only use Unix sockets. The main agent has a separate bounded listener for this channel. If the account or runtime directories are wrong, repair the dedicated account and reapply the tmpfiles definition. The CLI and jobs remain available.

### Open the dashboard at your own domain

**New in v0.8.1. Recommended, not required.** Create the [first account](SECURITY.md#the-first-account) through the [SSH tunnel](#reach-the-probe-from-a-workstation). Then give the dashboard a name that you can remember, with a certificate that every browser accepts:

1. At your DNS provider, point a domain such as `panel.example.com` to this server. Point `*.panel.example.com` here too if private sites should open without the tunnel.
2. In the dashboard open **Security → Panel access**, enter it as **Panel domain** and choose **Turn on**. Keelstead gets the certificate and renews it.

From then on everybody can open the sign-in page, and only the password of an account keeps strangers out. Two-factor login, basic authentication and **Only these networks** are there if you want more. A domain does not hide the address of the server, unless a proxy such as Cloudflare is in front of it. [What holds at the public address](SECURITY.md#the-public-address-of-the-dashboard) has the details.

The tunnel always works, also if something is wrong with the domain or the certificate. Without a panel domain it is the only way in.

### Reach the probe from a workstation

Keep the printed URL and SHA-256 fingerprint. Replace `HOST` with the SSH destination. Verify the SSH host key. In one terminal keep the following tunnel running.

```bash
ssh -N -o ExitOnForwardFailure=yes -L 127.0.0.1:9443:127.0.0.1:9443 root@HOST
```

In another terminal, download only the public certificate and compare the printed digest with the one from `keelstead api enable`. Stop on any mismatch. Enter the exact printed URL, including its server-specific `.localhost` name and port. The expected response is `{"status":"inert"}`.

```bash
ssh root@HOST 'cat /var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt' > keelstead-review-ca.crt
openssl x509 -in keelstead-review-ca.crt -outform DER | shasum -a 256
read -r PROBE_URL
curl --noproxy '*' --cacert keelstead-review-ca.crt "$PROBE_URL"
```

**Do not trust this CA system-wide or import it into the macOS Keychain.** Its signing key lives on the VPS and can sign for any hostname. Use `--cacert` for a single request or a fresh, disposable Firefox profile used exclusively for this server. Firefox 161.0 on macOS resolved the server-specific `.localhost` name and used a profile-local certificate database in the lab.

1. Use `about:profiles` to create and launch a separate profile. Keep browser sync off. Set `security.enterprise_roots.enabled` to `false` in `about:config` and check that no device policy overrides it.
2. In that profile open Settings → Privacy & Security → Certificates → View Certificates → Authorities → Import. Choose the verified certificate and trust it for websites only in this profile. Never browse other sites in this profile. Do not accept a certificate exception.
3. Visit the exact probe URL through the tunnel. A different hostname, scheme or port is outside the supported origin. Close the tunnel and remove the disposable profile after review. The lab tested profile-local NSS trust and a loopback relay. The menu steps and a remote SSH tunnel still need an operator walkthrough.

### Port conflicts and shutdown

Port 9443 is optional, so it does not block installation. `doctor` warns about conflicts and enablement checks both loopback TCP and UDP before changing the configuration. A successful toggle normally reloads Caddy once, which can drop opening or idle connections. Repeating the setting requires no reload.

**If another process takes 9443 while Caddy is stopped, the entire web server can fail to start.** From the root SSH session run `keelstead api disable`. This stops the socket and service before waiting for the writer. It prints the blocker and waits until admitted or interrupted. If Ctrl-C withdraws a waiting disable, the socket stays closed. Run `keelstead api disable` again before enabling. A stopped Caddy has its failed-start counter cleared before restart. It removes only the recognized management block and asks systemd to start Caddy if necessary, even during an unfinished customer operation. Once Caddy is active, run `keelstead site reconcile` for an unfinished switch, power change or command. For a pending retirement, repeat the deletion preview and confirmation. Check `systemctl is-active caddy`, a customer URL and `keelstead doctor`. A warning remains while the port is occupied. Resolve ownership of the port before enabling again. If a toggle left a pending record, the next writer recovers it to off. After any interruption run `keelstead api disable` again. It checks both systemd units even if policy already says `off`. Doctor warns about active or enabled units under an off policy. An empty or damaged `/etc/keelstead/api.state` can be repaired by disable when the file is private and the Caddyfile is recognized. Manual route edits and unsafe state files require operator attention.

Keelstead reserves every `ks-<uuid>.localhost` hostname across all ports because browsers share cookies across ports. Before enabling, retire conflicting legacy sites or migrate them to another hostname. The check includes future restore cutover names. With the right TLS name, a request for a different HTTP host on the management port receives 421.

If audit storage fails during shutdown, verify the socket is inactive, fix the storage problem and repeat disable to finish revocation before enabling again. Follow the [queue rollback procedure](JOBS.md#upgrade-order). Disable the listener before reverting to a build that does not recognize it. Stop the API socket and service before removing the optional units. Remove only Keelstead-owned runtime paths and the dedicated account after checking that no other service depends on them. Leave `keelstead-agent.service` and its private socket intact.
