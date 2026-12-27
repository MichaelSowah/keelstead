# Upgrade Keelstead from v0.4.1 to v0.4.2

> [v0.4.2](milestones/v0.4.2.md#package-identity) was released on 27 December 2026. These steps passed on local test servers and in the [rehearsal on the test server](milestones/v0.4.2.md#vps-rehearsal-passed--27-december-2026) with v0.4.2-rc.1, which differs only in its version. Only the offline restore to go back from 30 was not repeated on the test server. Keelstead has no stable public release yet.

**Installing v0.4.2 and upgrading the inventory are separate decisions.** On inventory 29 you can run v0.4.2 as long as you like and still return to v0.4.1. Schema 30 is **one-way**. The queue stays at schema 6.

| | v0.4.2 on inventory 29 | v0.4.2 on inventory 30 |
|---|---|---|
| Existing sites, databases, passwords, jobs and backups | Unchanged | Unchanged |
| **Save and restart**, values up to 16 KiB, rollback with the current variables | Available | Available |
| Up to 10 databases for a site, with the names you choose | Refused, with the reason | Available |
| Database users with their own login | Refused, with the reason | Available |
| MySQL databases | Refused, with the reason | Available after [`database install mysql`](CLI.md#mysql) |
| Return to v0.4.1 | [Reinstall the earlier programs](#return-to-v041) | Offline restore of the set taken before the upgrade. All later work is lost. |

A server first installed with v0.4.2 starts at 30 and has nothing to upgrade.

## 1. Install the programs

1. Start from v0.4.1 on [inventory 29](CLI.md#inventory-schema-29). An older inventory must be upgraded to 29 first, with the [v0.4.1 guide](UPGRADE-v0.4.1.md).
2. Settle every private release, and let running and waiting jobs finish.
3. Record whether dispatch is running and whether management is on. Dispatch is running if `keelstead agent status` shows `Paused` as false. Management is on if `systemctl is-active keelstead-api.socket` prints `active`.
4. Run `keelstead agent pause`, and `keelstead api disable` if management is on. Check that `keelstead agent status` shows dispatch paused and nothing open.
5. Take a full backup with `keelstead backup create` and [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive). Keep the v0.4.1 package with it.
6. Stop `keelstead-password.socket` and `keelstead-agent.service`. Install the three programs and the unit files from the v0.4.2 package, run `systemctl daemon-reload` and start both units again.
7. Check that all three programs report v0.4.2 and that sites, routes and job history match your record.
8. **Apply the network setting.** `keelstead doctor` warns until you do, and exits with 3. [Review it and apply it](INSTALLATION.md#upgrading-to-v042). Nothing restarts. Afterwards doctor must be clean.
9. **Put both back as you recorded them.** If dispatch was running, run `keelstead agent resume`. If management was on, run `keelstead api enable`. Leave each one off if it was off.
10. Restart one unimportant site before normal work, with **Restart** in the dashboard or `keelstead site restart DOMAIN`.

Stop here if you do not need further databases, database users or MySQL yet.

### Variables and rollback

- **Save and restart** saves a variable and restarts the site in one step. **Save for later** keeps the running site as it is. If the site does not start with the new value, the version that is online stays there with its previous variables. The new value stays saved, so correct it before the next restart.
- **Roll back** now keeps the variables the site is using. v0.4.1 refused a rollback after a variable had changed. The dialog names the variables that changed since that release.

## 2. Upgrade the inventory to 30

**There is no way back to v0.4.1 after this step** except restoring the set you saved before it.

Follow [Inventory schema 30](CLI.md#inventory-schema-30). In short, pause dispatch, take a **new** full backup with v0.4.2, verify it off the server and run the command at a terminal within 24 hours.

```bash
keelstead inventory upgrade --to=30 --backup="${ID:?Set the fresh full backup UUID}"
```

Check the server, backup and date before you type `yes`. Afterwards run `keelstead doctor`, compare every site with your record and take a new full backup. Resume dispatch if it was running before. If the command is interrupted, the inventory is either complete at 29 or complete at 30. Run it again to see which.

A variable of type *Setting* that was saved before the upgrade shows *Hidden · Save again to display*. Its value has not changed. Save it once more to see it in the dashboard.

An existing database keeps its name, users, password and data. So a database from v0.4.1 still has its generated `ks_…` name.

## 3. Try the new parts

Use an unimportant site first.

- **A further database.** Open the site's **Database** tab and choose **New database**. The application gets its connection details as variables with the name of the database in front, after the next restart. See [Database commands](CLI.md#database-commands).
- **A user for a colleague or a tool.** Choose **Add user**. The password is shown once.
- **Your own database tool.** Choose **Connect** and **Your computer**. It shows the SSH command and the settings to enter. The server opens no port. Keelstead has no import or export button, so use your tool for both.
- **MySQL.** Install it once in the terminal. Your image needs `pdo_mysql`. Read [what is different from PostgreSQL](CLI.md#mysql) first.

## Restores

A backup taken on 30 needs v0.4.2 or later. Backups taken on 29 or earlier still restore on v0.4.2. If a backup holds a MySQL database, the other server needs MySQL first.

## Return to v0.4.1

You can go back only while the inventory is at 29. The network setting can stay. v0.4.1 does not use it and does not complain about it.

Check these first, with v0.4.2 still installed:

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
4. Reinstall the three programs and unit files from the v0.4.1 package, reload systemd and start both units again.
5. Check that all three programs report v0.4.1 and that the sites, job history and `keelstead doctor` match your record.
6. **Put both back as you recorded them,** with `keelstead agent resume` and `keelstead api enable`. Leave each one off if it was off.

What looks different on v0.4.1:

- A saved value that the site could not start with is shown only as a failed job, without the reason. The site still runs with its earlier variables.
- A variable saved with v0.4.2 keeps working, also one longer than v0.4.1 accepts. To change such a value there, it must fit the limit of v0.4.1.
- **Roll back** is refused again once a variable has changed.
