# Upgrade Keelstead from v0.6.1 to v0.7.1

> [v0.7.1](milestones/v0.7.1.md#package-identity) was released on 1 January 2027. The upgrade and the way back before the inventory upgrade were tried on a local ARM64 server with v0.7.1-rc.2. The upgrade then ran on a public AMD64 server with v0.7.1-rc.3. The way back has not run on a public server. Keelstead has no stable public release yet.

**Installing v0.7.1 and upgrading the inventory are separate decisions.** On inventory 38 you can run v0.7.1 as long as you like and still return to v0.6.1. Schema 39 is **one-way**. The queue stays at schema 7.

| | v0.7.1 on inventory 38 | v0.7.1 on inventory 39 |
|---|---|---|
| Existing sites, databases, passwords, jobs, CI keys and backups | Unchanged | Unchanged |
| WordPress, Docker sites from one form, the new choices of a reverse proxy | Shown with the command to run | Available |
| Return | [Reinstall v0.6.1](#return-to-v061) | Offline restore of the set taken before the upgrade. All later work is lost. |

A server first installed with v0.7.1 starts at 39 and has nothing to upgrade. An inventory older than 38 first needs the [v0.6.1 guide](UPGRADE-v0.6.1.md).

Keelstead's agent restarts once. Sites, Docker, databases, SSH and SFTP keep running. Caddy reloads only if management was on.

## 1. Install the programs

1. Settle every private release, and let running and waiting jobs finish. **Let no workflow deploy** until step 6.
2. Record whether dispatch is running and whether management is on, as in the [v0.4.7 guide](UPGRADE-v0.4.7.md#1-install-the-programs).
3. Run `keelstead agent pause`, and `keelstead api disable` if management is on. Take a full backup and [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive). Keep the package of v0.6.1 with it.
4. As root in the unpacked package of v0.7.1, check the files and install the programs. No unit is new. **`wp-cli.phar` is new.** It manages WordPress.

   ```bash
   sha256sum --strict -c SHA256SUMS
   systemctl stop keelstead-password.socket keelstead-agent.service
   install -m 0755 keelstead keelstead-agent keelstead-api /usr/local/bin/
   install -D -o root -g root -m 0644 wp-cli.phar /usr/local/lib/keelstead/wp-cli.phar
   systemctl start keelstead-password.socket keelstead-agent.service
   ```

5. Check that `keelstead version`, `keelstead-agent version` and `keelstead-api version` report v0.7.1. `keelstead doctor` must say the same as before, with *WP-CLI for WordPress sites* as OK.
6. Put both back as you recorded them, with `keelstead agent resume` and `keelstead api enable`. Restart one unimportant site before normal work.

Stop here if you do not need the new features yet.

## 2. Upgrade the inventory to 39

**There is no way back to v0.6.1 after this step** except restoring the set you saved before it.

Follow [Inventory schema 39](CLI.md#inventory-schema-39). Pause dispatch, take a **new** full backup, verify it off the server and save it with the v0.7.1 package. The backup must be less than 24 hours old, and nothing may change the inventory after it. Run the command at a terminal:

```bash
keelstead inventory upgrade --to=39 --backup="${ID:?Set the fresh full backup UUID}"
```

Check the server, backup and date before you type `yes`. Afterwards run `keelstead doctor`, compare every site with your record and take a new full backup. Resume dispatch if it was running before. If the command is interrupted, the inventory is either complete at 38 or complete at 39. Run it again to see which.

No site restarts and Caddy does not reload.

## What to know about the new features

- **[WordPress](DEPLOYMENT.md#wordpress)** needs MySQL on this server. Install it once with `keelstead database install mysql`. The server must reach `api.wordpress.org` and `downloads.wordpress.org`.
- **A reverse proxy** needs the password when it is added and when its destination changes. Proxies that exist already keep their address and Host.
- **Register only** has left the dashboard. `keelstead site create` still registers a site without a version.

## Restores

- A backup taken on 39 needs v0.7.1 or later.
- Backups taken on 38 or earlier still restore on v0.7.1.
- A reverse proxy restored from its own backup comes back without a version. Approve its destination on the new server first.

## Return to v0.6.1

**Only on inventory 38.** On 39, prefer a repair with v0.7.1. v0.6.1 cannot open this inventory, and the sites stay online meanwhile.

Settle every private release, let running jobs finish, pause dispatch and run `keelstead api disable`. Take a full backup. Then install the programs of v0.6.1 in the same way and put both back as they were. `wp-cli.phar` can stay. v0.6.1 does not use it.
