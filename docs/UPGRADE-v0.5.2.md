# Upgrade Keelstead from v0.5.1 to v0.5.2

> [v0.5.2](milestones/v0.5.2.md#package-identity) was released on 31 December 2026. The upgrade and the way back before step 2 were tried that day on a local ARM64 server with v0.5.2-rc.2. The upgrade then ran on a public AMD64 server with v0.5.2-rc.2. The way back has not run on a public server. Keelstead has no stable public release yet.

**Installing v0.5.2 and upgrading the inventory are separate decisions.** On inventory 36 you can run v0.5.2 as long as you like and still return to v0.5.1. Schema 37 is **one-way**. The queue stays at schema 7.

| | v0.5.2 on inventory 36 | v0.5.2 on inventory 37 |
|---|---|---|
| Existing sites, databases, passwords, jobs, CI keys and backups | Unchanged | Unchanged |
| Static sites from the terminal | Unchanged | Versions that are online answer as before. [The next one](#what-to-know-about-static-sites) follows the new rules. |
| Static sites on **Add site**, by ZIP, GitHub and CI | Shown with the command to run | Available |
| Return | [Reinstall v0.5.1](#return-to-v051) | Offline restore of the set taken before the upgrade. All later work is lost. |

A server first installed with v0.5.2 starts at 37 and has nothing to upgrade. An inventory older than 36 first needs the [v0.5.1 guide](UPGRADE-v0.5.1.md).

Keelstead's agent restarts once. Sites, Docker, databases, SSH and SFTP keep running. Caddy reloads only if management was on.

**Check Caddy first.** From inventory 37 the next version of a static site needs the Caddy that the Keelstead installer provides, 2.11.9. Ubuntu's own 2.6.2 is too old. Run `caddy version`.

## 1. Install the programs

1. Settle every private release, and let running and waiting jobs finish. **Let no workflow deploy** until step 6.
2. Record whether dispatch is running and whether management is on, as in the [v0.4.7 guide](UPGRADE-v0.4.7.md#1-install-the-programs).
3. Run `keelstead agent pause`, and `keelstead api disable` if management is on. Take a full backup and [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive). Keep the package of v0.5.1 with it.
4. As root in the unpacked package of v0.5.2, check the files and install the programs. No unit is new.

   ```bash
   sha256sum --strict -c SHA256SUMS
   systemctl stop keelstead-password.socket keelstead-agent.service
   install -m 0755 keelstead keelstead-agent keelstead-api /usr/local/bin/
   systemctl start keelstead-password.socket keelstead-agent.service
   ```

5. Check that `keelstead version`, `keelstead-agent version` and `keelstead-api version` report v0.5.2, and that `keelstead doctor` says the same as before.
6. Put both back as you recorded them, with `keelstead agent resume` and `keelstead api enable`. Restart one unimportant site before normal work.

Stop here if you do not need static sites in the dashboard yet.

## 2. Upgrade the inventory to 37

**There is no way back to v0.5.1 after this step** except restoring the set you saved before it.

Follow [Inventory schema 37](CLI.md#inventory-schema-37). Pause dispatch, take a **new** full backup, verify it off the server and save it with the v0.5.2 package. The backup must be less than 24 hours old, and nothing may change the inventory after it. Run the command at a terminal:

```bash
keelstead inventory upgrade --to=37 --backup="${ID:?Set the fresh full backup UUID}"
```

Check the server, backup and date before you type `yes`. Afterwards run `keelstead doctor`, compare every site with your record and take a new full backup. Resume dispatch if it was running before. If the command is interrupted, the inventory is either complete at 36 or complete at 37. Run it again to see which.

No site restarts and Caddy does not reload.

## What to know about static sites

- **Send finished files.** The ZIP or the repository needs a folder with an `index.html`. Your server builds nothing. [CI](CI-CD.md#a-static-site) can build and send them.
- **The next version of a site from the terminal** also finds `about.html` at `/about`, shows its own `404.html` and tells browsers to ask before they show a file again. It loads its rules in Caddy once. Versions from before stay as they are, also after a rollback.
- **A site that gets versions from the dashboard or CI keeps the two newest different sets of files.** The review names the versions that lose theirs. A site that only uses `site deploy --dir` keeps all of them.
- **Files & SSH can edit a static site,** and it can have SFTP accounts. Both change a [working copy](DEPLOYMENT.md#a-static-site-from-finished-files) that visitors do not see until you publish it. No backup has unpublished changes.
- **A static site can be stopped and started,** and answers 503 in between.

## Restores

- A backup taken on 37 needs v0.5.2 or later.
- Backups taken on 36 or earlier still restore on v0.5.2.

## Return to v0.5.1

**Only on inventory 36.** On 37, prefer a repair with v0.5.2. v0.5.1 cannot open this inventory, and the sites stay online meanwhile.

Settle every private release, let running jobs finish, pause dispatch and run `keelstead api disable`. Take a full backup. Then install the programs of v0.5.1 in the same way and put both back as they were.
