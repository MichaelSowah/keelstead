# Upgrade Keelstead from v0.4.7 to v0.4.8

> v0.4.8 is in work and not released. The upgrade and the way back are not tested yet.

**Only the programs change.** The inventory stays at schema 35 and the queue at schema 7, so you can return to v0.4.7. A server on inventory 34 or older can run v0.4.8 too, and upgrades its inventory with the [v0.4.7 guide](UPGRADE-v0.4.7.md) when you are ready.

Keelstead's agent restarts. Sites, Docker, databases and SSH keep running.

1. Record whether dispatch is running and whether management is on, as in the [v0.4.7 guide](UPGRADE-v0.4.7.md#1-install-the-programs). Let running jobs finish.
2. Run `keelstead agent pause`, and `keelstead api disable` if management is on. Take a full backup and [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive).
3. As root in the unpacked package of v0.4.8, check the files and install the programs. No unit is new.

   ```bash
   sha256sum --strict -c SHA256SUMS
   systemctl stop keelstead-password.socket keelstead-agent.service
   install -m 0755 keelstead keelstead-agent keelstead-api /usr/local/bin/
   systemctl start keelstead-password.socket keelstead-agent.service
   ```

4. Check that `keelstead version`, `keelstead-agent version` and `keelstead-api version` report v0.4.8, and that `keelstead doctor` says the same as before.
5. Put both back as you recorded them, with `keelstead agent resume` and `keelstead api enable`.

**`keelstead api enable` also adds the preview addresses of copies that exist already.** Until it ran, **Open preview** on such a copy finds no page. It reloads Caddy once.

## What changes for existing sites

- **`APP_URL` of a local `.test` site** ends with `:8443` from its next deployment. A value you entered yourself stays.
- **A staging copy** gets its own preview address as `APP_URL` with its next version.

## Return to v0.4.7

Settle every private release, let running jobs finish, pause dispatch and turn management off. Take a full backup, then install the programs of v0.4.7 in the same way and put both back as they were. Copies have no **Open preview** there. They still answer on `127.0.0.1:8443` of the server.
