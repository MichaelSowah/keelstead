# Keelstead security and trust boundaries

[Roadmap](ROADMAP.md) · [Architecture](ARCHITECTURE.md) · [Recovery](BACKUP-RECOVERY.md)

The v0.1.1 build implements host initialization and key storage. The remaining controls describe later milestones. The first deployment assumes one trusted server owner. An unrelated tenant hosting service would require a separate review.

## Access and isolation

- Keep the browser API unprivileged. Standard [Docker daemon access grants root-level control](https://docs.docker.com/engine/install/linux-postinstall/). Restrict it to the host component and trusted administrators. Never mount the Docker socket into application containers.
- Restrict management actions to recognized operations and validated resource IDs. Resolve mount paths, network bindings and service names from approved records. Keep build and application code out of privileged host processes.
- Separate runtime identities, storage, database roles, queue destinations and configuration by environment. Restrict staging access before activation. Deny live delivery integrations by default.
- Keep production credentials out of build and test jobs. Authorize the [CI deploy job](CI-CD.md) to submit an approved image digest for a specific site and environment over SSH. Verify the host identity. Do not grant shell, Docker, settings, migration or deletion access. An approved image still runs with application privileges, so protect publishing rights separately.
- Run [one-off commands](CLI.md#one-off-application-commands) in a short-lived restricted application container. Authorize migrations separately. Do not persist secret values, raw command arguments or environment file contents in job records.
- For Static Website, publish an explicit build directory with a verified manifest. Reject absolute paths, path traversal, symbolic links and private files such as environment files or repository metadata. Give Caddy read-only access to the release directory. The [Caddy site root](https://caddyserver.com/docs/caddyfile/directives/file_server) alone does not isolate files.
- For Reverse Proxy, restrict targets to operator-approved destinations. Keep management endpoints off limits, separate staging and live destinations, and validate every route change before activation.
- On each managed application database, revoke the default public connection grant and explicitly allow only approved roles. Match the [PostgreSQL privileges](https://www.postgresql.org/docs/current/ddl-priv.html) with [local authentication rules](https://www.postgresql.org/docs/current/auth-pg-hba-conf.html). Test both directions between production and staging. Reserve schema changes for a migration identity.
- Before team access, enforce site-scoped permissions in the API and agent, require strong authentication and log the actor, target, time, outcome and revision for each change. Redact secrets from logs, errors and support bundles.

## v0.1 secret storage and recovery

### Preparing recovery

Before [initialization](CLI.md#host-setup), generate a dedicated [age identity](https://age-encryption.org/) on a separate trusted machine. Keep that identity in an independent recovery store. Supply only its public recipient to Keelstead. The build accepts a single native age public key.

Use an existing, root-owned `0700` directory on separately mounted off-server storage outside the backup set. The mount must support private files, atomic rename without replacement and directory sync. Keelstead rejects common local filesystems, volatile memory mounts and symlinks. It cannot establish physical independence or retention. Confirm both before use.

### What initialization writes

The CLI creates a 32-byte key in `/etc/keelstead/key-v1` and writes one encrypted `keelstead-<server-id>-v1.age` export to the recovery directory. Both files use mode `0600`. Exclude the local key from backups. Keep the export and the private age identity separate. The CLI never displays key bytes.

The inventory records a pending encrypted export until the file is written and checked. A retry compares existing bytes and refuses to overwrite a different file. Once complete, the CLI clears the pending export. Subsequent runs verify the local key against an encrypted server ID in the inventory. Losing the local key after initialization requires recovery. Running `init` again will not create a replacement.

### Recovery drill

Use disposable data. On a separate isolated Ubuntu machine, restore a consistent copy of the inventory and its matching configuration into the [private host directories](CONVENTIONS.md#host-paths). On the trusted recovery machine, decrypt the export to a protected file with `age --decrypt -i IDENTITY -o OUTPUT EXPORT.age`. Never pipe the key to a terminal. Transfer that file securely to the isolated target as `/etc/keelstead/key-v1`, owned by root with mode `0600`. Run `sudo keelstead doctor` and verify the inventory check. Keep the original host offline if using its identity outside an isolated drill.

The automated recovery test also decrypts a scoped fixture with the recovered key. Full site restore and assignment of a fresh server ID are planned for v0.2. The current CLI supports key version 1 only.

### Material and recovery policy

| Material | Where it belongs | Recovery rule |
|---|---|---|
| Site and registry credentials | Encrypt each record separately. Store key versions and references in SQLite. Scope registry pull access separately from application values. | Restore encrypted records with the matching key version. Reissue credentials if their original authority is unavailable. |
| Server encryption key | Root-owned file readable only by the privileged host component | Keep the protected recovery copy off-server. Test it against an encrypted fixture on a replacement host. |
| Backup access and decryption material | Separate operator-controlled recovery store | A fresh host must be able to reach and decrypt the backup without the failed machine. |
| Runtime values | Supply only required values to each service at startup. Treat every published static file and frontend setting as public. | Generate new staging credentials. Never copy production configuration wholesale. |

Use [Go's XChaCha20-Poly1305 implementation](https://pkg.go.dev/golang.org/x/crypto/chacha20poly1305#NewX) with a fresh random nonce for each encryption. Authenticate the owning site, environment, record name and key version as associated data. Keep the nonce and key version with the ciphertext. Reject a record moved to a different scope. For a deliberate migration, verify the original scope before re-encrypting for its new identity.

Exercise rotation and [key recovery](https://cheatsheetseries.owasp.org/cheatsheets/Key_Management_Cheat_Sheet.html) against retained backups. Keep earlier protected keys while their backups remain recoverable. Deleting a site makes encrypted records inactive. A new site reusing its domain receives a new ID and no previous secrets. Local encryption cannot protect a running host from an administrator with full machine control.

## Distribution and reporting

The [planned security address](CONVENTIONS.md#contact-addresses) is `security@keelstead.dev`. **No private reporting channel is verified yet.** Do not send sensitive information to this address or post incident details or customer data in public issues.

Before public beta, test delivery, confirm who monitors the inbox and publish the verified channel here alongside supported release branches and the process for fixes and advisories. No response time has been promised.

Sign release artifacts and publish verification instructions. Test refusal of an unverified package and recovery from an interrupted Keelstead update. Track dependent releases after changes to Go toolchains, PHP builds, base images or frontend dependencies. Use the [tested update path](RUNTIME-MANAGEMENT.md).
