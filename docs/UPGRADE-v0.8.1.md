# Upgrade Keelstead from v0.7.1 to v0.8.1

> [v0.8.1](milestones/v0.8.1.md#package-identity) was released on 1 January 2027. The upgrade and the way back before the inventory upgrade were tried on a local ARM64 server with v0.8.1-rc.3, the upgrade again with v0.8.1-rc.4. It then ran on a public AMD64 server with v0.8.1-rc.4. The way back has not run on a public server. Keelstead has no stable public release yet.

**This time the programs alone are already a one-way step.** The first start of the new agent moves the job queue to [schema 8](JOBS.md#queue-8-on-v081), which v0.7.1 cannot open. The copy from step 1 is the way back, as long as nothing was changed since. Schema 40 of the inventory is a second one-way step that you choose yourself.

| | v0.8.1 on inventory 39 | v0.8.1 on inventory 40 |
|---|---|---|
| Existing sites, databases, passwords, jobs, CI keys and backups | Unchanged | Unchanged |
| Accounts with roles and sites, two-factor login for each person | Available | Available |
| Firewall, restarting the services of Keelstead | Available | Available |
| Alerts, destinations for backups, disk limits, the public address of the dashboard | Shown with the command to run | Available |
| Return | [Put back v0.7.1 and its queue](#return-to-v071) | Offline restore of the set taken before the upgrade. All later work is lost. |

A server first installed with v0.8.1 starts at 40 and has nothing to upgrade. An inventory older than 39 first needs the [v0.7.1 guide](UPGRADE-v0.7.1.md).

Keelstead's agent restarts once. Sites, Docker, databases, SSH and SFTP keep running. Caddy reloads only if management was on.

## 1. Install the programs

1. Settle every private release, and let running and waiting jobs finish. **Let no workflow deploy** until step 7.
2. Record whether dispatch is running and whether management is on, as in the [v0.4.7 guide](UPGRADE-v0.4.7.md#1-install-the-programs).
3. Run `keelstead agent pause`, and `keelstead api disable` if management is on. Take a full backup and [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive). Keep the package of v0.7.1 with it.
4. As root in the unpacked package of v0.8.1, check the files, keep a copy of the queue and install the programs. **The two units for the firewall are new.** They take back a change of the firewall that would lock you out. The two for the dashboard let it answer more requests at once, which a page with many files needs.

   ```bash
   sha256sum --strict -c SHA256SUMS
   systemctl stop keelstead-password.socket keelstead-agent.service
   install -m 0600 /var/lib/keelstead/queue.db /root/queue-v0.7.1.db
   install -m 0755 keelstead keelstead-agent keelstead-api /usr/local/bin/
   install -m 0644 keelstead-api.service keelstead-api.socket /etc/systemd/system/
   install -m 0644 keelstead-firewall-undo.service keelstead-firewall-undo.timer /etc/systemd/system/
   systemctl daemon-reload
   systemctl start keelstead-password.socket keelstead-agent.service
   ```

5. Check that `keelstead version`, `keelstead-agent version` and `keelstead-api version` report v0.8.1.
6. `keelstead operator list` must show one account, an administrator. Its password and two-factor login are the ones you have. `keelstead doctor` must say the same as before.
7. Put both back as you recorded them, with `keelstead agent resume` and `keelstead api enable`. Restart one unimportant site before normal work.

**The first sign-in asks for a name and an email.** From then on you sign in with the email and the password.

Stop here if you do not need the other new features yet.

## 2. Upgrade the inventory to 40

**There is no way back to v0.7.1 after this step** except restoring the set you saved before it.

Follow [Inventory schema 40](CLI.md#inventory-schema-40). Pause dispatch, take a **new** full backup, verify it off the server and save it with the v0.8.1 package. The backup must be less than 24 hours old, and nothing may change the inventory after it. Run the command at a terminal:

```bash
keelstead inventory upgrade --to=40 --backup="${ID:?Set the fresh full backup UUID}"
```

Check the server, backup and date before you type `yes`. Afterwards run `keelstead doctor`, compare every site with your record and take a new full backup. Resume dispatch if it was running before. If the command is interrupted, the inventory is either complete at 39 or complete at 40. Run it again to see which.

No site restarts and Caddy does not reload.

## What to know about the new features

Everything here is off until you set it up.

- **[Accounts](SECURITY.md#accounts-and-roles)** are in no backup, as the single account before. An administrator gives each person a password. Keelstead sends no invitation.
- **[Alerts](JOBS.md#alerts)** begin with the first email service or Slack. From then on Keelstead asks the health path of every public site every five minutes.
- **[The firewall](SECURITY.md#the-firewall-of-the-server)** is the one of Ubuntu (UFW). Rules you made in the terminal stay and are in the list.
- **[Destinations](BACKUP-RECOVERY.md#destinations)** do not replace `offsite.json`, which keeps working.
- **[The public address](SECURITY.md#the-public-address-of-the-dashboard)** is open to everybody who knows it, with the password of an account. The tunnel keeps working beside it. [Setting a panel domain](INSTALLATION.md#open-the-dashboard-at-your-own-domain) is recommended, not required.
- **Private WordPress sites** open at the public address after the next change of WordPress, a plugin or a theme in the dashboard, which brings the files of v0.8.1. Until then they open through the tunnel.

## Restores

- A backup taken on 40 needs v0.8.1 or later.
- Backups taken on 39 or earlier still restore on v0.8.1.
- After a restore on another server the public address and the firewall are off.

## Return to v0.7.1

**Only on inventory 39, and only soon after the installation.** The queue from before comes back, so the history of jobs since then, new accounts and new passwords are lost. If a site was deployed, changed or removed since, prefer a repair with v0.8.1. The sites stay online meanwhile.

1. Settle every private release, let running jobs finish, pause dispatch and run `keelstead api disable`. Turn the firewall off in the dashboard first if you turned it on there, or keep its rules and manage them with `ufw`.
2. Take a full backup.
3. As root in the unpacked package of v0.7.1, put both back:

   ```bash
   sha256sum --strict -c SHA256SUMS
   systemctl stop keelstead-password.socket keelstead-agent.service
   install -m 0600 /var/lib/keelstead/queue.db /root/queue-v0.8.1.db
   install -m 0755 keelstead keelstead-agent keelstead-api /usr/local/bin/
   install -m 0600 /root/queue-v0.7.1.db /var/lib/keelstead/queue.db
   systemctl start keelstead-password.socket keelstead-agent.service
   ```

4. Check the three versions, the sites and `keelstead doctor`. Then put dispatch and management back as they were. The new units can stay. v0.7.1 works with those for the dashboard and does not use those for the firewall.
