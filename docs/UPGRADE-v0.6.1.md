# Upgrade Keelstead from v0.5.2 to v0.6.1

> [v0.6.1](milestones/v0.6.1.md#package-identity) was released on 31 December 2026. The upgrade and the way back before step 2 were tried that day on a local ARM64 server with v0.6.1-rc.2. The upgrade then ran on a public AMD64 server with v0.6.1-rc.2. The way back has not run on a public server. Keelstead has no stable public release yet.

**Installing v0.6.1 and upgrading the inventory are separate decisions.** On inventory 37 you can run v0.6.1 as long as you like and still return to v0.5.2. Schema 38 is **one-way**. The queue stays at schema 7.

| | v0.6.1 on inventory 37 | v0.6.1 on inventory 38 |
|---|---|---|
| Existing sites, databases, passwords, jobs, CI keys and backups | Unchanged | Unchanged |
| Python sites, and Go sites from files | Shown with the command to run | Available |
| Return | [Reinstall v0.5.2](#return-to-v052) | Offline restore of the set taken before the upgrade. All later work is lost. |

A server first installed with v0.6.1 starts at 38 and has nothing to upgrade. An inventory older than 37 first needs the [v0.5.2 guide](UPGRADE-v0.5.2.md).

Keelstead's agent restarts once. Sites, Docker, databases, SSH and SFTP keep running. Caddy reloads only if management was on.

## 1. Install the programs

1. Settle every private release, and let running and waiting jobs finish. **Let no workflow deploy** until step 6.
2. Record whether dispatch is running and whether management is on, as in the [v0.4.7 guide](UPGRADE-v0.4.7.md#1-install-the-programs).
3. Run `keelstead agent pause`, and `keelstead api disable` if management is on. Take a full backup and [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive). Keep the package of v0.5.2 with it.
4. As root in the unpacked package of v0.6.1, check the files and install the programs. No unit is new. **`uv` is new.** It installs the packages of Python projects.

   ```bash
   sha256sum --strict -c SHA256SUMS
   systemctl stop keelstead-password.socket keelstead-agent.service
   install -m 0755 keelstead keelstead-agent keelstead-api /usr/local/bin/
   install -D -o root -g root -m 0755 uv /usr/local/lib/keelstead/uv
   systemctl start keelstead-password.socket keelstead-agent.service
   ```

5. Check that `keelstead version`, `keelstead-agent version` and `keelstead-api version` report v0.6.1. `keelstead doctor` must say the same as before, with *uv for Python projects* as OK.
6. Put both back as you recorded them, with `keelstead agent resume` and `keelstead api enable`. Restart one unimportant site before normal work.

Stop here if you do not need Python sites or Go sites from files yet.

## 2. Upgrade the inventory to 38

**There is no way back to v0.5.2 after this step** except restoring the set you saved before it.

Follow [Inventory schema 38](CLI.md#inventory-schema-38). Pause dispatch, take a **new** full backup, verify it off the server and save it with the v0.6.1 package. The backup must be less than 24 hours old, and nothing may change the inventory after it. Run the command at a terminal:

```bash
keelstead inventory upgrade --to=38 --backup="${ID:?Set the fresh full backup UUID}"
```

Check the server, backup and date before you type `yes`. Afterwards run `keelstead doctor`, compare every site with your record and take a new full backup. Resume dispatch if it was running before. If the command is interrupted, the inventory is either complete at 37 or complete at 38. Run it again to see which.

No site restarts and Caddy does not reload.

## What to know about the new types

- **[Python](DEPLOYMENT.md#python-http-service):** the server must reach `pypi.org` and `files.pythonhosted.org`. Packages that have to be compiled need [CI](CI-CD.md#a-site-from-a-python-project).
- **[Go](DEPLOYMENT.md#a-go-site-from-a-finished-program):** build for Linux and the processor of your server. Go sites from images keep everything they have, also the names of their database variables, and cannot change to files.

## Restores

- A backup taken on 38 needs v0.6.1 or later.
- Backups taken on 37 or earlier still restore on v0.6.1.

## Return to v0.5.2

**Only on inventory 37.** On 38, prefer a repair with v0.6.1. v0.5.2 cannot open this inventory, and the sites stay online meanwhile.

Settle every private release, let running jobs finish, pause dispatch and run `keelstead api disable`. Take a full backup. Then install the programs of v0.5.2 in the same way and put both back as they were. `uv` can stay. v0.5.2 does not use it.
