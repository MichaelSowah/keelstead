# Upgrade Keelstead from v0.4.3 to v0.4.4

> [v0.4.4](milestones/v0.4.4.md#package-identity) was released on 27 December 2026. The upgrade passed on local test servers and in the [rehearsal on the test server](milestones/v0.4.4.md#vps-rehearsal-passed--27-december-2026) with v0.4.4-rc.1, which differs only in its version. The way back to v0.4.3 passed only on local test servers. Keelstead has no stable public release yet.

**Installing v0.4.4 and upgrading the inventory are separate decisions.** On inventory 31 you can run v0.4.4 as long as you like and still return to v0.4.3. Schema 32 is **one-way**. The queue stays at schema 7.

| | v0.4.4 on inventory 30 | v0.4.4 on inventory 31 | v0.4.4 on inventory 32 |
|---|---|---|---|
| Existing sites, databases, passwords, jobs and backups | Unchanged | Unchanged | Unchanged |
| Ports, limits, two-factor login and private images | Shown with the command to run | Available, as in v0.4.3 | Available |
| Further names, another main domain, imported certificates | Shown with the command to run | Shown with the command to run | Available |
| Routing settings and access logs | Shown with the command to run | Shown with the command to run | Available |
| Saved commands, cron jobs, workers with a command of your own | Shown with the command to run | Shown with the command to run | Available |
| Return | [Reinstall v0.4.3 or v0.4.2](#return-to-an-earlier-release) | [Reinstall v0.4.3](#return-to-an-earlier-release) | Offline restore of the set taken before the upgrade. All later work is lost. |

A server first installed with v0.4.4 starts at 32 and has nothing to upgrade.

**From inventory 30** the way is 30 → 31 → 32, one step at a time. Keelstead refuses to skip a step, and each step needs a new backup of its own. An inventory older than 30 first needs the [v0.4.2 guide](UPGRADE-v0.4.2.md). You can install v0.4.4 over v0.4.2 directly and take both steps with it.

## 1. Install the programs

1. Start from v0.4.3 on inventory 30 or 31, or from v0.4.2 on inventory 30. `keelstead doctor` must be clean.
2. Run `caddy version`. Routing settings need the Caddy that the Keelstead installer provides, and are tested with 2.11.9. See [Caddy version](DEPLOYMENT.md#caddy-version).
3. Settle every private release, and let running and waiting jobs finish.
4. Record whether dispatch is running and whether management is on. Dispatch is running if `keelstead agent status` shows `Paused` as false. Management is on if `systemctl is-active keelstead-api.socket` prints `active`.
5. Run `keelstead agent pause`, and `keelstead api disable` if management is on. Check that `keelstead agent status` shows dispatch paused and nothing open.
6. Take a full backup with `keelstead backup create` and [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive). Keep the package of the installed release with it.
7. Stop `keelstead-password.socket` and `keelstead-agent.service`. Install the three programs and the unit files from the v0.4.4 package, run `systemctl daemon-reload` and start both units again.
8. Check that all three programs report v0.4.4 and that sites, routes and job history match your record. Run `keelstead doctor`.
9. **Put both back as you recorded them.** If dispatch was running, run `keelstead agent resume`. If management was on, run `keelstead api enable`. Leave each one off if it was off.
10. Restart one unimportant site before normal work, with **Restart** in the dashboard or `keelstead site restart DOMAIN`.

Stop here if you do not need the new parts yet.

## 2. Upgrade the inventory to 31

Skip this step if the server is already on 31. The dashboard then offers two-factor login. On 30 it shows the command below instead.

**There is no way back to v0.4.2 after this step** except restoring the set you saved before it. The queue moves from schema 6 to 7 after it.

Follow [Inventory schema 31](CLI.md#inventory-schema-31), with v0.4.4 as the installed release. In short, pause dispatch, take a **new** full backup, verify it off the server and run the command at a terminal within 24 hours.

```bash
keelstead inventory upgrade --to=31 --backup="${ID:?Set the fresh full backup UUID}"
```

Afterwards run `keelstead doctor` and compare sites, routes and job history with your record from step 1. Take a new full backup. Resume dispatch if it was running before. You can stay on 31 as long as you like. [Two-factor login](UPGRADE-v0.4.3.md#3-turn-on-two-factor-login) and the other [new parts of v0.4.3](UPGRADE-v0.4.3.md#4-try-the-new-parts) work from here.

## 3. Upgrade the inventory to 32

**There is no way back to v0.4.3 after this step** except restoring the set you saved before it.

Follow [Inventory schema 32](CLI.md#inventory-schema-32). The backup of step 2 is not enough, because the inventory changed after it. Pause dispatch, take another full backup, verify it off the server and save it with the v0.4.4 package.

```bash
keelstead inventory upgrade --to=32 --backup="${ID:?Set the fresh full backup UUID}"
```

Check the server, backup and date before you type `yes`. Afterwards run `keelstead doctor`, compare every site with your record and take a new full backup. Resume dispatch if it was running before. If the command is interrupted, the inventory is either complete at 31 or complete at 32. Run it again to see which.

No site restarts and Caddy does not reload. Every site keeps its name, certificate, port, limits and credentials. Two-factor login stays on. No existing site gets a routing setting, a saved command or a cron job by itself.

## 4. Try the new parts

Use an unimportant site first.

- **Names and certificates.** Open **Domains & SSL** on the site. Create the DNS record before you add a name. Every change reloads Caddy once, which can end open connections of any site. Read [what each change does](DEPLOYMENT.md#names-and-certificates).
- **Routing.** Open **Routing**, change something and review it. An older site keeps its behavior until you press **Apply** for the first time. See [Routing settings](CLI.md#routing-settings).
- **Saved commands.** Save a migration and commands with your password, then deploy an update. See [Saved commands](DEPLOYMENT.md#saved-commands). A Laravel site keeps its choice **Run database migrations** until you save commands. Deployments by CI run none.
- **Cron jobs and workers.** Times are in UTC. If the application's own scheduler is on, do not add a cron job with `schedule:run`. See [Cron jobs and own workers](DEPLOYMENT.md#cron-jobs-and-own-workers).

## Restores

A backup taken on 32 needs v0.4.4 or later. A backup that v0.4.4 took on 31 also restores on v0.4.3. Backups taken on 31 or earlier still restore on v0.4.4.

- [Further names and imported certificates](BACKUP-RECOVERY.md#names-and-certificates-after-a-restore) return only after the public cutover.
- Saved commands and cron jobs come back, but none of them runs until you save it again with your password.
- The output of commands and the history of cron jobs are not in a backup.

## Return to an earlier release

What you can go back to depends on the inventory, not on how long v0.4.4 has been installed. `keelstead inventory upgrade` is the only command that changes this.

| Inventory | Queue | Reinstalling the programs is enough for | Everything older |
|---|---|---|---|
| 30 | 6 | v0.4.3 and v0.4.2 | See the [v0.4.2 guide](UPGRADE-v0.4.2.md) |
| 31 | 7, or 6 until the agent has started again | v0.4.3 | Offline restore of the set taken before 31 |
| 32 | 7 | Nothing | Offline restore of the set taken before 32, with v0.4.4 or v0.4.3, or before 31, with v0.4.4, v0.4.3 or v0.4.2 |

**On 32, prefer a repair with v0.4.4.** Earlier programs cannot open this inventory, and the sites stay online meanwhile. The agent of v0.4.3 still starts, but `keelstead doctor` and every change fail with `unsupported inventory schema 32`. If that happened, leave dispatch paused and install v0.4.4 again. An offline restore loses every change made after its backup.

**On 30 or 31,** check these first, with v0.4.4 still installed:

1. Record whether dispatch is running and whether management is on, as [for the installation](#1-install-the-programs).
2. Settle every private release while dispatch still runs. In the dashboard, use **Continue** or **Keep current version** on an interrupted update, and **Activate** or **Discard** on any other. Start no new changes.
3. Run `keelstead agent pause`. From here the dashboard refuses new changes. Let running jobs finish and cancel the waiting ones with `keelstead job cancel ID`.
4. Run `keelstead site status DOMAIN` for each site whose update was still running. If it shows a candidate, settle it with the [commands of the v0.4.1 guide](UPGRADE-v0.4.1.md#return-to-v0314).
5. Resolve every review hold. Check that `keelstead agent status` shows dispatch paused and nothing open.

Then go back:

1. Run `keelstead api disable` if management is on.
2. Take a full backup, then stop `keelstead-password.socket` and `keelstead-agent.service`.
3. Look for a file left by an agent that was killed while it was saving:

   ```bash
   ls /var/lib/keelstead/keelstead.db-journal /var/lib/keelstead/queue.db-journal
   ```

   No such file is normal. If there is one, keep both units stopped and run `keelstead inventory recover` **before** you install the earlier programs. Never delete the file yourself. See [Recover an interrupted SQLite write](CLI.md#recover-an-interrupted-sqlite-write).
4. Reinstall the three programs and unit files from the package of the earlier release, reload systemd and start both units again.
5. Check that all three programs report that release and that the sites, job history and `keelstead doctor` match your record.
6. **Put both back as you recorded them,** with `keelstead agent resume` and `keelstead api enable`. Leave each one off if it was off.

Two things look different afterwards, and both are harmless. A worker group that you changed with v0.4.4 stands in the job history as **other**. The file `/var/lib/keelstead/activity.db`, if there is one, stays unused until you install v0.4.4 again.
