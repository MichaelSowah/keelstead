# Upgrade Keelstead from v0.4.2 to v0.4.3

> [v0.4.3](milestones/v0.4.3.md#package-identity) was released on 27 December 2026. The upgrade passed on local test servers and in the [rehearsal on the test server](milestones/v0.4.3.md#vps-rehearsal-passed--27-december-2026) with v0.4.3-rc.1, which differs only in its version. The way back to v0.4.2 passed only on local test servers. Keelstead has no stable public release yet.

**Installing v0.4.3 and upgrading the inventory are separate decisions.** On inventory 30 you can run v0.4.3 as long as you like and still return to v0.4.2. Schema 31 is **one-way**, and the queue moves from schema 6 to 7 after it.

| | v0.4.3 on inventory 30 | v0.4.3 on inventory 31 |
|---|---|---|
| Existing sites, databases, passwords, jobs and backups | Unchanged | Unchanged |
| Change the memory limit | Available, as before | Available, also in one step with a restart |
| Change the port, health path or grace period of a site | Shown with the command to run | Available |
| Two-factor login | Shown with the command to run | Available |
| Images that are not public | Shown with the command to run | Available after you turn on two-factor login |
| Return to v0.4.2 | [Reinstall the earlier programs](#return-to-v042) | Offline restore of the set taken before the upgrade. All later work is lost. |

A server first installed with v0.4.3 starts at 31 and has nothing to upgrade.

## 1. Install the programs

1. Start from v0.4.2 on [inventory 30](CLI.md#inventory-schema-30). An older inventory must be upgraded to 30 first, with the [v0.4.2 guide](UPGRADE-v0.4.2.md).
2. Settle every private release, and let running and waiting jobs finish.
3. Record whether dispatch is running and whether management is on. Dispatch is running if `keelstead agent status` shows `Paused` as false. Management is on if `systemctl is-active keelstead-api.socket` prints `active`.
4. Run `keelstead agent pause`, and `keelstead api disable` if management is on. Check that `keelstead agent status` shows dispatch paused and nothing open.
5. Take a full backup with `keelstead backup create` and [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive). Keep the v0.4.2 package with it.
6. Stop `keelstead-password.socket` and `keelstead-agent.service`. Install the three programs and the unit files from the v0.4.3 package, run `systemctl daemon-reload` and start both units again.
7. Check that all three programs report v0.4.3 and that sites, routes and job history match your record.
8. Run `keelstead doctor`. **It now also checks the server's clock,** because the codes of two-factor login depend on it. If it warns, turn on time synchronisation first.
9. **Put both back as you recorded them.** If dispatch was running, run `keelstead agent resume`. If management was on, run `keelstead api enable`. Leave each one off if it was off.
10. Restart one unimportant site before normal work, with **Restart** in the dashboard or `keelstead site restart DOMAIN`.

Stop here if you do not need the new parts yet.

## 2. Upgrade the inventory to 31

**There is no way back to v0.4.2 after this step** except restoring the set you saved before it.

Follow [Inventory schema 31](CLI.md#inventory-schema-31). In short, pause dispatch, take a **new** full backup with v0.4.3, verify it off the server and run the command at a terminal within 24 hours.

```bash
keelstead inventory upgrade --to=31 --backup="${ID:?Set the fresh full backup UUID}"
```

Check the server, backup and date before you type `yes`. Afterwards run `keelstead doctor`, compare every site with your record and take a new full backup. Resume dispatch if it was running before. If the command is interrupted, the inventory is either complete at 30 or complete at 31. Run it again to see which.

No site restarts. Every site keeps its port, health path, memory limit and grace period of 15 seconds.

## 3. Turn on two-factor login

Have an authenticator app ready, and keep a terminal on the server open until you have signed in once with a code.

1. Open **Server**, then **Security** and **Panel access**, and choose **Turn on** beside **Two-factor login**.
2. Enter your password, scan the code with the app and enter the six digits it shows. Every other session ends.
3. Sign out and sign in again, with your password and a new code.

**If the phone is lost,** run `keelstead operator two-factor --remove` as root on the server. There are no printed recovery codes. Read [what else matters](SECURITY.md#two-factor-login) before you rely on it.

## 4. Try the new parts

Use an unimportant site first.

- **Port, health path, memory and grace period.** Open the site's **Settings** and then **Runtime**. A new port or health path is tried on a private copy first. If that copy does not answer, the old one stays online. **Save and restart** also applies variables and limits you saved for later.
- **A new version that listens on another port.** Choose **Deploy update** and open **Advanced settings**. Every version keeps its own port and health path, so a rollback brings the old ones back. The memory limit and grace period stay as they are now.
- **An image that is not public.** Open **Server**, then **Settings** and **Integrations**, and choose **Add credential**. Use a token that can only read. See [Private images](SECURITY.md#private-images).

## Restores

A backup taken on 31 needs v0.4.3 or later. Backups taken on 30 or earlier still restore on v0.4.3.

- A full backup contains the credentials for private images, encrypted. If a token has expired, a restore on a new server stops before it changes anything and names the image.
- Two-factor login is not in a backup. Turn it on again after a restore on a new server.

## Return to v0.4.2

You can go back only while the inventory is at 30. The queue is then still at schema 6.

Check these first, with v0.4.3 still installed:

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
   ls /var/lib/keelstead/*.db-journal
   ```

   No such file is normal. If there is one, keep both units stopped and run `keelstead inventory recover`. Never delete the file yourself. See [Recover an interrupted SQLite write](CLI.md#recover-an-interrupted-sqlite-write).
4. Reinstall the three programs and unit files from the v0.4.2 package, reload systemd and start both units again.
5. Check that all three programs report v0.4.2 and that the sites, job history and `keelstead doctor` match your record.
6. **Put both back as you recorded them,** with `keelstead agent resume` and `keelstead api enable`. Leave each one off if it was off.
