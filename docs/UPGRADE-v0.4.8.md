# Upgrade Keelstead from v0.4.7 to v0.4.8

> [v0.4.8](milestones/v0.4.8.md#package-identity) was released on 30 December 2026. The upgrade and the way back were tried on 30 December 2026 on a local ARM64 server with a test build. The upgrade then ran on a public AMD64 server with v0.4.8-rc.3 the same day. The way back has not run on a public server. Keelstead has no stable public release yet.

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

- **The pages of a site moved.** **Routing** is on **Domains**. **Environment** has its own page. **Logs**, **Backups** and **Settings** are icons at the end of the row, and **Back up** is on **Backups**. A switch under the name of the site changes between **Production** and **Staging**. Old links open the right page.

- **Saved values stay.** A local `.test` site from an older version keeps an `APP_URL` without the port. Add `:8443` to it yourself, such as `https://shop.test:8443`, and restart the site. New sites get the port.
- **A staging copy** starts its next version with its own preview address as `APP_URL`, if the live site has one saved and the copy has none. A restored copy does the same with a saved address of another name. See [private preview](DEPLOYMENT.md#private-preview).

## Return to v0.4.7

**Replace or remove variables that are filled from the database first.** They are marked *From the site's database* on the **Environment** page. v0.4.7 does not know them, so a version of the site that starts there would not get a usable value. Restart the site after the change, while v0.4.8 is still installed.

**Turn management off while v0.4.8 is still installed.** v0.4.7 does not know the preview addresses of copies and refuses to change a configuration that contains them. A restart of a site, for example, stops with *unrecognized Caddyfile changes; refusing to overwrite*. The sites stay online. If that happened, install the programs of v0.4.8 again, turn management off and start over. The refused restart leaves a private version behind. `keelstead site status DOMAIN` names it as *Candidate*. Remove it with `keelstead site discard DOMAIN --candidate=ID`: until then the site cannot be restarted and a host backup stays incomplete.

Settle every private release, let running jobs finish, pause dispatch and run `keelstead api disable`. Take a full backup, then install the programs of v0.4.7 in the same way and put both back as they were. A copy that runs keeps its preview address as `APP_URL` until its next version. Copies have no **Open preview** there. They still answer on `127.0.0.1:8443` of the server.
