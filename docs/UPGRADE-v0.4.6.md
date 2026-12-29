# Upgrade Keelstead from v0.4.5 to v0.4.6

> [v0.4.6](milestones/v0.4.6.md#package-identity) was released on 29 December 2026. The installation and the upgrade passed on local test servers and in the [rehearsal on the test server](milestones/v0.4.6.md#vps-rehearsal-passed--29-december-2026). The way back to v0.4.5 passed only on local test servers. Keelstead has no stable public release yet.

**Installing v0.4.6 and upgrading the inventory are separate decisions.** On inventory 33 you can run v0.4.6 as long as you like and still return to v0.4.5. Schema 34 is **one-way**. The queue stays at schema 7.

| | v0.4.6 on inventory 33 | v0.4.6 on inventory 34 |
|---|---|---|
| Existing sites, databases, passwords, jobs and backups | Unchanged | Unchanged |
| CI keys made with `keelstead ci key` | Work as in v0.4.5 | Work as in v0.4.5. You can also stop them in the dashboard. |
| **Set up CI**, `keelstead ci install`, files from CI | Shown with the command to run | Available |
| **Edit PHP settings** | Shown with the command to run | Available for sites from files |
| Return | [Reinstall v0.4.5](#return-to-v045) | Offline restore of the set taken before the upgrade. All later work is lost. |

A server first installed with v0.4.6 starts at 34 and has nothing to upgrade. An inventory older than 33 first needs the [v0.4.5 guide](UPGRADE-v0.4.5.md).

## What restarts and what does not

| Step | Keelstead's agent | Sites, Docker, databases, SSH | Caddy |
|---|---|---|---|
| 1. Install the programs | Restarts | Keep running | No reload, unless management was on. Turning it off and on reloads Caddy. |
| 2. Upgrade the inventory | Keeps running, with dispatch paused | Keep running | No reload |

## 1. Install the programs

1. Start from v0.4.5 on inventory 33. Note what `keelstead doctor` says. A warning about Composer is fine if you never set it up.
2. Settle every private release, and let running and waiting jobs finish. **Let no workflow deploy** until step 9.
3. Record whether dispatch is running and whether management is on. Dispatch is running if `keelstead agent status` shows `Paused` as false. Management is on if `systemctl is-active keelstead-api.socket` prints `active`.
4. Run `keelstead agent pause`, and `keelstead api disable` if management is on. Check that `keelstead agent status` shows dispatch paused and nothing open.
5. Take a full backup with `keelstead backup create` and [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive). Keep the package of v0.4.5 with it.
6. As root in the unpacked package of v0.4.6, check the files and install the programs. **One unit changed,** `keelstead-archive.socket`. It now lets a third helper run, so a check of files from CI never takes the place of one in the dashboard. The other units are those of v0.4.5.

   ```bash
   sha256sum --strict -c SHA256SUMS
   systemctl stop keelstead-password.socket keelstead-agent.service keelstead-archive.socket
   install -m 0755 keelstead keelstead-agent keelstead-api /usr/local/bin/
   install -m 0644 keelstead-archive.socket /etc/systemd/system/
   systemctl daemon-reload
   systemctl start keelstead-archive.socket keelstead-password.socket keelstead-agent.service
   ```

7. Check that `keelstead version`, `keelstead-agent version` and `keelstead-api version` report v0.4.6 and that sites, routes and job history match your record.
8. Run `keelstead doctor`. **It must say the same as before.** v0.4.6 has no new check in it.
9. **Put both back as you recorded them,** with `keelstead agent resume` and `keelstead api enable`. Leave each one off if it was off.
10. Restart one unimportant site before normal work, with **Restart** in the dashboard or `keelstead site restart DOMAIN`.

Composer, the network rules and the PHP images stay as they are. Stop here if you do not need the new parts yet.

## 2. Upgrade the inventory to 34

**There is no way back to v0.4.5 after this step** except restoring the set you saved before it.

Follow [Inventory schema 34](CLI.md#inventory-schema-34). Pause dispatch, take a **new** full backup, verify it off the server and save it with the v0.4.6 package. The backup must be less than 24 hours old, and nothing may change the inventory after it. So the backup of step 1 is enough only if you changed nothing since. Run the command at a terminal:

```bash
keelstead inventory upgrade --to=34 --backup="${ID:?Set the fresh full backup UUID}"
```

If management is on and writes to the queue at that moment, the command waits up to five seconds for it. [What to do if it still refuses](CLI.md#recover-an-interrupted-sqlite-write).

Check the server, backup and date before you type `yes`. Afterwards run `keelstead doctor`, compare every site with your record and take a new full backup. Resume dispatch if it was running before. If the command is interrupted, the inventory is either complete at 33 or complete at 34. Run it again to see which.

The upgrade adds five tables and one line in the audit of retired sites. Four tables are empty. The fifth is the list of CI keys, see below. No site restarts, Caddy does not reload, and nothing changes in the SSH file.

## CI keys you already have

**They keep working, without a new line and without a change at GitHub.** Your workflows from before stay as they are.

- **In the list.** The page **Set up CI** of a site shows such a key as *Installed by hand*, under the name *Key* and the first characters of its fingerprint. A key that has deployed is in the list right after the upgrade. One that never deployed appears because its line is in root's SSH file.
- **Stop** works for it at once, and **Allow again** brings it back. Before v0.4.6 you had to take out the line.
- **Remove it for good** with `keelstead ci remove DOMAIN --key='SHA256:…'`, which the page shows.
- **It cannot do more than before.** It still names the address and the visibility of its site. After a new main name, or once a private site goes online, make a new key on the page.
- **`keelstead ci key` still makes such a line.** On inventory 34 use the page instead: its keys follow a new main name, and the private half never leaves your browser and GitHub.

`keelstead doctor` says nothing about CI keys or the SSH service. If a new key could not work on this server, the page **Set up CI** [says why](CI-CD.md#what-the-page-says).

## PHP settings of sites you already have

**Nothing changes by itself.** A version without saved settings starts with the values of its image, as before: 2 MiB for an upload and 8 MiB for a POST. The upgrade saves none.

- **A site from files:** open **Settings → Runtime** and choose **Edit PHP settings**. **Save and restart** starts a new version of the same files. The settings [belong to this version](CLI.md#php-settings), so a rollback brings the old ones back.
- **If your project has a `php.ini`,** compare it with the page before you save. Saved settings win over it.
- **A site from a finished image** sets PHP in its image. The page says **Set by the image**.

## Restores

- A backup taken on 34 needs v0.4.6 or later. v0.4.5 refuses it with `unsupported backup inventory schema 34`.
- Backups taken on 33 or earlier still restore on v0.4.6.
- **A restore of the server with v0.4.6 ends every CI key,** also with a backup from before the upgrade. Make new keys afterwards. [Why](CI-CD.md#set-up-ci-in-the-dashboard).
- **An older version does not do this.** Before you restore with v0.4.5, take the lines of stopped keys out of root's SSH file yourself.

## Return to v0.4.5

**Only on inventory 33.** `keelstead inventory upgrade` is the only command that changes this.

**On 34, prefer a repair with v0.4.6.** v0.4.5 cannot open this inventory, and the sites stay online meanwhile. Its `keelstead doctor` and every change fail with `unsupported inventory schema 34`. If that happened, leave dispatch paused and install v0.4.6 again. An offline restore of the set taken before the upgrade loses every change made after it.

**On 33,** check first, with v0.4.6 still installed:

1. Record whether dispatch is running and whether management is on, as [for the installation](#1-install-the-programs).
2. Settle every private release while dispatch still runs, and start no new changes. Let no workflow deploy.
3. Run `keelstead agent pause`. Let running jobs finish and cancel the waiting ones with `keelstead job cancel ID`.
4. Resolve every review hold. Check that `keelstead agent status` shows dispatch paused and nothing open.

Then go back:

1. Run `keelstead api disable` if management is on.
2. Take a full backup, then stop the units:

   ```bash
   systemctl stop keelstead-password.socket keelstead-agent.service keelstead-archive.socket
   ```

3. Look for a file left by an agent that was killed while it was saving:

   ```bash
   ls /var/lib/keelstead/keelstead.db-journal /var/lib/keelstead/queue.db-journal
   ```

   No such file is normal. If there is one, keep the units stopped and run `keelstead inventory recover` **before** you install v0.4.5. Never delete the file yourself. See [Recover an interrupted SQLite write](CLI.md#recover-an-interrupted-sqlite-write).
4. As root in the unpacked package of v0.4.5, install its programs and its unit, and start everything again:

   ```bash
   sha256sum --strict -c SHA256SUMS
   install -m 0755 keelstead keelstead-agent keelstead-api /usr/local/bin/
   install -m 0644 keelstead-archive.socket /etc/systemd/system/
   systemctl daemon-reload
   systemctl start keelstead-archive.socket keelstead-password.socket keelstead-agent.service
   ```

5. Check that all three programs report v0.4.5 and that the sites, job history and `keelstead doctor` match your record.
6. **Put both back as you recorded them.**
