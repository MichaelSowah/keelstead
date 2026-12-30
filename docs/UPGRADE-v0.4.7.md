# Upgrade Keelstead from v0.4.6 to v0.4.7

> [v0.4.7](milestones/v0.4.7.md#package-identity) was released on 30 December 2026. The installation and the upgrade passed on local test servers and in the [rehearsal on the test server](milestones/v0.4.7.md#vps-rehearsal-passed--29-december-2026). The way back to v0.4.6 passed only on local test servers. Keelstead has no stable public release yet.

**Installing v0.4.7 and upgrading the inventory are separate decisions.** On inventory 34 you can run v0.4.7 as long as you like and still return to v0.4.6. Schema 35 is **one-way**. The queue stays at schema 7.

| | v0.4.7 on inventory 34 | v0.4.7 on inventory 35 |
|---|---|---|
| Existing sites, databases, passwords, jobs, CI keys and backups | Unchanged | Unchanged |
| GitHub tokens and private images without two-factor login | Available, with a warning | Available, with a warning |
| Search and export of logs | Available | Available |
| Page **Files** | Files can be looked at. Changing them shows the command to run. | Available |
| SFTP accounts, basic authentication, IP and bot rules, Cloudflare only, cache policy | Shown with the command to run | Available. All are off until you turn them on. |
| Hourly and weekly backup schedules, and how long to keep backups | Shown with the command to run. A daily schedule that keeps everything can be saved. | Available. Existing schedules stay daily and delete nothing. |
| Return | [Reinstall v0.4.6](#return-to-v046) | Offline restore of the set taken before the upgrade. All later work is lost. |

A server first installed with v0.4.7 starts at 35 and has nothing to upgrade. An inventory older than 34 first needs the [v0.4.6 guide](UPGRADE-v0.4.6.md).

## What restarts and what does not

| Step | Keelstead's agent | Sites, Docker, databases, SSH | Caddy |
|---|---|---|---|
| 1. Install the programs | Restarts | Keep running | No reload, unless management was on. Turning it off and on reloads Caddy. |
| 2. Upgrade the inventory | Keeps running, with dispatch paused | Keep running | No reload |

## 1. Install the programs

1. Start from v0.4.6 on inventory 34. Note what `keelstead doctor` says.
2. Settle every private release, and let running and waiting jobs finish. **Let no workflow deploy** until step 9.
3. Record whether dispatch is running and whether management is on. Dispatch is running if `keelstead agent status` shows `Paused` as false. Management is on if `systemctl is-active keelstead-api.socket` prints `active`.
4. Run `keelstead agent pause`, and `keelstead api disable` if management is on. Check that `keelstead agent status` shows dispatch paused and nothing open.
5. Take a full backup with `keelstead backup create` and [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive). Keep the package of v0.4.6 with it.
6. As root in the unpacked package of v0.4.7, check the files and install the programs. **Three units and one system user are new.** `keelstead-files.socket` starts a small helper without rights for each work on the page **Files**. `keelstead-sftp.service` serves the SFTP accounts. **Do not enable it yourself:** the agent starts it with the first account.

   ```bash
   sha256sum --strict -c SHA256SUMS
   systemctl stop keelstead-password.socket keelstead-agent.service
   install -m 0755 keelstead keelstead-agent keelstead-api /usr/local/bin/
   install -m 0644 keelstead-api.sysusers /etc/sysusers.d/keelstead-api.conf
   systemd-sysusers /etc/sysusers.d/keelstead-api.conf
   install -m 0644 keelstead-files.socket keelstead-files@.service keelstead-sftp.service /etc/systemd/system/
   systemctl daemon-reload
   systemctl enable --now keelstead-files.socket
   systemctl start keelstead-password.socket keelstead-agent.service
   ```

7. Check that `keelstead version`, `keelstead-agent version` and `keelstead-api version` report v0.4.7 and that sites, routes and job history match your record.
8. Run `keelstead doctor`. **It must say the same as before.** The new check **File helper** comes with inventory 35.
9. **Put both back as you recorded them,** with `keelstead agent resume` and `keelstead api enable`. Leave each one off if it was off.
10. Restart one unimportant site before normal work, with **Restart** in the dashboard or `keelstead site restart DOMAIN`.

Stop here if you do not need the new parts yet.

## 2. Upgrade the inventory to 35

**There is no way back to v0.4.6 after this step** except restoring the set you saved before it.

Follow [Inventory schema 35](CLI.md#inventory-schema-35). Pause dispatch, take a **new** full backup, verify it off the server and save it with the v0.4.7 package. The backup must be less than 24 hours old, and nothing may change the inventory after it. So the backup of step 1 is enough only if you changed nothing since. Run the command at a terminal:

```bash
keelstead inventory upgrade --to=35 --backup="${ID:?Set the fresh full backup UUID}"
```

Check the server, backup and date before you type `yes`. Afterwards run `keelstead doctor`, which now has a line **File helper**, compare every site with your record and take a new full backup. Resume dispatch if it was running before. If the command is interrupted, the inventory is either complete at 34 or complete at 35. Run it again to see which.

No site restarts, Caddy does not reload, and no schedule changes.

## What to know before you use the new parts

- **SFTP needs port 2222.** Keelstead does not open it in the firewall of your provider or in UFW. Open it yourself before you give somebody an account. Your normal SSH service stays as it is. [What an account can do](SECURITY.md#sftp-accounts).
- **Basic authentication** asks visitors for a name and a password. It is off for every site until you turn it on. Webhooks and other callers need their path under **Paths without a password**.
- **Cloudflare only** closes a site to everybody who does not come through Cloudflare. Turn on the proxy in Cloudflare first.
- **Trash.** What you delete, replace or edit on the page **Files** stays on the server for 30 days and takes room there. It is not in backups.
- **A schedule deletes old backups only if you say so.** It deletes only its own, and never the newest two checked ones or one that something still needs.
- **Purge cache** clears nothing until you save a clear command for the site. Saving one needs your password.

## Restores

- A backup taken on 35 needs v0.4.7 or later. v0.4.6 refuses it with `unsupported backup inventory schema 35`.
- Backups taken on 34 or earlier still restore on v0.4.7.
- After a restore the SFTP accounts are off, every schedule deletes nothing, and the trash is empty. Visitors keep their names and passwords. [More](CLI.md#inventory-schema-35).

## Return to v0.4.6

**Only on inventory 34.** `keelstead inventory upgrade` is the only command that changes this.

**On 35, prefer a repair with v0.4.7.** v0.4.6 cannot open this inventory, and the sites stay online meanwhile. Its `keelstead doctor` and every change fail with `unsupported inventory schema 35`. If that happened, leave dispatch paused and install v0.4.7 again. An offline restore of the set taken before the upgrade loses every change made after it.

**On 34,** check first, with v0.4.7 still installed:

1. Record whether dispatch is running and whether management is on, as [for the installation](#1-install-the-programs).
2. Settle every private release while dispatch still runs, and start no new changes. Let no workflow deploy.
3. Run `keelstead agent pause`. Let running jobs finish and cancel the waiting ones with `keelstead job cancel ID`.
4. Resolve every review hold. Check that `keelstead agent status` shows dispatch paused and nothing open.

Then go back:

1. Run `keelstead api disable` if management is on.
2. Take a full backup, then stop the units:

   ```bash
   systemctl stop keelstead-password.socket keelstead-agent.service
   systemctl disable --now keelstead-files.socket
   ```

3. Look for a file left by an agent that was killed while it was saving:

   ```bash
   ls /var/lib/keelstead/keelstead.db-journal /var/lib/keelstead/queue.db-journal
   ```

   No such file is normal. If there is one, keep the units stopped and run `keelstead inventory recover` **before** you install v0.4.6. Never delete the file yourself. See [Recover an interrupted SQLite write](CLI.md#recover-an-interrupted-sqlite-write).
4. As root in the unpacked package of v0.4.6, install its programs and start everything again. The new units do nothing without v0.4.7 and can stay:

   ```bash
   sha256sum --strict -c SHA256SUMS
   install -m 0755 keelstead keelstead-agent keelstead-api /usr/local/bin/
   systemctl start keelstead-password.socket keelstead-agent.service
   ```

5. Check that all three programs report v0.4.6 and that the sites, job history and `keelstead doctor` match your record.
6. **Put both back as you recorded them.**
