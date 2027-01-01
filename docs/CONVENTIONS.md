# Keelstead naming conventions

[README](../README.md) · [Architecture](ARCHITECTURE.md) · [Contributing](CONTRIBUTING.md)

Use **Keelstead** in prose and `keelstead` in commands, paths and package names. This guide defines the names to use across the project. Update it alongside any change to a public name or installation path.

## Project and domains

| Purpose | Name | Status |
|---|---|---|
| Product | Keelstead | Adopted |
| Website | `keelstead.dev` | Domain registered. Website planned. |
| Documentation | `docs.keelstead.dev` | Planned. Use the [local guides](../README.md#documentation) for now. |
| Demo | `demo.keelstead.dev` | Planned |
| Installer | `get.keelstead.dev` | Planned. No installer has been released. |

Use `example.com` and its subdomains for hosted sites in examples. Keep the project domains for Keelstead itself. See the [branding policy](../TRADEMARKS.md) for guidance on naming independent services and forks.

## Source and images

The Go module path, the GitHub organization and the repository are in use. The registry holds the PHP images below.

| Purpose | Name |
|---|---|
| GitHub organization | `keelstead` |
| Main repository | `keelstead/keelstead` |
| Go module | `github.com/keelstead/keelstead` |
| Container registry namespace | `ghcr.io/keelstead` |
| PHP images for sites from files | `ghcr.io/keelstead/php`, with a tag for each PHP version such as `8.5` |

Hosted Go applications keep their own module paths. The PHP images run the code of [sites from files](../packaging/php/Dockerfile) and are [published by hand](CONTRIBUTING.md#publishing-the-php-images). They are no base for your own image. Publish the finished application to the operator’s chosen registry and [deploy it by digest](CI-CD.md#ssh-protocol-and-recovery).

## Commands and services

| Purpose | Name | First planned use |
|---|---|---|
| CLI | `keelstead` | v0.1 |
| CLI binary | `/usr/local/bin/keelstead` | v0.1 |
| Composer program | `/usr/local/lib/keelstead/composer.phar` | v0.4.5 |
| uv, which installs Python packages | `/usr/local/lib/keelstead/uv` | v0.6.1 |
| WP-CLI, which manages WordPress | `/usr/local/lib/keelstead/wp-cli.phar` | v0.7.1 |
| API service | `keelstead-api` | v0.3.4 Step A, systemd unit `keelstead-api.service` |
| Server agent | `keelstead-agent` | Optional v0.3.1 host executable |
| Agent service | `keelstead-agent` | Optional v0.3.1 systemd unit `keelstead-agent.service` |
| Operator dashboard | Vue dashboard | Proposed v0.3.5, static assets built with Vue 3 + Nuxt UI + Vite |

The [CLI](CLI.md) runs locally in v0.1 and v0.2. Neither release requires an API or agent. See [process boundaries](ARCHITECTURE.md#process-boundaries) for how the services work together from v0.3.

## Host paths

The installer, CLI and optional [local agent](JOBS.md) use these paths on Ubuntu.

| Purpose | Path | Contents |
|---|---|---|
| Configuration directory | `/etc/keelstead/` | Host configuration |
| Configuration file | `/etc/keelstead/keelstead.yaml` | Generated server ID and key version |
| Off-site destination | `/etc/keelstead/offsite.json` | Optional root-only connection settings, excluded from backups |
| Local backup sets | `/var/lib/keelstead/backups/ID/` | Encrypted archive and private receipt |
| Host encryption key | `/etc/keelstead/key-v2` (existing v1 hosts keep `key-v1`) | Root-only binary key, kept out of inventory and site backups |
| Installation journal | `/var/lib/keelstead-installer/install.json` | Root-only phase and public recovery settings before SQLite is available |
| Application data | `/var/lib/keelstead/` | Persistent Keelstead state |
| SQLite database | `/var/lib/keelstead/keelstead.db` | Inventory, deployment revisions and job history |
| Drafts, cron runs and command output | `/var/lib/keelstead/activity.db` | In no backup. Safe to lose |
| Cron start lock | `/var/lib/keelstead/cron.lock` | Empty. Held while a cron job starts. In no backup |
| Last cron minute | `/var/lib/keelstead/cron.minute` | The last minute the agent looked at, to record missed runs. In no backup |
| Agent queue | `/var/lib/keelstead/queue.db` | Local requests and status, excluded from host restores |
| Metric history | `/var/lib/keelstead/metrics/history.bin` | Seven days of host CPU, memory, disk and load, fixed size, excluded from host backups |
| Agent socket | `/run/keelstead/agent.sock` | Root-only Unix socket |
| Management policy | `/etc/keelstead/api.state` | Local toggle state, excluded from host restore |
| State of the public address | `/etc/keelstead/panel.state` | `off`, the domain, or `pending` and the domain while it changes. Without the file the address is off. Nothing in it can close the tunnel. In no backup. From v0.8.1 |
| Management origin | `https://ks-<server-uuid>.localhost:9443` | Opt-in Caddy listener on loopback |
| Password helper socket | `/run/keelstead-password.sock` | Root only, activates `keelstead-password@.service` |
| Archive helper socket | `/run/keelstead-archive.sock` | Root only, activates `keelstead-archive@.service`. From v0.4.5 |
| File helper socket | `/run/keelstead-files.sock` | Root only, activates `keelstead-files@.service`. From v0.4.7 |
| Settings of the SFTP service | `/etc/keelstead-sftp/` | Its own identity `host_key`, one file for the key of each active account in `keys/`, and the empty home of their users. Keelstead writes it, for `keelstead-sftp.service`. In no backup. From v0.4.7 |
| What SFTP accounts see | `/run/keelstead-sftp/USERNAME/` | The folders of the site, shown with the number of the account. Gone after a restart of the server, until the agent runs. From v0.4.7 |
| Users of SFTP accounts | `/etc/passwd`, `/etc/group` | Numbers 70000 to 79999, with the comment `Keelstead SFTP of site ID`. From v0.4.7 |
| Firewall change that waits | `/var/lib/keelstead/firewall/` | What `keelstead-firewall-undo.service` takes back after two minutes. In no backup. From v0.8.1 |
| Trash of a site | `/srv/keelstead/sites/APPLICATION_ID/ID/trash/` | Beside its uploads, only for root. In no backup. From v0.4.7 |
| Management HTTP socket | `/run/keelstead-http/api.sock` | v0.3.4 Step A, Caddy to API |
| Restricted agent socket | `/run/keelstead-control/api.sock` | v0.3.4 Step A, API to agent |
| Logs | `/var/log/keelstead/` | Keelstead log files |
| Runtime directory | `/run/keelstead/` | Temporary files and local service sockets |
| Sites directory | `/srv/keelstead/sites/` | Private site data and future persistent uploads |
| Waiting files | `/srv/keelstead/incoming/` | Root only. ZIP files on their way and checks. Ends after 24 hours. In no backup |
| Prepared files | `/srv/keelstead/files/DIGEST/app/` | Root only above `app`. The unpacked files of versions and finished checks |
| Composer downloads of a site | `/srv/keelstead/sites/APPLICATION_ID/SITE_ID/packages/` | At most 500 MiB, for this site only. In no backup |
| Composer work folder | `/srv/keelstead/packages/` | Empty unless Composer runs. A file of 1 GiB with its own file system |
| Composer lock | `/var/lib/keelstead/packages.lock` | Empty. Held while Composer runs. In no backup |
| Composer in memory | `/run/keelstead/packages/` | The checked program and, during the download, the access secrets |
| Composer network rules | `/etc/keelstead-composer.nft`, `keelstead-composer.service` | Table `keelstead_composer`, for the bridge `ks-composer` alone |
| Active route | `/etc/caddy/keelstead/DOMAIN/` | `PORT-REVISION.live` for containers or `DIGEST-REVISION.live` for static and proxy sites |
| Proxy bindings | `/etc/caddy/keelstead/.pins/SITE_ID/DIGEST/` | Immutable scheme, dial address and Host for an approved release |
| Served folders | `/etc/caddy/keelstead/.roots/SITE_ID/REVISION/FOLDER/.folder` | Empty file naming the folder one static release serves. A proxy release with files adds its bundle: `REVISION/DIGEST/FOLDER/.folder`. Present only after a site's first release with a folder or files |
| Imported certificates | `/etc/caddy/keelstead/.certificates/ID.crt` and `ID.key` | From v0.4.4. The folder is `root:caddy` with mode `0750`, a key `0640`. Every import has a new ID. Unused files are deleted |
| Site protection | `/etc/caddy/keelstead/.protection/` | From v0.4.7. `root:caddy`, mode `0750`, files `0640`. For each protected site the names and password hashes of its visitors and the secret of Keelstead's own checks, and `cloudflare` with the networks in use. Written again from the inventory |
| Sign-in of visitors | `/var/lib/caddy/keelstead-login.sock` | From v0.4.7, only while a site asks for a password. Caddy compares passwords behind this socket, one at a time for each site. Mode `0600`, user `caddy` |
| Access logs and error logs | `/var/log/caddy/keelstead-ID.log` and `keelstead-errors-ID.log` | Error logs from v0.4.7. Caddy writes and rotates them: up to 100 MiB of access logs and 30 MiB of error logs for each site. In no backup |
| Export of logs | `/var/lib/keelstead/` | A file without a name, up to 100 MB, only while an export runs |
| Published networks | `/run/keelstead/cloudflare.json` | What Cloudflare published at the last daily comparison |
| Static releases | `/srv/keelstead-public/SITE_ID/DIGEST/` | `manifest.json` and the Caddy document root `public/` |

Keep [encryption keys](SECURITY.md#v01-secret-storage-and-recovery) separate from the database and site files. The [recovery guide](BACKUP-RECOVERY.md#capture-a-recoverable-set) defines what to back up.

## Contact addresses

| Purpose | Planned address |
|---|---|
| General inquiries | `hello@keelstead.dev` |
| Private security reports | `security@keelstead.dev` |

Neither mailbox is confirmed as monitored. Do not send sensitive reports until the [security guide](SECURITY.md#distribution-and-reporting) announces a verified private channel.
