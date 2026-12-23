# Upgrade Keelstead from v0.3.13 to v0.3.14

**Installing v0.3.14 and upgrading the inventory are separate decisions.** On inventory 27 you can run v0.3.14 as long as you like and still return to v0.3.13. Schema 28 adds [release folders](CLI.md#release-folders) and [files before a proxied application](DEPLOYMENT.md#files-before-the-application). **It is one-way.** The queue stays at schema 6.

| | v0.3.14 on inventory 27 | v0.3.14 on inventory 28 |
|---|---|---|
| Existing sites, jobs and backups | Unchanged | Unchanged |
| Folder controls | Visible and disabled, with the upgrade command | Available |
| Return to v0.3.13 | Reinstall the earlier programs | Offline restore of the set taken before the upgrade. All later work is lost. |

## 1. Install the programs

1. Verify the [package](milestones/v0.3.14.md) on a trusted computer before you transfer it.
2. Record the site list, revisions, job history, `keelstead doctor` and whether management is on. Turn management off with `keelstead api disable`.
3. Let running work finish, resolve holds and run `keelstead agent pause`.
4. Take a full backup, [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive) and keep it with the v0.3.13 package, settings, queue and inventory.
5. Stop `keelstead-password.socket` and `keelstead-agent.service`. Install the three programs and the unit files, reload systemd and start both units again.
6. Check that all three programs report v0.3.14 and that sites, routes, job history and `keelstead doctor` match your record.

Stop here if you do not need folders yet. Resume dispatch and turn management back on only if they were on before.

**To return to v0.3.13** while the inventory is still at 27, repeat steps 2 to 6 with the v0.3.13 package. Cancel waiting jobs first. As after every version change, a job that has not started is shown as incompatible and must be submitted again.

## 2. Upgrade the inventory

Follow [Inventory schema 28](CLI.md#inventory-schema-28). In short, pause dispatch, take a **new** full backup with v0.3.14, verify it off the server and run the command at a terminal within 24 hours.

```bash
keelstead inventory upgrade --to=28 --backup="${ID:?Set the fresh full backup UUID}"
```

Check the server, backup and date before you type `yes`. The upgrade only adds two tables. It never changes a release, a route or a container, and Caddy is not reloaded.

Afterwards run `keelstead doctor`, compare every site with your record, take a new full backup and resume dispatch.

If the command is interrupted, the inventory is either complete at 27 or complete at 28. Run it again to see which. If SQLite left a journal, use [`inventory recover`](CLI.md#recover-an-interrupted-sqlite-write).

## 3. Try the first folder

Use a staging copy. Choose the folder there, test it and promote the release. The first folder or files of a static or proxy site reload Caddy once, which can drop a connection that is just opening. Later folder changes and rollbacks do not reload it.

- **Go images from before v0.3.14** have no working directory and refuse a folder. Rebuild them with the [current template](CI-CD.md). They keep running unchanged until then.
- **PHP images** need the [standard FrankenPHP server](CLI.md#release-folders). An image with its own configuration keeps running but refuses a folder. Remove `SERVER_ROOT` and the other server variables from the site's environment first.
- **Files before a proxied application are public.** Visitors receive them without signing in to the application.

## Restores

A backup taken on 28 needs v0.3.14 or later. A single site that uses a folder can be restored only to a server already on 28. Backups taken on 27 or earlier still restore on v0.3.14.
