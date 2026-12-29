# Upgrade Keelstead from v0.4.4 to v0.4.5

> [v0.4.5](milestones/v0.4.5.md#package-identity) was released on 29 December 2026. The installation and the upgrade passed on local test servers and in the [rehearsal on the test server](milestones/v0.4.5.md#vps-rehearsal-passed--28-december-2026). The way back to v0.4.4 passed only on local test servers. Keelstead has no stable public release yet.

**Installing v0.4.5 and upgrading the inventory are separate decisions.** On inventory 32 you can run v0.4.5 as long as you like and still return to v0.4.4. Schema 33 is **one-way**. The queue stays at schema 7.

| | v0.4.5 on inventory 32 | v0.4.5 on inventory 33 |
|---|---|---|
| Existing sites, databases, passwords, jobs and backups | Unchanged | Unchanged |
| New versions of a site from a finished image, also by CI | As in v0.4.4 | As in v0.4.4 |
| Sites from GitHub or a ZIP, Composer, another PHP version, writable folders | Shown with the command to run | Available |
| Access secrets for GitHub and Composer hosts | Shown with the command to run | Available |
| Return | [Reinstall v0.4.4](#return-to-v044) | Offline restore of the set taken before the upgrade. All later work is lost. |

**A site from a finished image stays one.** It has no row in the new tables, and its containers, backups and plans have the same form as before. To deploy files instead, create a new site.

A server first installed with v0.4.5 starts at 33 and has nothing to upgrade. An inventory older than 32 first needs the [v0.4.4 guide](UPGRADE-v0.4.4.md).

## What restarts and what does not

| Step | Keelstead's agent | Sites, Docker, databases | Caddy |
|---|---|---|---|
| 1. Install the programs | Restarts | Keep running | No reload, unless management was on. Turning it off and on reloads Caddy. |
| 2. Upgrade the inventory | Keeps running, with dispatch paused | Keep running | No reload |
| 3. Prepare Composer | Keeps running | Keep running | No reload |

## 1. Install the programs

1. Start from v0.4.4 on inventory 32. `keelstead doctor` must be clean.
2. Settle every private release, and let running and waiting jobs finish.
3. Record whether dispatch is running and whether management is on. Dispatch is running if `keelstead agent status` shows `Paused` as false. Management is on if `systemctl is-active keelstead-api.socket` prints `active`.
4. Run `keelstead agent pause`, and `keelstead api disable` if management is on. Check that `keelstead agent status` shows dispatch paused and nothing open.
5. Take a full backup with `keelstead backup create` and [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive). Keep the package of v0.4.4 with it.
6. As root in the unpacked package of v0.4.5, check the files and install the programs and units. **Two units are new,** `keelstead-archive.socket` and `keelstead-archive@.service`. The others are those of v0.4.4.

   ```bash
   sha256sum --strict -c SHA256SUMS
   systemctl stop keelstead-password.socket keelstead-agent.service
   install -m 0755 keelstead keelstead-agent keelstead-api /usr/local/bin/
   install -m 0644 keelstead-archive.socket keelstead-archive@.service /etc/systemd/system/
   systemctl daemon-reload
   systemctl start keelstead-password.socket keelstead-agent.service
   systemctl enable --now keelstead-archive.socket
   ```

7. Check that `keelstead version`, `keelstead-agent version` and `keelstead-api version` report v0.4.5 and that sites, routes and job history match your record.
8. Run `keelstead doctor`. It warns *Composer cannot run on this server* until [step 3](#3-prepare-composer). Nothing else may be new.
9. **Put both back as you recorded them,** with `keelstead agent resume` and `keelstead api enable`. Leave each one off if it was off.
10. Restart one unimportant site before normal work, with **Restart** in the dashboard or `keelstead site restart DOMAIN`.

There is no account to create. systemd makes the user `ks-archive` for as long as a helper runs. If the archive socket is not running, every site keeps working. Only new PHP files cannot be unpacked, and the message names the command.

**One thing is new for every site.** If a private version could not be removed completely, for example because Docker did not answer, the agent now tries again every 15 seconds while Docker answers. Before, you had to repeat `keelstead site discard`.

Stop here if you do not need the new parts yet.

## 2. Upgrade the inventory to 33

**There is no way back to v0.4.4 after this step** except restoring the set you saved before it.

Follow [Inventory schema 33](CLI.md#inventory-schema-33). Pause dispatch, take a **new** full backup, verify it off the server and save it with the v0.4.5 package. The backup must be less than 24 hours old, and nothing may change the inventory after it. So the backup of step 1 is enough only if you changed nothing since. Run the command at a terminal:

```bash
keelstead inventory upgrade --to=33 --backup="${ID:?Set the fresh full backup UUID}"
```

Check the server, backup and date before you type `yes`. Afterwards run `keelstead doctor`, compare every site with your record and take a new full backup. Resume dispatch if it was running before. If the command is interrupted, the inventory is either complete at 32 or complete at 33. Run it again to see which.

The upgrade adds nine empty tables and one line in the audit of retired sites. No site restarts and Caddy does not reload.

## 3. Prepare Composer

Skip this if every project brings its own `vendor` folder. Everything else works without it. Until then `keelstead doctor` warns, and a project that needs Composer is refused with the command below.

You can also do it before step 2. It does not touch the inventory.

**The program.** Composer 2.11.4 is the file `composer.phar` in the package. Keelstead accepts only this exact file, owned by root. As root in the unpacked package:

```bash
echo '564e8ef1c09f08d3e3244b652e61379ee5153a8ea014debce0490ac9f81ec8de  composer.phar' | sha256sum --strict -c -
install -D -o root -g root -m 0644 composer.phar /usr/local/lib/keelstead/composer.phar
```

**The network rules.** Run the command again that you know from [v0.1.6](INSTALLATION.md#upgrading-a-v016-test-host) or v0.4.2. The first line only shows the rules, the second one applies them.

```bash
keelstead network protect
keelstead network protect --apply
keelstead doctor
```

- **New files:** `/etc/keelstead-composer.nft` and `keelstead-composer.service`. They close the bridge `ks-composer`, on which Composer runs, except for the addresses that a project needs.
- **The rules of your sites** are loaded again with the same content, in one step. No connection of a site is dropped for it, and Docker does not restart.
- **If somebody changed one of Keelstead's network files,** the command names it and changes nothing.

`keelstead doctor` must be clean now, with *Composer for PHP projects* and *Archive helper* as OK.

### If you use nftables.service

Ubuntu's `nftables.service` is off unless you enabled it. Its usual file removes **every** rule of the server when it is loaded, also Keelstead's and Docker's.

| What happens | Keelstead's rules | Docker's rules |
|---|---|---|
| Restart or reload of the service | Loaded again at once. This is new. | **Gone.** Restart Docker, which interrupts the sites |
| First start, stop, or `nft flush ruleset` by hand | **Gone.** Run `keelstead network protect --apply` | **Gone.** Restart Docker, which interrupts the sites |
| Boot, with the service enabled before | Loaded after it | Made by Docker after it |

Docker's rules keep the sites apart from each other. Keelstead cannot load them. So do not restart this service on a server with sites. [More about this](SECURITY.md#other-network-rules).

## 4. Try the new parts

Use a new, unimportant site first.

- **A site from files.** **Add site** takes a GitHub repository or a ZIP. Keelstead checks the files, installs the Composer packages and starts them with a ready-made PHP image. In the terminal it is `keelstead site files prepare DOMAIN`. See [PHP files](CLI.md#php-files).
- **Folders.** The code is read-only. A **kept** folder stays the same for all versions and is in backups. A folder **for each version** starts fresh and is not.
- **PHP version.** `keelstead php list` shows the versions. Changing one prepares the same files again, and you can roll back.
- **Private repositories and packages.** Save an [access secret](SECURITY.md#access-secrets) first. It needs two-factor login.

## Restores

- A backup taken on 33 needs v0.4.5 or later. v0.4.4 refuses it with `unsupported backup inventory schema 33`.
- Backups taken on 32 or earlier still restore on v0.4.5.
- A backup that v0.4.5 took on 32 has the same form as before, with one exception: v0.4.4 refuses it if an upload has more than 64 MiB of [holes](BACKUP-RECOVERY.md#php-sites-from-files).
- [What a backup of a site from files holds](BACKUP-RECOVERY.md#php-sites-from-files): the active version with its packages, and the kept folders. Not the earlier versions.

## Return to v0.4.4

**Only on inventory 32.** `keelstead inventory upgrade` is the only command that changes this.

**On 33, prefer a repair with v0.4.5.** v0.4.4 cannot open this inventory, and the sites stay online meanwhile. Its `keelstead doctor` and every change fail with `unsupported inventory schema 33`. If that happened, leave dispatch paused and install v0.4.5 again. An offline restore of the set taken before the upgrade loses every change made after it.

**On 32,** check first, with v0.4.5 still installed:

1. Record whether dispatch is running and whether management is on, as [for the installation](#1-install-the-programs).
2. Settle every private release while dispatch still runs, and start no new changes.
3. Run `keelstead agent pause`. Let running jobs finish and cancel the waiting ones with `keelstead job cancel ID`.
4. Resolve every review hold. Check that `keelstead agent status` shows dispatch paused and nothing open.

Then go back:

1. Run `keelstead api disable` if management is on.
2. Take a full backup, then stop the units and remove the two that v0.4.4 does not know:

   ```bash
   systemctl stop keelstead-password.socket keelstead-agent.service
   systemctl disable --now keelstead-archive.socket
   rm /etc/systemd/system/keelstead-archive.socket /etc/systemd/system/keelstead-archive@.service
   ```

3. Look for a file left by an agent that was killed while it was saving:

   ```bash
   ls /var/lib/keelstead/keelstead.db-journal /var/lib/keelstead/queue.db-journal
   ```

   No such file is normal. If there is one, keep both units stopped and run `keelstead inventory recover` **before** you install v0.4.4. Never delete the file yourself. See [Recover an interrupted SQLite write](CLI.md#recover-an-interrupted-sqlite-write).
4. As root in the unpacked package of v0.4.4, install its programs and start both units again:

   ```bash
   sha256sum --strict -c SHA256SUMS
   install -m 0755 keelstead keelstead-agent keelstead-api /usr/local/bin/
   systemctl daemon-reload
   systemctl start keelstead-password.socket keelstead-agent.service
   ```

5. Check that all three programs report v0.4.4 and that the sites, job history and `keelstead doctor` match your record.
6. **Put both back as you recorded them.**

`composer.phar`, `/etc/keelstead-composer.nft` and `keelstead-composer.service` can stay. v0.4.4 does not use them, and their rules match only the bridge `ks-composer`.
