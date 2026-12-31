# Upgrade Keelstead from v0.4.8 to v0.5.1

> [v0.5.1](milestones/v0.5.1.md#package-identity) was released on 31 December 2026. The upgrade and the way back before step 2 were tried on 30 December 2026 on a local ARM64 server with v0.5.1-rc.1. The upgrade then ran on a public AMD64 server with v0.5.1-rc.1 the same day. The way back has not run on a public server. Keelstead has no stable public release yet.

**Installing v0.5.1 and upgrading the inventory are separate decisions.** On inventory 35 you can run v0.5.1 as long as you like and still return to v0.4.8. Schema 36 is **one-way**. The queue stays at schema 7.

| | v0.5.1 on inventory 35 | v0.5.1 on inventory 36 |
|---|---|---|
| Existing sites, databases, passwords, jobs, CI keys and backups | Unchanged | Unchanged |
| Node.js sites from a Docker image | Unchanged. **Add site** makes them only from 36. | Available on **Add site** |
| Node.js sites from a finished build, by ZIP and CI | Shown with the command to run | Available |
| Return | [Reinstall v0.4.8](#return-to-v048) | Offline restore of the set taken before the upgrade. All later work is lost. |

A server first installed with v0.5.1 starts at 36 and has nothing to upgrade. An inventory older than 35 first needs the [v0.4.7 guide](UPGRADE-v0.4.7.md).

Keelstead's agent restarts once. Sites, Docker, databases, SSH and SFTP keep running. Caddy reloads only if management was on.

## 1. Install the programs

1. Settle every private release, and let running and waiting jobs finish. **Let no workflow deploy** until step 6.
2. Record whether dispatch is running and whether management is on, as in the [v0.4.7 guide](UPGRADE-v0.4.7.md#1-install-the-programs).
3. Run `keelstead agent pause`, and `keelstead api disable` if management is on. Take a full backup and [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive). Keep the package of v0.4.8 with it.
4. As root in the unpacked package of v0.5.1, check the files and install the programs. No unit is new.

   ```bash
   sha256sum --strict -c SHA256SUMS
   systemctl stop keelstead-password.socket keelstead-agent.service
   install -m 0755 keelstead keelstead-agent keelstead-api /usr/local/bin/
   systemctl start keelstead-password.socket keelstead-agent.service
   ```

5. Check that `keelstead version`, `keelstead-agent version` and `keelstead-api version` report v0.5.1, and that `keelstead doctor` says the same as before.
6. Put both back as you recorded them, with `keelstead agent resume` and `keelstead api enable`. Restart one unimportant site before normal work.

Stop here if you do not need Node.js sites from files yet.

## 2. Upgrade the inventory to 36

**There is no way back to v0.4.8 after this step** except restoring the set you saved before it.

Follow [Inventory schema 36](CLI.md#inventory-schema-36). Pause dispatch, take a **new** full backup, verify it off the server and save it with the v0.5.1 package. The backup must be less than 24 hours old, and nothing may change the inventory after it. Run the command at a terminal:

```bash
keelstead inventory upgrade --to=36 --backup="${ID:?Set the fresh full backup UUID}"
```

Check the server, backup and date before you type `yes`. Afterwards run `keelstead doctor`, compare every site with your record and take a new full backup. Resume dispatch if it was running before. If the command is interrupted, the inventory is either complete at 35 or complete at 36. Run it again to see which.

No site restarts and Caddy does not reload.

## What to know about Node.js sites

- **Your server builds nothing.** Send a finished build as a ZIP, or let [CI](CI-CD.md) build it. There is no npm on the server.
- **Build on Linux with the processor of your server,** or let CI do it. Packages with compiled parts from a Mac or Windows are refused by name.
- **The start command is one program with its arguments,** such as `node dist/main.js`. Changing it needs your password.
- **Your application must listen on the port and the address in `PORT` and `HOST`.** Keelstead sets both.
- **Node.js sites that exist already** keep their image, their variables and the address of their database exactly.

## Restores

- A backup taken on 36 needs v0.5.1 or later.
- Backups taken on 35 or earlier still restore on v0.5.1.

## Return to v0.4.8

**Only on inventory 35.** On 36, prefer a repair with v0.5.1. v0.4.8 cannot open this inventory, and the sites stay online meanwhile.

Settle every private release, let running jobs finish, pause dispatch and run `keelstead api disable`. Take a full backup. Then install the programs of v0.4.8 in the same way and put both back as they were.
