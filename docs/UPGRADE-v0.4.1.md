# Upgrade Keelstead from v0.3.14 to v0.4.1

> [v0.4.1](milestones/v0.4.1.md#package-identity) was released on 25 December 2026. These steps were rehearsed on the test server with v0.4.1-rc.1, which differs only in its version. Keelstead has no stable public release yet.

**Installing v0.4.1 and upgrading the inventory are separate decisions.** On inventory 28 you can run v0.4.1 as long as you like and still return to v0.3.14. Schema 29 is **one-way**. The queue stays at schema 6.

| | v0.4.1 on inventory 28 | v0.4.1 on inventory 29 |
|---|---|---|
| Existing sites, jobs and backups | Unchanged | Unchanged |
| **Restart**, **Deploy update** and shorter confirmations | Available | Available |
| **Add site** on one page, private preview and **Put online** | Visible and disabled, with the upgrade command | Available |
| Release labels, and migrations during an update | Visible and disabled | Available |
| Return to v0.3.14 | [Reinstall the earlier programs](#return-to-v0314) | Offline restore of the set taken before the upgrade. All later work is lost. |

A server first installed with v0.4.1 [starts at 29](INSTALLATION.md) and has nothing to upgrade.

## 1. Install the programs

1. Start from v0.3.14 on [inventory 28](CLI.md#inventory-schema-28). An older inventory must be upgraded to 28 first.
2. Settle every private release, and let running and waiting jobs finish.
3. Record whether dispatch is running and whether management is on. Dispatch is running if `keelstead agent status` shows `Paused` as false. Management is on if `systemctl is-active keelstead-api.socket` prints `active`.
4. Follow [the v0.3.14 steps](UPGRADE-v0.3.14.md#1-install-the-programs) with the v0.4.1 package. They pause dispatch and turn management off. Keep the v0.3.14 package with the backup you take there.
5. Check that all three programs report v0.4.1 and that sites, routes, job history and `keelstead doctor` match your record.
6. **Put both back as you recorded them.** If dispatch was running, run `keelstead agent resume`. If management was on, run `keelstead api enable`. Leave each one off if it was off.
7. Restart one unimportant site before normal work. Use the dashboard if both are on again. Otherwise run `keelstead site restart DOMAIN`.

Stop here if you do not need the new controls yet.

### Restarts and updates

**Restart** and **Deploy update** start a new copy, check it and switch to it while the old one keeps answering. After the switch, the old copy has 15 seconds to finish the requests it already holds. A longer request, such as a slow upload or export, is cut. Run those when nobody is waiting on one.

## 2. Upgrade the inventory to 29

**There is no way back to v0.3.14 after this step** except restoring the set you saved before it.

Follow [Inventory schema 29](CLI.md#inventory-schema-29). In short, pause dispatch, take a **new** full backup with v0.4.1, verify it off the server and run the command at a terminal within 24 hours.

```bash
keelstead inventory upgrade --to=29 --backup="${ID:?Set the fresh full backup UUID}"
```

Check the server, backup and date before you type `yes`. Afterwards run `keelstead doctor`, compare every site with your record and take a new full backup. Resume dispatch if it was running before. If the command is interrupted, the inventory is either complete at 28 or complete at 29. Run it again to see which.

Sites you then set up from one form get the usual database names your framework reads, such as `DB_HOST` and `DATABASE_URL`. An existing site keeps the variables it has. It gets no new names, so **Deploy update** cannot run its Laravel migrations. Keep running those with [`site run`](CLI.md#one-off-application-commands). A name you set yourself always wins.

## 3. Try the first private site

Choose **Only me for now** on **Add site**, so nobody else can see it. Open it, deploy an update, then choose **Put online** when you are ready.

- **Caddy.** A private site needs the Caddy that the Keelstead installer provides. Previews are tested with 2.11.9. Ubuntu's own 2.6.2 is too old. Check `caddy version` first. See [Private preview](DEPLOYMENT.md#private-preview).
- **Real services.** A private site sends real mail and calls real services. Use test keys.
- **Laravel.** Read [what the image needs](DEPLOYMENT.md#laravel-behind-keelstead) before the first form. If you move an existing application, enter its old `APP_KEY`. With a new key, data that the old key encrypted cannot be read.
- **Migrations.** Leave **Run database migrations** on for a new Laravel site. An update runs them only if you choose it and enter your password. The health check does not notice a missing table, so after either one open a page that uses the database.

## Restores

A backup taken on 29 needs v0.4.1 or later. A private site can be restored only to a server already on 29. Backups taken on 28 or earlier still restore on v0.4.1.

## Return to v0.3.14

You can go back only while the inventory is at 28. The v0.3.14 agent does not know **Deploy update**. It keeps finished updates in its history, but does not start if one is waiting or running.

Check these first, with v0.4.1 still installed:

1. Record whether dispatch is running and whether management is on, as [for the installation](#1-install-the-programs).
2. Settle every private release while dispatch still runs. In the dashboard, use **Continue** or **Keep current version** on an interrupted update, and **Activate** or **Discard** on any other. Start no new changes.
3. Run `keelstead agent pause`. From here the dashboard refuses new changes. Let running jobs finish and cancel the waiting ones with `keelstead job cancel ID`.
4. An update that was still running can leave one more private release. Run `keelstead site status DOMAIN` for each site it changed. It shows the revision and the candidate ID. Then settle that release with one of the commands below.
5. Resolve every review hold.
6. Check that `keelstead agent status` shows dispatch paused and nothing open.

To keep the current version:

```bash
keelstead site discard DOMAIN --candidate=ID
```

To put the new version online, name the revision that is online now. Use `--local` instead of `--public` for a `.test` site:

```bash
keelstead site activate DOMAIN --candidate=ID --public --expected-revision=N
```

Then go back:

1. Run `keelstead api disable` if management is on.
2. Take a full backup, stop `keelstead-password.socket` and `keelstead-agent.service`, reinstall the three programs and unit files from the v0.3.14 package, reload systemd and start both units again.
3. Check that all three programs report v0.3.14 and that the sites, job history and `keelstead doctor` match your record.
4. **Put both back as you recorded them,** with `keelstead agent resume` and `keelstead api enable`. Leave each one off if it was off.

### If the v0.3.14 agent does not start

This is what a skipped check looks like: `inconsistent or unverified dashboard action history`. Your sites keep running, and the refusal changes nothing in the queue.

1. Reinstall v0.4.1 and start the agent. It never runs an interrupted update again. It repairs that site first, then records what happened.
2. Inspect the open jobs and the sites they name. Dispatch is still paused if you paused it before, so settle private releases with the two commands above.
3. Finish the checks above and return to v0.3.14. To stay on v0.4.1 instead, put dispatch and management back as you recorded them.
