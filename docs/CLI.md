# Keelstead CLI

[Roadmap](ROADMAP.md) · [CI/CD](CI-CD.md) · [Deployment](DEPLOYMENT.md) · [Security](SECURITY.md)

**v0.1.6** adds [persistent uploads and memory limits](#persistent-uploads-and-memory), [migration history](#one-off-application-commands) and safer recovery. Ordinary interactive site changes wait up to five seconds for the host lock, then check the current revision. After a timeout inspect status before retrying. See [CI deployment](CI-CD.md) and [operator checks](OPERATOR-CHECKLIST.md).

## Management probe

The [management setup guide](INSTALLATION.md#optional-management-probe) covers the optional service, certificate and SSH tunnel. The agent and CLI still work without it. Keep dashboard access behind the SSH tunnel.

| Local root command | Effect |
|---|---|
| `keelstead operator create` | Create the first account, an administrator, with hidden terminal input and confirmation. From v0.8.1 you can also [create it in the browser](SECURITY.md#the-first-account). |
| `keelstead operator setup-code` | **New in v0.8.1.** Print a new setup code for the first account and end the previous one. It works only while there is no account. |
| `keelstead operator create EMAIL` | **New in v0.8.1.** Add one more account. It asks for the name, the [role](SECURITY.md#accounts-and-roles), whether the person gets all sites, and the password twice. Single sites are chosen in the dashboard. The first account needs a name and an email before this works. |
| `keelstead operator list` | **New in v0.8.1.** List every account with its role, number of sites, status and two-factor login. |
| `keelstead operator reset` | Replace the password and revoke all sessions of this account, even with the agent stopped. [Two-factor login](SECURITY.md#two-factor-login) stays on. |
| `keelstead operator two-factor --remove` | Turn two-factor login off without a code, for example when the phone is lost. It ends every session of this account, cancels its requests that have not started and is written to the audit. It asks no question. If you are made to wait and did not enter wrong codes yourself, run `keelstead operator reset` first, then this command. If wrong codes were entered with the right password, it prints how many and when the last one was. If that was not you, run `keelstead operator reset` before you sign in again. Saved tokens stay. From v0.4.7 the dashboard goes on using them. Up to v0.4.6 it refused to until two-factor login was on again. |
| `keelstead operator revoke` | Revoke all sessions of this account and retain the current password. |
| `… reset EMAIL`, `… revoke EMAIL`, `… two-factor --remove EMAIL` | **New in v0.8.1.** The same for the account with this email. With only one account the email can be left out. With several it is needed. |
| `keelstead audit export` | Write redacted JSON Lines to stdout. Store the export privately off-host. |
| `keelstead api enable` | Check the account, directories, agent and port before enabling the loopback listener. Print the exact probe URL and CA fingerprint after an end-to-end check. Dashboard builds from v0.3.5-dev.1 onward also print the separate dashboard URL. After an upgrade to v0.4.8 run it once, which adds the preview addresses of existing copies. From v0.8.1 it also works without an account. It then prints a setup code for the browser. |
| `keelstead api public --off` | **New in v0.8.1.** Turn the [public address of the dashboard](SECURITY.md#the-public-address-of-the-dashboard) off. It works without the agent and the dashboard, ends every session of that address, frees its name and reloads Caddy once. The tunnel stays as it is. Turning it on is in the dashboard only. |
| `keelstead api disable` | Stop the API socket and service before waiting for the writer, then remove the management route. Repeat after interruption. For a port clash, [recover Caddy first](INSTALLATION.md#optional-management-probe), then reconcile customer work. |
| `keelstead doctor` | Warn about a clash, unfinished toggle, unavailable probe or missing optional components. A management warning alone exits 3. |

A successful change normally reloads Caddy once. Repeating the same setting requires no reload. An interrupted toggle returns to off on the next inventory write. `GET /api/v1/` returns `{"status":"inert"}`. The [session API](milestones/v0.3.4-step-b.md#session-contract) supports login and logout without a dashboard. [Environment and job reads](milestones/v0.3.4-step-c.md) require an operator session. CLI job IDs remain private. The [backup API](milestones/v0.3.4-step-d.md) queues one environment at its expected revision. Root revocation, reset and disable cancel unstarted API backups. Logout leaves them queued.

Use 15 or more characters, up to 1,024 UTF-8 bytes. Use an interactive root terminal for create and reset. Keep the password out of flags, environment variables and shell history. First start the matching agent once to upgrade the queue. Leave `keelstead-password.socket` running for offline reset. To recover from a suspected compromise, disable management, revoke sessions, reset the password, inspect queued work, and export audit history before replacing the service and restoring access.

The **firewall** and the **restart** of Keelstead's own services are in the dashboard only. In the terminal use `ufw` and `systemctl` as usual: the dashboard shows [rules from the terminal](SECURITY.md#the-firewall-of-the-server) too. `keelstead-agent firewall-undo` is the work of `keelstead-firewall-undo.service`. It takes back a change that nobody confirmed in time, and does nothing otherwise. **New in v0.8.1.**

## Local job controls

The [job guide](JOBS.md) covers the optional `v0.3.4-rc.1` agent, request JSON and upgrade order. The first dispatched job can upgrade the inventory to schema 24. Existing commands remain synchronous.

| Command | Use |
|---|---|
| `keelstead agent status` | Inspect queue depth, incompatible jobs, manual pause, host checks and review holds. |
| `keelstead agent pause` or `keelstead agent resume` | Suspend or restart dispatch. |
| `keelstead queue export --to=5 --output=NEW_DIRECTORY` | v0.3.10 local root only. [Export a paused offline queue](JOBS.md#upgrade-order) for v0.3.9. Installation is separate. |
| `keelstead job submit` | Read one typed request from stdin. Keep its UUID to recover a lost reply. |
| `keelstead job list` or `keelstead job status ID` | Inspect recent requests or a specific outcome. |
| `keelstead job cancel ID` | Withdraw pending work or request a safe stop for a standalone backup. |
| `keelstead job ack ID` | Release one review hold after checking the actual effects. This can immediately dispatch waiting work. |
| `keelstead job ack ID --after-host-restore` | Release a reviewed full-backup hold from the [formerly empty restore target](JOBS.md#holds-after-restore). |
| `keelstead job journal ID` | Read committed execution records and backup attempts without the agent. |

## Prepare a staging copy

**Development only, v0.3.4-rc.1.** Use a disposable host. The first successful preparation advances the whole inventory to schema 17. The first allocation writes schema 18. Promotion requires schema 19, managed workers require schema 20 and application schedulers require schema 21. Preserve a [compatible recovery set](BACKUP-RECOVERY.md#choose-the-operation) first. The v0.1.6 CLI cannot open schemas 17–24.

Start with an active production site and an unused `.test` target domain. Read the active revision with `site status`. This example assumes revision 3.

```bash
keelstead site status orders.example.com
keelstead site clone orders.example.com stage.example.test --prepare --expected-revision=3
```

Save the UUID printed on the `Baseline` line. Supply it as `BASELINE_ID` for the next command.

```bash
keelstead site clone orders.example.com stage.example.test --check="$BASELINE_ID"
```

Preparation records the production environment ID, requested hostname, committed revision, deployment ID, release identity, SHA-256 digest and applied configuration revision. It does not reserve the domain, copy files or settings, register a site, change routing or contact Docker. Repeating the same preparation returns the original ID. A ready private candidate has no effect on the saved source.

Checking compares the saved record to the current production deployment under the writer lock. It does not update the record. A stopped site, an interrupted switch, pending configuration, a target registered to a different site or baseline or a stale source stops the operation. Even a rollback to the same digest advances the revision. Review any change and prepare a fresh baseline. A successful check describes that instant only. Promotion repeats it while holding the inventory writer lock.

### Allocate staging

```bash
keelstead site clone orders.example.com stage.example.test --allocate="$BASELINE_ID"
keelstead site status stage.example.test
```

Allocation rechecks the source and target under the writer lock. One staging environment per application gets a new UUID and the saved baseline. Check `Application`, `Environment` and `Baseline` in status. Repeating the command while production still matches preserves the environment, settings, existing candidate and active route. If resource setup fails, fix the reported problem and retry with the same ID. Allocation never activates a route.

With `--allocate` on PHP, Go, Node.js and Docker, a managed production database triggers creation of an empty staging database with separate application and migration roles. Enabled uploads get a fresh directory mounted at `/uploads`. Keelstead copies no production rows, uploaded files, environment settings, secrets or deployment grants. Memory starts at 256 MiB. Static staging creates a private snapshot candidate. Reverse proxy allocation copies the health path and leaves the upstream unassigned.

### Seed staging with masked PostgreSQL data

The default allocation starts empty. For a migration rehearsal on representative rows, prepare the baseline first, then run `site seed` **in place of** `site clone --allocate`. It needs a new staging hostname, a managed production database and a reviewed private JSON file owned by root with mode 0600. The source keeps serving during the database snapshot. Choose a quiet maintenance window because this command holds the inventory writer.

For a `public.customers` table with exactly three columns, the following example keeps the synthetic identifier, replaces addresses with unique values ending in `@example.invalid` and clears nullable notes.

```json
[
  {"table":"customers","column":"id","action":"keep"},
  {"table":"customers","column":"email","action":"email"},
  {"table":"customers","column":"notes","action":"null"}
]
```

```bash
seed=(keelstead site seed orders.example.com stage.example.test --baseline="$BASELINE_ID" --mask=/root/mask.json)
"${seed[@]}" --check
# Review the baseline and file. Copy the printed confirmation into TOKEN.
"${seed[@]}" --confirm="$TOKEN"
```

**Several databases (v0.4.2).** Give the rules of each database under its name. Every database of the site must be listed. One without tables gets an empty list. The plain list above still works for a site with one database.

```json
{
  "orders": [
    {"table":"customers","column":"id","action":"keep"},
    {"table":"customers","column":"email","action":"email"}
  ],
  "analytics": []
}
```

Classify every stored column, including IDs, tokens and free text. `random` writes a UUID string. `null` requires a nullable column. `keep` deliberately retains the original value. Choose actions compatible with constraints and references. The command checks coverage on production and again on the unpublished copy. It also reads every database and checks that it can be copied, so the preview takes about as long as a backup. It accepts simple lowercase identifiers on ordinary public tables. Generated columns, inheritance, partitions, user triggers, row policies, materialized views, foreign tables and large objects are unsupported.

Keelstead copies migration history, generates new database credentials, applies masks in a transaction and publishes staging only after success. Settings, deployment grants and uploads start empty. Review data and integrations before authorizing an image. A mask is specific to the application. Rights and row rules that are switched off follow [the rules for a restored copy](BACKUP-RECOVERY.md#restore-a-site-without-overwriting-production). Review stored functions, defaults and other metadata separately. Treat the copy and temporary storage as sensitive. Users you added to production are not copied. A failed or interrupted import can leave an unpublished database containing production rows. Inspect the reported database and restrict access until cleanup is complete.

### Preview a container site

On an existing v0.1.6 host, [upgrade the bridge policy](INSTALLATION.md#upgrading-a-v016-test-host) first. Continue from allocation above. Replace the example repository with the exact repository of the active production image. Approve it separately for staging. Only the staging copy of a [site from files](milestones/v0.4.5-plan.md#owner-decisions) takes production's approval by itself, and only if production runs one of Keelstead's own PHP images. Check the [managed staging controls](#staging-integration-controls) and configure application-specific test adapters before starting the image.

```bash
SOURCE=orders.example.com
TARGET=stage.example.test
keelstead site authorize "$TARGET" --repository=ghcr.io/example/orders
keelstead site env list "$TARGET"
```

If the app needs a schema before its health check can pass, use [one-off commands](#one-off-application-commands) on `"$TARGET"` with `--image` set to the approved digest, then seed synthetic data. A migration requires a verified backup. Use separate test credentials. The stage has no external network access, including DNS forwarding. Use in-process fakes for dependencies.

```bash
set -eo pipefail
CANDIDATE=$(keelstead site clone "$SOURCE" "$TARGET" --launch="$BASELINE_ID" | awk '/^Candidate:/ {print $2}')
test -n "$CANDIDATE"
keelstead site activate "$TARGET" --candidate="$CANDIDATE" --local --expected-revision=0
keelstead site status "$TARGET"
curl --cacert /var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt \
  --resolve "$TARGET:8443:127.0.0.1" "https://$TARGET:8443/"
```

Launch rechecks the source, pulls the recorded digest and runs readiness and runtime checks. Repeating launch before activation returns the same ready candidate. A changed source, an unrelated candidate or an active preview stops launch. Use `site deploy` with another digest from the approved repository for later tests, including PHP 8.5. The example assumes staging revision 1.

```bash
NEXT=$(keelstead site deploy "$TARGET" --image="$ORDERS_PHP85_IMAGE" --private --expected-revision=1 | awk '/^Candidate:/ {print $2}')
test -n "$NEXT"
keelstead site activate "$TARGET" --candidate="$NEXT" --local --expected-revision=1
keelstead site clone "$SOURCE" "$TARGET" --check="$BASELINE_ID"
```

A [rollback](DEPLOYMENT.md) on the staging domain changes its code and keeps its current database and uploads. Review migration compatibility first. Use the [promotion check](#promote-a-tested-release) before switching production.

### Staging integration controls

Run `keelstead site env list STAGE.test` to see the managed settings. These values apply automatically to staging PHP, Go, Node.js and Docker web processes, one-off commands and migrations. They also apply to replacements, rollbacks and CI releases. Production receives none of these automatic overrides. Check the [isolation limits](SECURITY.md#application-integration-isolation) before testing an application.

| Function | Managed staging values | Application behavior |
|---|---|---|
| Environment | `APP_ENV=staging`, `KEELSTEAD_ENVIRONMENT=staging` | Select test configuration. |
| Email | `KEELSTEAD_EMAIL=disabled`, `EMAIL_ENABLED=false`, `MAIL_MAILER=array`, `MAILER_DSN=null://null` | Capture messages in memory or discard them. |
| Payments | `KEELSTEAD_PAYMENTS=disabled`, `PAYMENTS_ENABLED=false` | Use a simulated result and omit provider calls. |
| Webhooks | `KEELSTEAD_WEBHOOKS=disabled`, `WEBHOOKS_ENABLED=false` | Disable dispatch and retries. |
| Queues | `KEELSTEAD_QUEUE=disabled`, `QUEUE_ENABLED=false`, `KEELSTEAD_QUEUE_NAMESPACE=staging-<environment UUID>` | Disable publishing and consumption. Keep test fixtures in the stage namespace. |
| Scheduling | `KEELSTEAD_SCHEDULER=disabled`, `SCHEDULER_ENABLED=false` | Skip timer registration and scheduled jobs. |

Read the strings explicitly. For example, compare `KEELSTEAD_EMAIL` with `disabled` before constructing a mail client. A nonempty string such as `false` can evaluate as true in some languages. Confirm your application's adapters recognize these controls. Test the actual checkout, email and background job paths using synthetic data.

Conflicting values fail the entire settings change. Use `site env unset` to remove a conflicting stored key. Unsetting a stored value leaves the built-in control in effect. A conflicting image default requires a clean build. Discard obsolete private candidates and deploy fresh ones after upgrading an earlier development build.

### Preview a reverse proxy

Start with a deployed proxy and a separate test service. This example assumes production revision 1 and a dedicated application listening on `127.0.0.1:18082`. The test service must return HTTP 200 at the source health path. Use an application with test data and disabled delivery and scheduling. Keelstead manages the route only.

```bash
set -eo pipefail
SOURCE=api.example.com
TARGET=api-stage.test
TEST_ORIGIN=http://127.0.0.1:18082
BASELINE_ID=$(keelstead site clone "$SOURCE" "$TARGET" --prepare --expected-revision=1 | awk '/^Baseline:/ {print $2}')
test -n "$BASELINE_ID"
keelstead site clone "$SOURCE" "$TARGET" --allocate="$BASELINE_ID"
keelstead site authorize "$TARGET" --test-upstream="$TEST_ORIGIN"
keelstead site deploy "$TARGET" --upstream="$TEST_ORIGIN" --dry-run
CANDIDATE=$(keelstead site deploy "$TARGET" --upstream="$TEST_ORIGIN" --private --expected-revision=0 | awk '/^Candidate:/ {print $2}')
test -n "$CANDIDATE"
keelstead site activate "$TARGET" --candidate="$CANDIDATE" --local --expected-revision=0
keelstead site status "$TARGET"
```

Use `--test-upstream` only at approval. Deployment and rollback recheck the saved approval and production baseline before probing the test service. Dry runs skip the probe. A production change leaves the old preview available for inspection and blocks further upstream changes until you [refresh the preview](#refresh-a-preview). Retiring the stage leaves the external application running.

### Preview a static site

Use an active static site with a verified snapshot on a disposable host. Substitute its hostname and current revision. The commands below assume revision 1 and a new target.

```bash
set -euo pipefail
SOURCE=www.example.com
TARGET=preview.example.test
BASELINE_ID=$(keelstead site clone "$SOURCE" "$TARGET" --prepare --expected-revision=1 | awk '/^Baseline:/ {print $2}')
test -n "$BASELINE_ID"
CANDIDATE=$(keelstead site clone "$SOURCE" "$TARGET" --allocate="$BASELINE_ID" | awk '/^Candidate:/ {print $2}')
test -n "$CANDIDATE"
keelstead site activate "$TARGET" --candidate="$CANDIDATE" --local --expected-revision=0
CA=/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt
curl -fsSi --cacert "$CA" --resolve "$TARGET:8443:127.0.0.1" "https://$TARGET:8443/"
keelstead site clone "$SOURCE" "$TARGET" --check="$BASELINE_ID"
```

The preview listens on loopback only. Use [static deployment](#static-and-proxy-candidates) on the staging hostname for subsequent edits. If the initial copy fails, verify the original files and retry allocation with the same ID. An existing candidate or active preview is preserved. Use `site status` to inspect it before activating anything.

### Refresh a preview

A production change invalidates the baseline and leaves the preview available for inspection. To refresh, preserve any staging work you need, [retire the stage](#delete-a-site) and prepare a new baseline. Retiring a stage preserves its history and retained files. Reusing its domain assigns a new UUID. Retire staging before deleting its production site.

## Promote a tested release

Use an active private staging deployment. Record the staging revision you tested and the original clone baseline UUID. The **stage comes first**. This example uses staging revision 2. The baseline already identifies the production revision.

```bash
keelstead site status stage.example.test
keelstead site migrations stage.example.test --compare=orders.example.com
keelstead site promote stage.example.test orders.example.com \
  --baseline="$BASELINE_ID" --stage-revision=2 --check
```

Review the image digest or file digest, production identity and settings revision, and all pending or retained migrations. The check probes both sites without creating a candidate or a backup. It returns a `Confirmation` token for those exact inputs. Copy it to `TOKEN` after completing application tests. A new deployment, candidate, migration decision or settings change requires another check. For a stale production baseline, [refresh the preview](#refresh-a-preview) and retest the reconciled release.

For PHP, Go, Node.js or Docker with no outstanding migration, explicitly confirm that this switch needs no schema change.

```bash
keelstead site promote stage.example.test orders.example.com \
  --baseline="$BASELINE_ID" --stage-revision=2 --confirm="$TOKEN" --schema=unchanged
```

For pending additive changes, first [reconcile history](#reconcile-migration-history) and verify that the old and new versions can both run against the expanded schema. Supply one JSON array of executable and argument strings per pending job, in the displayed order. Omit completed jobs. This example supplies one tested command.

```bash
printf '%s\n' '[["php","artisan","migrate","--force"]]' |
  keelstead site promote stage.example.test orders.example.com \
    --baseline="$BASELINE_ID" --stage-revision=2 --confirm="$TOKEN" \
    --schema=expand --commands-stdin
```

Keelstead verifies every argument array against the corresponding staged command fingerprint before it creates the backup. The input limit is 1 MiB. Never put a credential into a command argument. `expand` is your compatibility declaration. Keelstead cannot prove the effects of arbitrary migration code. Defer destructive changes to a separate maintenance window.

For a **static site**, use the same check and confirmation commands without schema or command flags. Production receives an independent copy of the verified static bundle. For a **reverse proxy**, also supply `--upstream=URL` to both commands. Production also receives a copy of the files that staging tested, and `--check` prints their number and size. A staging release without files removes them from production. The check then warns with the number of files and their size. Explicitly authorize the production URL first. The approval binds its pinned address. Staging keeps its dedicated test endpoint.

Promotion preview validates routes without reloading Caddy. Successful promotions, updates and rollbacks on an existing hostname with a current configuration also avoid a reload for all site types. Check [which operations can interrupt opening or idle connections](DEPLOYMENT.md#switching-traffic) before scheduling other changes.

A successful switch creates a new production revision. [Rollback](#routing-and-rollback) restores the preceding distinct release and keeps live rows, uploads and applied schema changes. Promotion transfers managed workers and scheduler ownership. Coordinate external writers separately. Read the [failure and recovery procedure](DEPLOYMENT.md#v02-promotion-workflow) before using it.

## Worker inventory upgrade

**The schema migration passed Step A review.** The optional `keelstead site worker --upgrade` command upgrades every environment on the host to inventory schema 25. It takes no domain. Only this command applies the migration. Existing single-worker commands continue to work on older inventories.

1. Follow the [agent upgrade order](JOBS.md#upgrade-order). Save a verified full backup and the matching binaries, configuration, queue state, inventory and application data. Before starting `v0.3.2-dev.7`, [drain and remove all labelled worker and scheduler containers](BACKUP-RECOVERY.md#downgrading-from-schema-25) and restore compatible state.
2. On the isolated review host, run `keelstead site worker --upgrade`. It uses the exclusive writer, checks for unfinished operations and commits all missing prerequisites and worker tables together. A repeat leaves schema 25 intact. The command does not contact Docker.
3. Compare `keelstead site worker DOMAIN --status` and `keelstead site scheduler DOMAIN --status` with the previous state. Run `keelstead site reconcile` to verify the running containers. A matching old worker keeps its name until it drains. Inspect conflicting container IDs before retrying.

After a whole-host restore, suspended definitions stay inactive through public cutover. Review the [saved commands and counts](BACKUP-RECOVERY.md#resume-suspended-workers) with `keelstead site worker DOMAIN --suspended`. Resume chosen groups after cutover and enable the scheduler separately.

## Inventory schema 26

**Introduced in v0.3.6.** Run this opt-in upgrade before [registering a Node.js service](DEPLOYMENT.md#nodejs-http-service) or importing one site. Neither operation changes the schema. The five existing types work on schema 25.

1. Use matching CLI and agent builds. Finish active work and resolve any interrupted operations. If the inventory is older than 25, complete the [worker upgrade](#worker-inventory-upgrade) first.
2. Save the pre-upgrade programs, settings, inventory, queue and matching application data. Take a fresh [full backup](BACKUP-RECOVERY.md#encrypted-backups). Enter its UUID once in the example below. The command checks the local encrypted archive against the receipt. For a separate check of the decrypted manifest, use the [off-host procedure](BACKUP-RECOVERY.md#check-a-downloaded-archive).
3. Review the displayed server ID, backup ID and UTC completion time. Older programs including v0.3.5 cannot open 26, even after all Node.js sites are retired. Downgrading requires a coordinated restore of the pre-upgrade set. Account for subsequent writes and jobs first.

```sh
keelstead backup create &&
printf 'Full backup UUID > ' &&
read -r ID &&
keelstead inventory upgrade --to=26 --backup="$ID"
```

Without `--backup` the command asks for the UUID. Confirmation always uses the controlling terminal. Type `yes` or `y` to proceed. An empty answer, EOF or a missing terminal cancels the upgrade. The CLI refuses `--yes`. Repeating the command on a valid schema 26 returns success without opening the terminal or needing the old archive.

The backup must be a complete local host archive from this server with a matching [inventory digest](BACKUP-RECOVERY.md#inventory-freshness-for-schema-26). The CLI refuses site archives, partial fallback copies, damaged ciphertext and older receipts without that digest. The archive can still be valid for restore after the inventory moves on.

If a site, setting or job changes the inventory after the snapshot, even while the backup is copying, take a new full backup and use its new ID. The CLI checks the digest before asking for confirmation and again under the exclusive writer. Archive verification and the prompt leave the writer free. The completion time remains visible so you can judge the recovery point for uploads and application databases.

If interrupted, repeat the command. SQLite can recover an uncommitted rebuild under exclusive admission. A completed upgrade reports `Inventory already at schema 26.` Never lower the schema number manually.

## Production processes

The [management queue](JOBS.md) tracks operator requests. The workers below run inside hosted applications. Named groups, explicit counts, scaling, suspended listings and resume require the [worker inventory upgrade](#worker-inventory-upgrade). The existing single-worker commands and `--list` also work on older inventories. Use `keelstead site worker DOMAIN --list` to inspect desired, running and draining counts, slot numbers, health, deployments and recorded container IDs. A draining worker can still be running. A blank container ID means the inventory has no binding yet. If inspection fails, the slot shows `state=unknown` and an error alongside its recorded binding. The running count includes only confirmed running slots.

On an active production PHP, Go, Node.js or Docker site, enable one or more worker groups, a single application scheduler or both. Use an executable present in every release you plan to deploy or roll back to. For example, on a Laravel site with the PHP CLI installed, run

```bash
keelstead site worker orders.example.com --enable --drain-timeout=30 -- php artisan queue:work
keelstead site worker orders.example.com --status
keelstead site worker orders.example.com --list
keelstead site scheduler orders.example.com --enable -- php artisan schedule:work
keelstead site scheduler orders.example.com --status
keelstead site status orders.example.com
```

Omitting `--group` selects `default`. The original `--status` keeps its single-worker output. An explicit `--group=NAME --status` reports a missing group and exits 1. For a named group, `--disable` prints `Worker group mail disabled.` when it removes `mail` and `No worker group named mail` when the name was already absent. Both exit 0 so retries are safe. An incomplete drain returns an error. Use `--group=default --status` to see every slot in that group. The scheduler has no group, replica or resume flags. Its [force option](#recover-a-stuck-or-legacy-laravel-scheduler) is limited to the exact Laravel scheduler command. It requires a pending drain unless the container predates Docker init support.

For separate application queues, choose group names of 1–32 lowercase ASCII letters, digits or hyphens, starting and ending with a letter or digit. On an upgraded host, use

```bash
keelstead site worker orders.example.com --group=mail --enable --replicas=4 -- php artisan queue:work --queue=mail
keelstead site worker orders.example.com --group=imports --enable --replicas=2 -- php artisan queue:work --queue=imports
keelstead site worker orders.example.com --list
keelstead site worker orders.example.com --group=mail --scale=2
keelstead site worker orders.example.com --group=mail --status
keelstead site worker orders.example.com --group=imports --disable
```

Choose 1–32 replicas per group. Omitting `--replicas` starts one worker in a new group and preserves the count on a repeat. Use `--scale=N` to change the count and `--disable` to remove the group. Disable and drain a group before changing its command or timeout. A stuck surplus slot blocks an increase. Inspect that group before retrying.

**Count workers across all groups, including `default`.** The following limits assume one web container and no other attached endpoints. Each replica still needs [memory](RUNTIME-MANAGEMENT.md#container-memory). A draining worker continues to use an address while attached.

| Release bridge | Container addresses | Workers with scheduler | Workers without scheduler |
|---|---:|---:|---:|
| New release from dev.9 (`/26`) | 61 | 59 | 60 |
| Older release (`/29`) | 5 | 3 | 4 |

Upgrading the CLI and agent leaves existing networks in place. If a `/29` cannot fit the requested count, deploy the site again first to obtain a `/26`, then retry. A candidate prepared before the upgrade also keeps its original bridge. Discard it and prepare a fresh candidate if it is too small. Leave Docker networks under Keelstead's control.

Before increasing a count, enabling the scheduler or resuming a group, Keelstead counts all desired replicas, including missing ones. A refused increase preserves the previous counts and scheduler. New releases need a free [network block](SECURITY.md) even during rollback. If dev.8 saved more workers than the `/29` can run, a direct redeploy with dev.9 can restore the desired count on a fresh `/26` without scaling down first. A rollback also creates a fresh bridge, but changes the release. Check the current revision before choosing it. If immediate redeployment is impractical, reduce or disable excess groups and run `keelstead site reconcile`. Verify the active revision, workers and scheduler. For a queued switch, [review and acknowledge the hold](JOBS.md#which-control-to-use) only after recovery.

The command after `--` replaces the image entrypoint and arguments. Keelstead stores the arguments in plaintext in SQLite and passes them directly to Docker. Put credentials in [secret settings](#environment-settings-and-secrets). Each process uses the committed image, active settings, runtime database access, uploads and deployment bridge. Budget one additional container at the configured memory limit for each worker replica and one for the scheduler. Staging, private candidates, static sites and reverse proxies never receive managed processes.

Handle SIGTERM by refusing new jobs, completing or safely returning the current job and exiting. The timeout is in seconds, with a default of 30 and a range of 1–60. A timeout stops the switch. Keelstead leaves the job to finish. Inspect `--status` and run `keelstead site reconcile` after it exits. A process that ignores SIGTERM needs operator intervention. Docker restarts the running service after a crash. A running state confirms process liveness only. Monitor queue progress separately.

**Laravel**. Enable PHP's pcntl extension for graceful `queue:work` shutdown. Without it, the worker may ignore SIGTERM. Workers keep their existing entrypoint and stop behavior.

From v0.3.12, the exact scheduler command `php artisan schedule:work` runs under Docker's init whether enabled here or from the dashboard. During a managed drain, Keelstead waits for all other processes in this container to exit, including detached `runInBackground()` tasks. It briefly holds the idle scheduler to check for a new tick before sending SIGTERM through init. A busy scheduler at the deadline stays running. The switch stops and the previous release stays live. After tasks finish, run `keelstead site reconcile`, inspect the scheduler and site, and retry the interrupted operation. Check any held job before acknowledging it. A pending disable stays disabled after reconciliation. A long task or overlapping ticks can require a quiet maintenance window. Custom commands and wrappers keep their own signal handling.

During a switch Keelstead saves the drain state of all affected processes, stops the scheduler, then lets workers finish concurrently. If a worker times out before commit, Keelstead keeps the old release live and gives the other workers up to two minutes to resume. It preserves outstanding drains for reconciliation. A further reduction can succeed in lowering the target while reporting an earlier slot still draining. That slot continues to count against memory.

If a committed switch leaves a worker broken and the scheduler missing, the direct command reports that scheduled tasks are off. Reconciliation repeats the warning when it confirms the scheduler is missing or exited, including when the scheduler itself fails to start. After a switch, read `site scheduler DOMAIN --status` for blocking worker slots and `doctor` for conflicts, including the container ID. If a job reports `switched`, check the active revision before taking action. Repair the worker problem and run `keelstead site reconcile`. A second rollback can switch traffic back to the release you just left.

If a production worker remains stuck after a graceful drain times out, use `keelstead site worker DOMAIN --group=mail --force --check` for the mail group. Omit `--group` on both commands for the default group. Preview completes cleanup of any draining worker that has already exited. If no force is needed it returns no token. A changed set of workers invalidates an earlier token. Repeat `--check` before confirming. Inspect the queue and current deployment. Forced removal can lose or duplicate an in-flight job. Confirm with `keelstead site worker DOMAIN --group=mail --force --confirm="$TOKEN"` only after accepting that risk. Keelstead checks the worker generation, deployment and exact Docker container again. Retry the interrupted rollback immediately, or reconcile to resume an enabled worker. A worker disabled before forcing remains disabled.

Use a foreground scheduler that handles timing itself. Disable any external cron entry or in-app copy first. `Scheduler owner` identifies the production deployment eligible to schedule jobs. Compare it with `Active deployment` in `site status` and the running scheduler’s `deployment=` field. During a drain the old process can still be finishing while the owner reads `none`. If the owner exists but the process is missing, run `keelstead site reconcile`. Investigate conflicting Docker containers before attempting recovery. Keelstead refuses to take over an unverified process.

Ownership covers one Keelstead host and one production site. A handoff can leave a brief gap. Keep scheduled jobs idempotent and decide how the application should handle missed ticks. The [backup timer](BACKUP-RECOVERY.md#scheduled-backups) runs independently.

Repeat an identical enable or disable command to retry it. A missing or exited scheduler starts only after all required workers are running. This includes startup after a release switch. If a worker fails later, reconciliation reports the failure and leaves the running scheduler on the committed release alone. Explicit drains and disables still take effect. A scheduler-only site can start independently. Site stop drains both roles and keeps their commands for site start. Deletion drains them before retiring the site. Rollback uses the current commands with the restored release. To replace the commands or change their timeouts, disable the relevant roles first.

```bash
keelstead site scheduler orders.example.com --disable
keelstead site worker orders.example.com --disable
```

### Recover a stuck or legacy Laravel scheduler

**Wait for scheduled tasks to finish first.** Run `keelstead site reconcile` and check scheduler status. If a task never finishes, it can block deployment, rollback or disable. Forced removal is a last resort and always needs a separate CLI confirmation.

Only the exact command `php artisan schedule:work` qualifies.

- **With Docker init**, a drain must already be pending. Otherwise retry the interrupted operation first, or disable the scheduler if you intend to keep it off.
- **Legacy container without init**, with or without a pending drain. An upgrade leaves the original container in place. Laravel running as PID 1 can ignore SIGTERM indefinitely, even with pcntl. Plan a quiet window between ticks to replace it.

```bash
keelstead site scheduler orders.example.com --status
keelstead site scheduler orders.example.com --force --check
```

The read-only preview identifies the container, reports legacy or pending drain status and lists host PIDs and executable names. It omits arguments because they can contain secrets. This is a snapshot. Check the application's task logs, including background work, before deciding. **Forced removal can lose a running task.** If the scheduler exits after review, run `keelstead site reconcile` and check status again.

If you accept the risk, set `TOKEN` to the confirmation printed above and run the following commands.

```bash
keelstead site scheduler orders.example.com --force --confirm="$TOKEN"
keelstead site reconcile
keelstead site scheduler orders.example.com --status
```

A changed container, deployment, generation or drain state requires a new review. Removal never starts another scheduler itself. Reconciliation starts an enabled scheduler under init when its workers are ready. A pending disable stays off. Check the owner and active deployment before retrying any interrupted operation. To return to v0.3.11, first disable and drain Laravel scheduling during a quiet interval using the newer version. The older release can inspect an initialized scheduler but has no task-aware drain.

## Host setup

Use [`keelstead recovery verify`](SECURITY.md#recovery-drill) with a private inventory snapshot, the declared key version and the matching decrypted export on stdin. Fresh development installs use key v2. Existing v1 hosts retain their version.

Read the [installation guide](INSTALLATION.md) before running the CLI as root on a fresh Ubuntu 24.04 LTS test host.

| Command | Behavior |
|---|---|
| `keelstead install --dry-run` | Print the proposed phases and check for conflicts without provisioning the host. |
| `keelstead install` | Review changes interactively, install dependencies, initialize state and run diagnostics. |
| `keelstead install --non-interactive --config install.yaml` | Apply the same phases using a public `recipient` and optional `recovery_dir`. |
| `keelstead init --recipient PUBLIC_KEY` | Initialize state separately and leave an encrypted export pending. Add `--recovery-dir /mnt/recovery` to write directly to protected mounted storage. |
| `keelstead init` | Prompt for a public recipient on a fresh terminal or retry existing host initialization. Preserve the key and server ID. |
| `keelstead recovery status` | Show pending download, confirmed download or mounted export status. |
| `keelstead recovery export` | Stream only the pending age ciphertext to redirected output. Run from a workstation over SSH without a pseudo-terminal. |
| `keelstead recovery confirm --sha256 CHECKSUM` | Compare the downloaded file's digest and clear the pending download on a match. |
| `keelstead doctor` | Check host paths and permissions, inventory, local key, recovery state, Docker Engine, Caddy, PostgreSQL and MySQL if it is installed. Warn if visitors can be dropped when routes change, or if the server clock is not synchronised. |
| `keelstead version` | Print the build version on the workstation or server. |

### Exit codes

| Code | Meaning |
|---|---|
| `0` | Success. Standalone `init` reports service failures separately from initialization. |
| `1` | Operation or readiness check failed. A service failure takes priority over a recovery warning in `doctor` and `install`. |
| `2` | Invalid command or arguments, or binary export to a terminal. |
| `3` | Recovery download awaiting confirmation. Follow the [workstation steps](INSTALLATION.md#4-download-and-confirm-recovery). |

## Site registration and preview

Complete recovery first. On a disposable test host, set `HELLO_IMAGE` to a fully qualified, lowercase registry and repository followed by `@sha256:` and 64 lowercase hexadecimal digits. The [walkthrough](milestones/v0.1.2.md#try-the-current-build) uses a synthetic reference. DNS and registry access are unnecessary for preview.

```bash
keelstead doctor
keelstead site create hello.example.com --type=docker --port=8080 --health=/health
keelstead site list
keelstead site status hello.example.com
keelstead site deploy hello.example.com --image="$HELLO_IMAGE" --dry-run
```

| Current command | Result |
|---|---|
| `site create DOMAIN --type=TYPE --port=PORT --health=PATH [--database=postgresql]` | Save the site and creation job. Repeating the same request returns the original ID. Changing settings for a registered domain fails. Choose `docker`, `php`, `go` or `node` (schema 26). For other types see [static and proxy candidates](#static-and-proxy-candidates). |
| `site list` | Show domain, type, port, health path, revision, recorded state, observed container state and HTTP readiness. |
| `site status DOMAIN` | Show the active deployment ID, release ID, image, backend, live state, uptime, readiness and latest candidate details or failure. |
| `site deploy DOMAIN --image=IMAGE --dry-run` | Check the reference syntax, host state and services. Print the target platform and planned loopback binding. No image pull, candidate, port reservation, route or deployment job is created. |

For all site types, use an ASCII domain with at least two labels. Case and a final DNS dot are normalized. For a container site, supply an internal port from 1 through 65535 and an absolute HTTP path such as `/health`. Paths accept letters, digits, slashes, periods, underscores, hyphens and tildes. Queries, fragments, repeated slashes and dot segments are rejected.

All site commands require completed recovery. Container preview and private launch also require all three services. The CLI rejects tags, unqualified names, missing digests and conflicting or omitted deployment modes with exit code `2`. The preview cannot verify actual image contents or application health.

## Private candidates

Use the [working AMD64 example](../README.md#launch-a-private-docker-site) or a trusted public image that supports the [current container restrictions](SECURITY.md#private-container-settings). The development CLI connects to the local Docker socket. The image must be public, or covered by a [credential for private images](SECURITY.md#private-images) saved in the dashboard. See [restricted CI deployment](#restricted-ci-deployment) for delegation.

| Command | Result |
|---|---|
| `site authorize DOMAIN --repository=REGISTRY/PATH` | Bind the site to one exact repository as the host administrator. Repeating it is safe. Changing repositories is unsupported. |
| `site deploy DOMAIN --image=IMAGE --private` | Verify the repository, pull and inspect the pinned image, start one private instance and require HTTP 200. The optional `--expected-revision=0` guard defaults to zero. |
| `site deploy DOMAIN --image=IMAGE --root=FOLDER --private` | Launch the image in a [folder of the release](#release-folders). |
| `site discard DOMAIN --candidate=ID` | Remove the named current private container and bridge after verifying ownership. Keep the registration, cached image and history. |

Successful launches print a loopback URL reachable on the server. The current route and revision stay unchanged. Repeating a launch checks the existing candidate. Discard unfinished candidates by their exact ID before trying a different digest. Retry an interrupted cleanup at `removing` with `site discard`. From v0.4.5 the agent also retries it every 15 seconds while Docker answers.

## Release folders

**New in v0.3.14. Requires [inventory schema 28](#inventory-schema-28).** Each release can serve or start from its own folder. Write it without a leading slash, such as `public` or `dist/en`. For PHP a single dot serves the whole application directory. For every other type it means the same as no folder.

| Site type | The folder is | Without a folder |
|---|---|---|
| PHP | The document root inside the image, such as `public` for Laravel. Workers, the scheduler, `site run` and Artisan stay in the application directory. | Set by the image |
| Static | The part of the bundle that visitors receive. It needs an `index.html`. | Whole bundle |
| Go, Node.js, Docker | The directory where the web process, workers, scheduler and one-off commands start. | Set by the image |
| Reverse proxy | The part of the [uploaded files](DEPLOYMENT.md#files-before-the-application) served before the application. | Whole bundle |

| Command | Result |
|---|---|
| `site root DOMAIN FOLDER --private --expected-revision=N` | Prepare the active release again as a private candidate in another folder. Image, bundle and upstream stay the same. |
| `site root DOMAIN --default --private --expected-revision=N` | Prepare it without a folder. |
| `site deploy DOMAIN … --root=FOLDER` | Choose the folder with a new image, bundle or set of proxy files. `--default-root` clears it. Without either option the active folder is kept. |

Test the candidate, then [activate it](#routing-and-rollback) as usual. To try the folder on staging first, run the same command on the staging domain and [promote the release](#promote-a-tested-release). Rollback restores the folder of the earlier release, even when only the folder changed.

A tested migration belongs to the folder it ran in. `site migrations` and the promotion check print it as `folder=`. If staging moved to another folder afterwards, promotion stops before the backup and names both folders. Put the tested folder back, promote, then change the folder as its own release.

Keelstead checks the folder before the candidate starts and never corrects a name. A missing folder, a link, a folder that the application cannot open and an image without a usable working directory are refused. The live release keeps running. With `.` a PHP site can expose project files such as `composer.json`, so the command prints a warning.

**PHP needs the standard FrankenPHP server.** A changed configuration can ignore the folder and serve the whole project. Keelstead therefore refuses an image unless all of this is true:

- `/etc/frankenphp/Caddyfile` has the same active lines as the [official file](../internal/engine/frankenphp.txt). Comments and indentation may differ. There is no `Caddyfile.d` directory.
- The image starts it with the official command, without other arguments.
- The working directory uses only letters, digits, dots, dashes, underscores and slashes.
- In the image, `SERVER_NAME` lists addresses with a port and `FRANKENPHP_CONFIG` sets only `num_threads`, `max_threads` or `max_wait_time`. The other variables of that file are empty. Worker mode is not supported together with a folder.

Set those variables in the image, as the [PHP template](../templates/ci/php.Dockerfile) does. The site's environment cannot contain them while a release has a folder: `SERVER_ROOT`, `SERVER_NAME`, `FRANKENPHP_CONFIG`, `CADDY_GLOBAL_OPTIONS`, `CADDY_EXTRA_CONFIG`, `CADDY_SERVER_EXTRA_DIRECTIVES`, `MERCURE_TRUSTED_ISSUERS` and `MERCURE_EXTRA_DIRECTIVES`. Images with their own configuration keep working without a folder.

A CI key cannot choose a folder. Its deployments keep the active one.

## Restricted CI deployment

The operator registers a PHP, Go, Node.js or Docker Image site and authorizes its repository before granting access. A static site needs no repository, only its first version. Run `keelstead ci key DOMAIN --local < deploy.pub` or select `--public` for a public site. The command prints one restricted authorized_keys entry from a plain Ed25519 public key. It leaves SSH configuration untouched. Follow the [host setup instructions](CI-CD.md#prepare-the-host).

The key can request `status` or `deploy REVISION IMAGE` over SSH. Deployment includes the private launch and HTTPS activation. The key fixes the target site and visibility. A mismatched image repository, open candidate, stopped site or stale revision blocks the request. After a disconnect, check [committed state](CI-CD.md#ssh-protocol-and-recovery) before retrying.

**New in v0.4.6.** These need [schema 34](#inventory-schema-34) and a key that you first add on the page [Set up CI](CI-CD.md#set-up-ci-in-the-dashboard):

```bash
keelstead ci install DOMAIN --key='ssh-ed25519 AAAA...'
keelstead ci remove DOMAIN --key='SHA256:...'
```

- `ci install` adds one restricted line to root's SSH file and activates the key. You can repeat it if it was interrupted.
- `ci remove` blocks a key for good and takes out its line. It takes the public key or its SHA256 fingerprint, and also works for a key made with `ci key`. A line for this site goes in any case, also if the key ended before its installation was finished or if the list cannot be written. The command then says what is missing. It also says so if another line with the same key stays, for example one of your own.

Run `keelstead ci history DOMAIN` on the host to inspect the last 25 accepted CI requests as JSON. Each entry includes the UTC start time, SHA-256 fingerprint of the key in hex, image, expected revision, candidate job ID and step. A route attempt adds its latest step. A committed change includes the new revision. Rejections before a candidate job starts are outside this history. For files that CI sends to a site from PHP, Node.js or static files, see [Files over SSH](CI-CD.md#files-over-ssh).

## Static and proxy candidates

| Command | Effect |
|---|---|
| `site create DOMAIN --type=static [--spa]` | Register a static site. SPA mode enables an index fallback for extensionless navigation. |
| `site deploy DOMAIN --dir=PATH --dry-run` | Read the server-side directory and print its manifest digest without saving a release. |
| `site deploy DOMAIN --dir=PATH --private` | Snapshot and verify the files. Retain the candidate ID for activation. |
| `site create DOMAIN --type=proxy [--health=/]` | Register a reverse proxy. Readiness defaults to `/`. |
| `site authorize DOMAIN --test-upstream=URL` | Approve a separate destination for a bound staging proxy. |
| `site authorize DOMAIN --upstream=URL [--allow-private]` | Approve an exact production destination and print the pinned address. Use only trusted application services. `--allow-private` is needed for a private network or another port of this server, see [destinations](#destinations-of-a-reverse-proxy). |
| `site deploy DOMAIN --upstream=URL --dry-run` | Check approval and preview the digest without calling the upstream. |
| `site deploy DOMAIN --upstream=URL --private` | Require HTTP 200 from the approved destination without following redirects. |
| `site deploy DOMAIN --upstream=URL [--health=PATH] [--keep-host=on\|off] --private` | Also choose the health path of this version, and which name the service gets. |
| `site follow DOMAIN --on` or `--off` | Let the site take a new address of its service by itself, or keep the pinned one. |
| `site deploy DOMAIN --upstream=URL --files=DIR [--root=FOLDER]` | Serve matching files before the application, optionally from one folder of the bundle. See [files before the application](DEPLOYMENT.md#files-before-the-application). |
| `site deploy DOMAIN --upstream=URL --default-root` | Keep the files and serve the whole bundle again. |
| `site deploy DOMAIN --upstream=URL --no-files` | Leave the files out of the next release. |

Combine the file options with `--dry-run` or `--private`. Both print the number and size of the files that anyone can download. Without a file option, a new release keeps the files and folder of the active one.

Use one deployment input and one mode. `--private` records a candidate without publishing a URL. `site discard DOMAIN --candidate=ID` clears that candidate and retains copied files. Use `site list` or `site status DOMAIN` to check active HTTPS readiness. The port and container columns show `-`. Neither type accepts a database, environment commands, one-off processes, container logs or container lifecycle commands.

See the [static file limits](DEPLOYMENT.md#static-website) and [upstream policy](DEPLOYMENT.md#reverse-proxy).

### Destinations of a reverse proxy

**New in v0.7.1.** These need inventory schema 39. Before that upgrade a proxy leads to a public HTTPS name on port 443, or to `http://127.0.0.1` on a port from 10000 to 19999.

| Destination | Example | Needs |
|---|---|---|
| A public name, also with a port | `https://app.example.com:8443` | A certificate that fits the name. HTTP is refused. |
| A private network, as an address or a name | `http://10.0.0.5:3000` | `--allow-private` |
| A service on this server | `http://127.0.0.1:3000` or `http://localhost:3000` | `--allow-private` outside 10000 to 19999. The port must be free for it: ports of Keelstead, Caddy, SSH, databases, containers and system services are refused. |

- **Some addresses are always refused**, however they are written and whichever name leads to them. The [security page](SECURITY.md#destinations-of-a-reverse-proxy) lists them.
- **Every answer of DNS has to obey the rules.** One bad answer refuses the name.
- **`--keep-host=on`** sends the domain that the visitor asked for. `off` sends the name of the service. Without the option, a new proxy sends the visitor's domain to a service on this server and the name of the service to any other, and a later version keeps the choice of the one that is online. Visitors' domains are always in `X-Forwarded-Host`. The certificate is always checked against the name of the service.
- **A rollback returns the destination, the health path and that choice.** If it leads to a private network or this server again, the dashboard asks for the password.
- **Changing the destination does not reload Caddy.** Requests that run finish at the old address. The first version of an older proxy that uses one of these options reloads Caddy once.

**When the service moves.** Every five minutes the agent asks DNS for the name of each proxy that is online, and sends one request to the health path of the address in use. If DNS no longer gives that address, or it stopped answering, the dashboard names the new one. Nothing changes until you approve it, for example with `site authorize` and `site deploy`.

`site follow DOMAIN --on` takes it without you. This works only for a public HTTPS name, and only if all answers obey the rules, the certificate fits and the health path answers 200. While the old address still works, the new one has to be there in two checks, and a site changes three times a day at most. If the old one is dead it changes at once, up to twelve times a day. After that the site keeps its address and the dashboard says so. Each change is a version in the history. A name that moves from the internet into a private network is never taken. If DNS does not answer, or the queue is paused, nothing happens.

## Routing and rollback

In `v0.3.4-rc.1` direct `site rollback` waits without a fixed admission deadline and prints the blocker when it changes. This includes [live work on another site](JOBS.md#which-control-to-use). An abandoned operation still requires reconciliation. Ctrl-C, a hangup or a detected output disconnect withdraws a waiting command.

If you press Ctrl-C during a drain, workers may still be stopping and the scheduler may already be off. Check `keelstead site status DOMAIN` and run `keelstead site reconcile` to finish pending drains and resume processes on the committed release. Check worker and scheduler status before retrying.

If the connection drops during a switch, inspect site status and the journal before trying again. Another rollback can bring the unwanted release back. A [queued rollback](JOBS.md#waiting-for-the-host-writer) survives client disconnects. Either entry point can interrupt a promotion during its safety backup. After the first production intent commits, rollback waits and rechecks the revision.

Read the current revision and candidate ID with `site status`. First activation expects revision zero. For a replacement, supply the current `--expected-revision=N` to both `deploy --private` and `activate`. Stale requests fail before switching. The first activation fixes the site's visibility.

| Command | Behavior |
|---|---|
| `keelstead site activate DOMAIN --candidate=ID --local --expected-revision=N` | Serve a `.test` site on `127.0.0.1:8443` using the local Caddy CA. See the [tested example](../README.md#activate-local-https). |
| `keelstead site activate DOMAIN --candidate=ID --public --expected-revision=N` | Expose the application over public HTTPS for an owned hostname. See the [tested example](../README.md#activate-public-https). |
| `keelstead site rollback DOMAIN --expected-revision=N [--empty-folders]` | With two or more successful revisions and no open candidate, activate the preceding distinct release as revision N+1. Check the retained static manifest or approved upstream again. Container rollback requires matching configuration revisions. It uses the image on this server if it is still the recorded one, and needs the registry only otherwise. `--empty-folders` is for a site from files whose rollback failed at a command that creates files: that version starts with the files that were sent, without those commands. |
| `keelstead site reconcile` | Check for a [running one-off command](#one-off-application-commands) first. Resume an interrupted start or stop, restore the last committed route, drain replaced containers or remove incomplete launches. Review uncertain one-off commands before retrying. Resume an interrupted site deletion with a fresh preview and confirmation. Ready private candidates remain available. |

Public activation requires an owned hostname with correct DNS and external connectivity for [automatic HTTPS](https://caddyserver.com/docs/automatic-https). The operator controls DNS and inbound firewall rules. Public routes redirect HTTP on port 80 to the registered HTTPS hostname with status 308, preserving path and query. Verification connects locally to Caddy with the site's hostname and requires a trusted certificate, HTTP 200 and the expected revision header. Test external reachability independently.

If verification fails, the CLI restores the previous routes and keeps the candidate private for inspection. Unexpected Caddyfile edits block replacement. Resolve the discrepancy before retrying. After an interrupted switch, check for unfinished one-off commands before running `site reconcile`.

**Recovery in v0.1.6** · Run `keelstead site reconcile` after an interrupted switch. The CLI verifies the saved configuration and target and reloads Caddy. A proven restoration clears the pending route even when the application is unhealthy. Check `site status` separately and repair the application. Unexpected targets or a failed reload keep the journal open.

## Names and certificates

**New in v0.4.4.** This needs [schema 32](#inventory-schema-32). Read [what each change does](DEPLOYMENT.md#names-and-certificates) first. Every change is reviewed with `--check` and applied with the token it prints.

```bash
keelstead site domain shop.example.com --list
keelstead site domain shop.example.com --add=www.shop.example.com --redirect --check
keelstead site domain shop.example.com --add=www.shop.example.com --redirect --confirm="$TOKEN"
keelstead site certificate shop.example.com --all --key=key.pem --certificate=cert.pem --chain=chain.pem --check
```

| Command | Result |
|---|---|
| `site domain DOMAIN --list` | Names, use, certificate source, status, end and issuer. |
| `site domain DOMAIN --add=NAME,... --redirect` or `--serve` | Add up to 20 names with one reload. `--edit` changes how existing ones answer. |
| `site domain DOMAIN --remove=NAME,...` | Take names away. |
| `site domain DOMAIN --main=NAME` | Make a further name the main one. |
| `site domain DOMAIN --return` | Turn on the names and certificates of a restored site, if that failed after the cutover. |
| `site certificate DOMAIN --names=NAME,...` or `--all`, `--key=FILE --certificate=FILE [--chain=FILE]` | Import or replace a certificate. Names of the site that it lists are added, and the review shows them. |
| `site certificate DOMAIN --names=NAME,...` or `--all`, `--automatic` | Return to automatic HTTPS and delete the imported key. Visitors keep the imported certificate until the automatic one is there. |

One of the files can be `-` for standard input, so the key need not be written to a disk. **Never put the key itself in the command.** Other users could read it there, and your shell saves it.

## Routing settings

**New in v0.4.4.** Redirects, rewrites, headers, compression, the largest request and access logs are edited in the dashboard, under **Routing** on the **Domains** page. They need [schema 32](#inventory-schema-32). The terminal can look at them and go back to an earlier version, also when the dashboard cannot be reached.

| Command | Behavior |
|---|---|
| `keelstead site routing show DOMAIN` | Print the settings in use as a Caddyfile for reading. Host paths, ports and certificate files appear as names, such as `(release folder)`. It also says whether a draft waits in the dashboard. |
| `keelstead site routing history DOMAIN` | List the last 50 applied versions with what changed. |
| `keelstead site routing revert DOMAIN --version=N` | Show what going back to that version changes, and print the command with `--confirm=TOKEN`. Nothing changes yet. |

- **The preview warns** when that version lets in visitors who are kept out now, and says how. The dashboard asks for the password then. Root in a terminal needs none.
- **Site protection belongs to a version, the names do not.** A version that asks for a password is refused while nobody has one. Add a name in the dashboard under **Settings → Security**, or choose another version. To let everybody in again without the dashboard, go back to a version without **Basic authentication**.
- **A revert becomes the newest version.** Domains, certificates and the redirect code of further domains stay as they are. A draft in the dashboard stays too.
- **Caddy reloads once.** Keelstead then checks the site, its further domains and one redirect. If a check fails, the previous settings return.
- **A deployment or a rollback of a release never changes these settings.** A staging copy starts with those of production. A site restored on its own brings the settings that were in use, without the history.
- **After an interruption** run `keelstead site reconcile`. It leaves the old settings, or the new ones if they were saved.

**New sites** start with compression and with access logs for 14 days. From [schema 35](#inventory-schema-35) they also have error logs for 14 days. A site from before v0.4.4 keeps its behavior until you press **Apply**.

## Persistent uploads and memory

```bash
keelstead site uploads orders.example.com --enable
keelstead site memory orders.example.com 384
keelstead site status orders.example.com
# For a deployed site, apply the settings with a new container
keelstead site restart orders.example.com
```

Resolve any open candidate first. These policies apply to newly created PHP, Go, Node.js and Docker Image containers, including one-offs. Restarting a stopped container with `site start` reuses its existing settings. The default memory limit is 256 MiB. Set 128–65536 MiB, with a minimum of 256 MiB for PHP. Capacity checks can refuse a launch even when the configured number is valid.

Uploads are opt-in. Configure the application to write to `/uploads` and [back up the directory](BACKUP-RECOVERY.md#persistent-uploads). Keelstead retains it through retirement. The mount is shared by active and candidate containers in one environment. Use read-only readiness checks. A failed candidate's writes survive, as do uploads made after a release. Rollback changes code only.

### Data folders, start command and versions of a Docker site

**New in v0.7.1, needs inventory schema 39.** The dashboard creates a Docker site from one form. The terminal shows and changes the same choices of a site that exists:

```bash
keelstead site image chat.example.com
# The complete list of folders whose data stays. It counts from the next version on.
keelstead site image chat.example.com --keep=/app/data --keep=/app/config
# A start command replaces the one of the image, and restarts the site at once.
keelstead site image chat.example.com --start='node server.js --quiet'
keelstead site image chat.example.com --default-start
# Put a new image online with one command
keelstead site deploy chat.example.com --image=ghcr.io/example/chat@sha256:DIGEST --online --expected-revision=4
```

- **A kept folder belongs to the site, not to a version.** Every version, worker, cron job and one-off command finds it under the same path. Backups have it. It starts empty: what the image has at this path is not copied into it. A folder that you take from the list stays on the disk until you delete its data in the dashboard.
- **A path** is complete, such as `/var/lib/app`, with letters, digits, `.`, `_` and `-`. Up to eight folders are possible, and none inside another. Folders of the system are refused, among them `/`, `/usr`, `/tmp`, `/root`, `/uploads`, `/etc` itself and `/etc/ssl`. Another folder below `/etc`, such as `/etc/gitea`, is possible.
- **An image that declares a data folder starts only if this folder is on the list.** Otherwise the deployment ends with `volume_missing` and the path, because Docker would keep the data in a place that no backup has.
- **With a kept folder the version online stops before the new one starts.** So only one version uses the data at a time. If the new one fails in any way, the old one starts again and is checked. Nothing can wait beside the version online, so `site deploy --private` answers `stops_first`. Use `--online`.
- **`--overlap=yes`** allows two versions at once, without an interruption. Do this only if two versions of the application can use the same data at once. Otherwise the data can be damaged.
- **The first start** may take up to five minutes, for example to create tables. Keelstead gives up at once if the container stops.

- **The health page is asked as a visitor over HTTPS** (`X-Forwarded-Proto: https`), because an application that knows its address sends everybody else on.
- **`HOME` is the working folder of the image,** if that is a kept folder and neither the image nor you set another one. Docker itself would use `/`, where nothing can be written.
- **A new Docker site makes its own tables.** Its login `NAME_app` acts as the owner of the database, because a finished image has no separate migration. For every other site type, and for Docker sites from before, only a migration does.

Docker sites from before keep their behaviour until you save one of these choices.

### Port, health path and grace period

**New in v0.4.3.** This needs [schema 31](#inventory-schema-31). From v0.4.8 you can also correct a wrong port or health path before the first version is online, without `--restart`, and then continue the setup.

```bash
# Save for the next restart or deployment
keelstead site runtime orders.example.com --memory=512 --grace=30
# Save and restart now, in one step
keelstead site runtime orders.example.com --port=3000 --health=/up --restart
```

| Option | Value |
|---|---|
| `--port` | Where the application listens in its container, 1 to 65535 without 10000 to 19999 |
| `--health` | The path that answers HTTP 200 |
| `--memory` | 128 to 65536 MiB, at least 256 for PHP |
| `--grace` | 1 to 60 seconds to finish requests when a container is replaced or stopped. The default is 15. |

- **A new port or health path of a running site needs `--restart`.** Keelstead starts a private copy with the new values and checks it. Only a copy that answers goes online. If it does not, the old one stays online and nothing is saved.
- **A restart also applies what was saved earlier**, such as memory, grace period and variables.
- **Every version keeps its own port and health path.** A rollback brings them back with the version, but keeps the memory and grace period the site has now. A promotion takes port and health path from staging.
- **A redirect or rewrite must not cover the health path.** If a [rule of the site](#routing-settings) covers the new path, or the one that a rollback brings back, the change is refused with `rule_health`. Change the rule first.
- **Workers and the scheduler use the same memory limit.** A larger one is refused before the switch if they would not fit.
- **A reverse proxy has only a health path here.** For its other choices see [destinations](#destinations-of-a-reverse-proxy). A static site has none of these settings, because Keelstead serves its files itself.

### PHP settings

**New in v0.4.6.** These need [schema 34](#inventory-schema-34) and a site from files on one of Keelstead's PHP images. A site from its own image sets them in that image. They are changed in the dashboard, under [**Settings → Runtime**](DEPLOYMENT.md#php-settings), and there is no command for them.

| Setting | Allowed | Without saved settings |
|---|---|---|
| PHP threads | 1 to 32 | 2 |
| Memory for each script | 32 to 2048 MiB | 64 MiB |
| Max execution time, max input time | 1 to 900 s | 30 s, 60 s |
| Max input vars | 100 to 100,000 | 1,000 |
| Upload limit | 1 to 1024 MiB | 2 MiB |
| POST limit | 2 to 2048 MiB, more than the upload limit | 8 MiB |
| Page optimization (OPcache) | On, off | On |

[A fixed list of directives](milestones/v0.4.6-plan.md#directives) can be added. Every other name or value is refused.

- **Saving restarts the site at once.** The new version has the same files. Its folders per version are made again by the commands that create files. The migration and the deploy commands do not run. If the new version does not answer its check, the old one stays online with its settings.
- **The settings belong to the version.** New files and another PHP version take them over. A rollback brings the old ones back, and a promotion brings those of staging. Both reviews show them.
- **Commands, workers and cron jobs get the same settings.** On the command line PHP itself has no time limits and no output buffer.
- **They win over the project.** A `php.ini`, `.user.ini` or `.htaccess` in the project cannot change a setting from the table or a directive you added. The code can, with `ini_set`, so the memory limit of the site stays the real guard.
- **Uploads wait on the disk,** in a folder of that version that is empty when it starts. After a crash or a reboot Docker starts the container by itself. What the uploads left then goes within about two hours. Keelstead refuses a higher limit if the disk has no room for one largest request in each thread. The reviews of a rollback and a promotion check that too, if the other version needs more room than the one online.
- **The memory estimate is a warning:** 48 MiB for the server, the memory of OPcache, the threads times the memory for each script, and 32 MiB for `/tmp`.

### Interrupted upload allocation

A failed first directory creation leaves uploads disabled. Correct the
storage problem and retry. If a job needs review, pause dispatch with
`keelstead agent pause` and stop other writers before inspecting anything. Use the request journal
and its linked `site.uploads.intent` job to identify the application
and environment UUIDs. Match both to the current inventory. A hostname
alone is insufficient, especially after retirement or reuse.

If the agent stopped between creating the directory and assigning its
owner, the expected leaf is
`/srv/keelstead/sites/<application UUID>/<environment UUID>/uploads`.
Keep all data in place. Have a host administrator check the following
while the site has no running processes using that directory.

1. Confirm the intent belongs to this job and uploads are still disabled.
   Verify the protected sites root and both UUID directories are owned by
   root with mode `0700`. Inspect components without following symlinks.
   Stop on any unexpected identity, mount, bind mount or path change.
2. If the leaf is missing, retry allocation after reviewing the job.
   If already owned by UID 65532 with mode `0700`, leave it alone.
   For a newly created **empty** root-owned directory with mode `0700`,
   open each component relative to its parent with `O_DIRECTORY` and
   `O_NOFOLLOW`. Check the open leaf with `fstat`, verify emptiness on
   that descriptor and use `fchown(fd, 65532, -1)` on that descriptor only.
   Recheck the inode, owner and permissions. Never apply recursive changes
   or remove a directory. Stop if there is any doubt about its contents
   or origin.
3. With the checks complete, acknowledge the reviewed job with
   `keelstead job ack ID` while dispatch is paused. Retry the existing
   `keelstead site uploads DOMAIN --enable` command for the verified
   environment if needed. Confirm the saved flag and directory, then
   restore the previous dispatch state. A restart or deploy applies the
   mount to a new web container.

## Operate a site

These commands work with all three container types. Status and list observe the active container, or a ready private candidate before the first activation. `unknown` means Docker inspection failed. `missing` means Docker could not find the recorded ID. Readiness is one direct HTTP check on the verified loopback binding. It does not check public DNS or TLS.

| Command | Behavior |
|---|---|
| `keelstead site logs DOMAIN [--tail=100] [--follow]` | Show the latest candidate failure if recorded, then the selected container's stdout and stderr. Tail accepts 0–10000 lines. Ctrl+C ends follow mode. Run again after replacement to follow the new instance. |
| `keelstead site stop DOMAIN` | Disable forwarding, verify HTTPS 503, then stop the active container. It gets its [grace period](#port-health-path-and-grace-period), 15 seconds unless you changed it and restarted. The container, revision and release remain recorded. From v0.5.2 also for a static site, with inventory 37: visitors get 503, and its files stay. |
| `keelstead site start DOMAIN [--empty-folders]` | Start the same container, check its binding and readiness, restore forwarding and verify HTTPS. If a restore of the server could not make the version of a site from files ready, this makes it ready first: it runs the commands that create files again and creates the container. `--empty-folders` skips those commands if one of them failed the last time. |
| `keelstead site restart DOMAIN` | Containers only. Launch a fresh instance at the active digest. Keep the original serving through readiness, switch and verify, then retire it. This advances the revision. It uses the image on this server if it is still the recorded one, and needs the registry only otherwise. |

Start, stop and restart accept `--expected-revision=N` with a positive revision. Omit it to target the current deployment under the writer lock. Repeating a successful start or stop is safe. Start a stopped site before activation, restart or rollback. Resolve open candidates before restarting. After an interruption run `keelstead site reconcile` and check status again.

Log filtering masks common sensitive fields and oversized lines. Treat application output as sensitive even after filtering. Historical container logs and Caddy logs are outside this command. The page **Logs** of a site has them from v0.4.7, with search and export. All lines of Caddy, for every site, are in `journalctl -u caddy`.

## Database commands

Host setup installs PostgreSQL 16. MySQL 8.0 is [added when you want it](#mysql). Use `--database=postgresql` or `--database=mysql` at registration to create a database, or add one later. If provisioning stops after registration, repeat the same `site create` command. A database name starts with a lowercase letter and accepts up to 31 lowercase letters, digits and underscores in total.

**New in v0.4.2.** On [schema 30](#inventory-schema-30), a container site can have 10 databases, and each new one gets the name you choose.

- **Names belong to the whole server.** Two sites cannot use the same name for a database, or for a login. Names that PostgreSQL or MySQL use themselves, and names starting with `ks_` or `pg_`, are refused.
- **Two logins come with each database.** `analytics_owner` owns the tables and runs migrations. `analytics_app` is for the application. Choose another owner with `--owner=NAME`.
- **`site create --database=postgresql`** takes the name from the address, such as `store` for `store.example.com`. If that is taken, it uses `store_2`.
- **A database you already have keeps its generated `ks_…` names.** So does the database of a staging copy.

Before schema 30, a site has one database, `--database=postgresql` calls it `app`, and its real names are generated.

| Command | Behavior |
|---|---|
| `keelstead database install mysql [--dry-run]` | Add MySQL 8.0 to this server, once. |
| `keelstead database create SITE NAME [--owner=NAME] [--engine=postgresql\|mysql]` | Create an isolated database with its own two logins, on PostgreSQL unless you say otherwise. Store connection settings securely. Repeat the same command to finish one that was interrupted. |
| `keelstead database list` | List managed databases for current sites. |
| `keelstead database status SITE NAME` | Check availability and both roles' access. |
| `keelstead database users SITE NAME` | List every login of a database with its permission. |
| `keelstead database user-add SITE NAME USER --permission=read\|write\|migration` | Add a login and print its password once. |
| `keelstead database user-password SITE NAME USER` | Give an added user or the owner a new password and print it once. |
| `keelstead database app-password SITE NAME` | Give the application a new password and restart the site with it. |
| `keelstead database user-remove SITE NAME USER` | End a user's access and connections. |
| `keelstead database remove SITE NAME` | Delete a further database for good, after a verified backup and with its name typed. |

**Database users, new in v0.4.2.** Give a colleague or a tool its own login instead of the application's. This needs [schema 30](#inventory-schema-30), except for changing the owner's password.

- **Three permissions.** `read` sees all data. `write` also changes rows. `migration` acts as the owner, so it can change tables, and what it makes belongs to the owner.
- **`read` and `write` have one limit.** They cover what the user does itself. A function that your application made with `SECURITY DEFINER` runs with the rights of the owner, and PostgreSQL lets everybody call a new function. A `read` user who calls such a function can therefore change data. Most applications have none. If yours does, run `REVOKE EXECUTE ON FUNCTION NAME FROM PUBLIC` for it, and `GRANT EXECUTE` to the application's login if the application calls it.
- **A password is shown once.** Keelstead does not keep an added user's password. If you lose it, make a new one. A new password ends the connections that used the old one.
- **A user belongs to one database** and cannot open another. A database can have 20 of them, with 5 connections each.
- **The application's password is never shown.** `app-password` changes it without a break: a second login serves the site while the password changes. The site restarts twice, like an ordinary restart, so it must be running. If a restart fails, the site stays on the copy that was serving. Repeat the command to continue.
- **Removing a user keeps the data.** Anything the user made goes to the owner. Removing a `migration` user also sets the owner's password again, because that user could have changed it.
- **A user that shows `incomplete`** was interrupted. Repeat the same command, or remove the user. The site and its backups are not affected.

**Remove a database, new in v0.4.2.** This works in the terminal only, because it cannot be undone.

1. Run `keelstead database remove SITE NAME`. It shows the size, the users that lose access and the variables the site loses.
2. Type the name of the database. Keelstead first closes the database, so nothing can be written after the backup. It then makes and checks a backup of the site and deletes the database. If the backup fails, the database opens again and nothing is removed.
3. Restart the site, so that it stops using the old variables. Until then, the running version still has them and cannot connect.

The main database of a site stays as long as its site. Other changes on the server wait during the backup. If a removal stops halfway, the database stays closed. Repeat the same command. It uses the backup it already made, or makes a new one if somebody was let in again. Until it finishes, the site cannot be retired, its variables cannot change, and neither the site nor the whole server can be backed up. To get the data back, [restore the backup next to the site](BACKUP-RECOVERY.md#restore-a-site-without-overwriting-production).

### MySQL

**New in v0.4.2.** A server has no MySQL until you add it, so it spends no memory on it. This needs [schema 30](#inventory-schema-30) for the databases.

```bash
keelstead database install mysql --dry-run
keelstead database install mysql
```

- **It installs MySQL 8.0 from Ubuntu** and asks before it changes anything. No site restarts. It uses about 160 MB of memory while idle, and more when sites use it.
- **No network port.** Only this server can reach MySQL, through `/var/run/mysqld/mysqld.sock`. A site gets that file only when it has a MySQL database.
- **It can be repeated.** If it stops halfway, run it again. If it was cut off while MySQL created its first files, the next run moves them to `/var/lib/mysql-incomplete-TIME` and starts again. It deletes nothing, so look into that folder and delete it yourself. The files stay in place when MySQL has worked before, or when there could be a database. If a process still uses them, the command names it.
- **It never takes over another MySQL or MariaDB,** not even the data or settings of a removed one. It looks again right before it installs the packages, also when an earlier run stopped before that.
- **It keeps no binary log.** A backup holds the state at its time, and nothing between two backups. That is the same as for PostgreSQL.

What is different from PostgreSQL:

- **The image needs `pdo_mysql`.** Unless the image confirms it, a database is refused before anything is made.
- **The application gets `DB_SOCKET`** beside the other names, and `DB_HOST` is `localhost`. The usual Laravel configuration needs no change. No `PG*` names are supplied.
- **MySQL cannot undo a table change that fails halfway.** A failed migration can leave some tables changed. Take a backup first. **Deploy update** makes and checks one, and names it when a migration fails.
- **MyISAM, ARCHIVE and CSV tables are refused.** They cannot be copied reliably while the site runs. Use InnoDB, which is the default.
- **A staging copy has a database of its own, with another name.** MySQL keeps the name of the original inside procedures, triggers and views that mention it, such as `shop.orders`. Keelstead changes it in the copy. Nothing is copied when it cannot do that safely:
  - the name could also mean a table or a column there;
  - the name, whole or in parts such as `CONCAT('sh','op')`, is in a text that is run with `PREPARE` or compared with `information_schema`;
  - such a text gets the name of a database or table from a variable, as in `CONCAT('SELECT * FROM ', db, '.orders')`.

  This also counts when one procedure puts the text together and another one runs or compares it.

  `keelstead site seed` then says which procedure, trigger or view it is. Leave out the name of the database there, or put `DATABASE()` in its place. Keelstead cannot see a name that your application or a row supplies as a whole, such as `shop.orders`, or one that a function such as `REVERSE` makes from another text.
- **A removed `migration` user can stay as a locked login.** MySQL runs a view, trigger or routine with the rights of the user that made it. If one is left, the login stays for it, and nobody can sign in with it. Until the database is removed, its name can only be used again for a `migration` user of the same database.

### Import and export

Keelstead does not import or export databases. Use your own database tool through **Connect**.

### Connection settings

Deployment or rolling restart applies the database settings. With PostgreSQL, the app receives `PGHOST=/var/run/postgresql`, `PGPORT`, `PGDATABASE`, `PGUSER` and `PGPASSWORD`. Configure the application to use these variables. Keelstead also reserves `PGSERVICE` and `PGSERVICEFILE`. Remove conflicting settings before provisioning.

**New in v0.4.1.** On [schema 29](#inventory-schema-29), a site created from **Add site** also receives `DATABASE_URL`, `DB_URL`, `DB_CONNECTION`, `DB_HOST`, `DB_PORT`, `DB_DATABASE`, `DB_USERNAME` and `DB_PASSWORD`. If you set any of these yourself, Keelstead supplies none of them. You can now set `DATABASE_URL` yourself on every site.

**Further databases.** A database after the first gives the same eight variables, and `DB_SOCKET` for MySQL, with its own name in front, on every type of container site: `ANALYTICS_DATABASE_URL`, `ANALYTICS_DB_HOST` and so on. If you set any of them yourself, Keelstead supplies none of them for that database, and the site can still reach its server. The first database stays the main one, and **Run database migrations** works on that one only. A restart applies a new database's variables.

## Saved commands

**New in v0.4.4.** A site can save one migration and up to ten commands that run with each new version. [Saved commands](DEPLOYMENT.md#saved-commands) explains when they run. They need [schema 32](#inventory-schema-32).

```bash
keelstead site commands show orders.example.com
keelstead site commands set orders.example.com --migration='php artisan migrate --force' --limit=20 --command='php artisan cache:clear'
```

| Command | Behavior |
|---|---|
| `keelstead site commands show DOMAIN` | Print the saved commands as the words that run. |
| `keelstead site commands set DOMAIN [--migration=LINE] [--command=LINE]...` | Show the new set and print a token. Nothing is saved yet. |
| `keelstead site commands set DOMAIN ... --confirm=TOKEN` | Save exactly the set of that preview. Nothing runs. |
| `keelstead site commands set DOMAIN --none` | Run no commands from now on. |
| `keelstead site commands set DOMAIN ... --file-command=LINE` | For a site from files: a command that creates files, such as `php artisan package:discover`. Without this option the saved ones stay. `--no-file-commands` removes them. |

- **`set` replaces the whole set.** A line that you leave out is gone. The order of `--command` is the order in which they run.
- **`--limit=MINUTES` belongs to the line before it.** Without it a migration may take 15 minutes and a command 5.
- **Only deployments from the dashboard, setups and promotions run them.** `site activate`, `site deploy` and CI do not. Commands that create files are different: [every start of a version from files](#php-files) runs them.
- **After a restore** the commands wait until you save them again.

## PHP files

**New in v0.4.5.** It needs inventory schema 33 and the [archive helper](INSTALLATION.md#optional-management-probe). These commands get files ready for a site. Only `site activate` puts them online.

```bash
# The newest commit of the saved repository and branch
keelstead site files prepare orders.example.com
# One commit, or a ZIP that is on this server
keelstead site files prepare orders.example.com --commit=FULL_COMMIT_ID
keelstead site files prepare orders.example.com --zip=/root/orders.zip --php=8.5 --keep=storage --writable=bootstrap/cache
# The files that are online, for another PHP version
keelstead site files prepare orders.example.com --online --php=8.6
keelstead site files list orders.example.com
# Start what a check found, look at it, and put it online
keelstead site deploy orders.example.com --prepared=ID --private --expected-revision=3
keelstead site activate orders.example.com --candidate=CANDIDATE_ID --public --expected-revision=3
```

Neither `site deploy --prepared` nor `site activate` makes a backup or runs a migration or a data command. Both say so before they start. Commands that create files run when the version starts, so with `site deploy --prepared`.

| Command | What it does |
|---|---|
| `keelstead site files prepare DOMAIN` | Get the files, unpack and check them, install packages and print what was found. Press Ctrl-C to stop. |
| `keelstead site files list DOMAIN` | Print the source of the site and its checks. |
| `keelstead site files show DOMAIN ID` | Print one check with its notices, or why it failed. |
| `keelstead site deploy DOMAIN --prepared=ID --private` | Start the files of a finished check privately, with the variables and folders of the site. The first version needs `--root` and gets the folders that `prepare` was given. **It makes no backup and runs no migration or data command. Commands that create files do run**, because the version needs their files. |

- `--keep` names a folder that stays the same for all versions, `--writable` one that starts fresh with each version. Both make the folder if the project does not have it. Without them the saved list of the site counts, and that of its staging copy too.
- `keelstead php list` shows the PHP versions of this release and the sites on them. `keelstead php install 8.6` downloads an image ahead of time. A deployment downloads a missing one too. `keelstead node list` and `keelstead node install 26` do the same for Node.js, and `keelstead python list` and `keelstead python install 3.14` for Python.
- **For a Node.js site,** `--zip` takes a [finished build](DEPLOYMENT.md#a-nodejs-site-from-a-finished-build). `--node=26` chooses the version and `--start="node dist/main.js"` the start command. Without them it takes what the check suggests for a new site, and what is online for an existing one.
- **For a Python site,** `--zip` or GitHub brings the [project](DEPLOYMENT.md#python-http-service). `--python=3.14` chooses the version, `--groups=web,postgres` the extras and groups of packages, and `--start="gunicorn mysite.wsgi"` the start command.
- **For a Go site,** `--zip` takes a [finished program](DEPLOYMENT.md#a-go-site-from-a-finished-program) and `--start="./api"` the start command.
- `--online` uses the files of the version that is online again. It asks GitHub for nothing. It adds a folder that the site needs since then. If Composer made `vendor`, it installs the packages again for the chosen PHP version. Without `--php` it takes the newest image of the present version.
- For a Laravel project the check adds the link `public/storage`, unless the project has something there. `php artisan storage:link` cannot do it, because the code is read-only. The link is part of the checked files.
- A check ends after 24 hours. A site keeps its two newest finished ones.
- **In Add site, Check files warns** if the folder to serve has no `index.php`, spelled exactly so. It only warns. The terminal does not say it, because `site files prepare` does not know the folder.
- **If the first deployment of a site from files stops,** the page lists what to check. You can change variables, saved commands and writable folders on the site and choose **Continue**. Before a version is online the dashboard takes no other files and no other folders for the project. For those, retire the site and create it again. The terminal needs no new site: check the corrected files with `site files prepare`, start them with `site deploy DOMAIN --prepared=ID --root=PUBLIC_FOLDER --private --expected-revision=0`, and choose **Continue** on the site.
- The same commit with the same PHP image is not prepared twice.
- One check at a time can run for a site, and two on the server. A deployment of any site can go on meanwhile.
- The terminal can use a saved GitHub token or Composer secret also while two-factor login is off, as CI can. From v0.4.7 the dashboard can too.

## Cron jobs

**New in v0.4.4.** [Cron jobs](DEPLOYMENT.md#cron-jobs-and-own-workers) are created and changed in the dashboard. They need [schema 32](#inventory-schema-32). `JOB` is the name of a job, in quotes if it has spaces.

| Command | Behavior |
|---|---|
| `keelstead site cron list DOMAIN` | Print each job with its command, next run and last result. |
| `keelstead site cron run DOMAIN JOB` | Start it now, wait for it, and print its output. The exit code is that of the job, or 1 if it was skipped or stopped. |
| `keelstead site cron pause DOMAIN JOB` | Turn it off. A run that has started goes on. |
| `keelstead site cron resume DOMAIN JOB` | Turn it on again. |

**Ctrl+C does not stop a job** that `run` started. The agent records how it ends. Stop it in the dashboard.

## Site creation and deployment

For PHP, Go, Node.js and Docker Image, register the domain, authorize a repository, deploy privately and then activate the specific candidate. See the [examples](DEPLOYMENT.md#common-container-behavior). Static sites and proxies use [their own deployment inputs](#static-and-proxy-candidates) with the same activation command.

| Type | Creation options | Deployment input |
|---|---|---|
| `php` | Explicit `--port` and `--health` for FrankenPHP, optional `--database=postgresql` | `--image` with a verified PHP image reference |
| `node` | [Schema 26](#inventory-schema-26), explicit `--port` and `--health`, optional `--database=postgresql` | `--image` with Node.js 24 or 26 and a pinned digest |
| `go` | Explicit `--port` and `--health`, optional `--database=postgresql` | `--image` with the compiled Go service |
| `python` | [Schema 38](#inventory-schema-38), explicit `--port` and `--health`, optional `--database=postgresql` | [Files](DEPLOYMENT.md#python-http-service) from GitHub, a ZIP or CI, or `--image` with a pinned digest |
| `docker` | Explicit `--port` and `--health`, optional `--database=postgresql` | `--image` with a prebuilt HTTP service |
| `static` | Optional `--spa` for client-side routing | `--dir` pointing to the built files on the server |
| `proxy` | Optional `--health` path for an approved upstream | `--upstream` with the destination URL |

All container types require an image pinned by digest. The port is the container's internal HTTP port. Keelstead allocates a private host binding. The health path must be a read-only endpoint served by the application. Check for HTTP 200 within a bounded startup window before switching traffic. Reject invalid options before provisioning resources.

## Environment settings and secrets

```bash
keelstead site env set orders.example.com APP_ENV=production
keelstead site env set orders.example.com APP_KEY --secret
keelstead site env import orders.example.com --stdin < ./production.env
keelstead site env list orders.example.com
keelstead site env unset orders.example.com LEGACY_FLAG
```

Use `KEY=value` for non-sensitive settings only. The `--secret` form reads from a hidden prompt. Import reads a `.env` file from protected input the way PHP applications read it: quotes, comments after a value, `export` and references such as `${APP_NAME}` to a name above. It saves every value as a secret, all in one step. Input is never run as shell code. Listing masks stored values and shows the revision and pending status. Non-secret, platform-managed staging controls are printed separately.

If a line cannot be saved, such as a value with a line break or one that references make too long, import prints its line number and saves nothing. It also points out a name that is set twice, a value that ends at a `#`, a reference to a missing name, and values such as `localhost`, which inside a site mean its own container. It never prints a value.

Add `--literal` to take everything after the `=` of each line as it is, as earlier versions did. Values must be single-line UTF-8 without NUL. The environment is limited to 512 variables and 128 KiB. One import in the dashboard takes about 90 KB. Resolve an open candidate before changing settings. Each change stays pending until a healthy deployment or restart. A failed check keeps the active revision intact.

Rollback starts the previous release with the variables the site is running with. A change saved for later stays saved. Review schema compatibility first: code rollback leaves database changes in place.

## One-off application commands

```bash
keelstead site run orders.example.com -- php artisan about
keelstead site run orders.example.com --image="$ORDERS_IMAGE" --migration --migration-id=orders-001 --backup-confirmed -- php artisan migrate --force
keelstead site migrations orders.example.com
```

By default the command uses the active digest and configuration. An explicit digest from the approved repository uses the latest settings, which allows an initial migration before the first healthy deployment. If a kept release or open candidate of a Go, Node.js or Docker site has a [folder](#release-folders), add `--root=FOLDER` or `--default-root` to `--image` so the command starts in the intended place. Both modes pull the image. Supply the executable and arguments after `--`. Keelstead uses a separate container with networking disabled, a 15-minute limit and the managed database socket when applicable. It filters output after completion and returns the command exit status. Keep secrets out of arguments and output.

From v0.4.4 the limit counts from the start of the command, and Keelstead ends the command when it is over: a stop signal, 10 seconds, then the end. The status is the command's own, usually 143 or 137. A command that answers the signal with 0 is reported as 124, because it did not finish. A program that the image does not contain is not started, and the status is 127. Commands run behind Docker's small init process, so the stop signal reaches programs that do not handle it.

For schema changes take and verify a backup first. Supply `--migration`, a stable `--migration-id` and `--backup-confirmed` to use the managed migration role. The operator confirms the backup. The migration command does not create or validate it. Use 1–96 ASCII letters, digits, dots, underscores or hyphens, starting with a letter or digit. Use a non-sensitive ID for each logical change.

A repeat of a successful request with the same environment, database, ID, pinned image, settings revision and arguments returns success without running the command again. Changing the inputs under a reserved ID fails. History shows the image, job, database, settings revision, times and result. The journal uses a keyed command fingerprint and omits raw arguments. Keep secrets out of application output and process arguments.

**After interruption** · The one-off can outlive the CLI. Reconcile reports a live job and leaves it running until its limit is over, then ends it. Run `site reconcile` again after it exits. Reconcile also ends and removes a command container that no open record knows. A known exit is saved before cleanup. A missing result stays uncertain. Compare `site migrations DOMAIN` with the application database. Legacy, unsuccessful or uncertain history requires `--history-reviewed` for a new migration after manual review. This flag never permits replay under a reserved ID. On older v0.1.5 hosts, let one-offs finish before reconciliation because the old CLI can remove a running job.

### Reconcile migration history

Compare the active stage with its bound production environment. This is a read-only comparison under the writer lock. Keelstead checks its job journal. Only the application operator can interpret an application-specific migration table.

```bash
keelstead site migrations stage.example.test --compare=orders.example.com
keelstead site migrations orders.example.com
```

Keelstead lists completed matches, production-only changes to retain and pending changes in staging execution order. Matching IDs require the same image and command fingerprint. Settings revisions belong to separate environments. Each pending migration must have run against the active staging digest and configuration. Conflicting IDs, reordered changes and unresolved outcomes block promotion. Review production-only changes for compatibility.

If a command was interrupted, first run `keelstead site reconcile` after it exits. For a failed or uncertain result, inspect the actual database and application ledger, including any partial writes. Resolve partial changes separately. Only then record the verified outcome against the original job UUID.

```bash
keelstead site migrations orders.example.com --review="$JOB" --outcome=applied --history-reviewed
```

Use `not-applied` only when the change is absent. A reviewed attempt keeps its original exit status and permanently reserves its ID. A new attempt needs a fresh ID and staging test. Use `historical` only for a legacy job after reconciling its effects manually. Legacy records lack enough information to match a staged command. Never submit an already-applied legacy change under a new ID. Reviews are recorded separately and cannot be reversed by repeating the command. The one-off `--history-reviewed` flag alone does not resolve a job for promotion.

## Delete a site

`keelstead site delete SITE` previews the affected resources. Review the site ID and run the printed `keelstead site delete SITE --confirm=TOKEN` command to proceed. If the target changes or retirement is interrupted, preview again and confirm the current target. Reusing a domain creates a fresh identity without inherited settings or database access.

| Resource | Default result |
|---|---|
| Local or public route, containers and bridges | Remove or stop after confirmation |
| Managed database, uploads, kept folders and the files of the online version | Retain under the original site ID with application access disabled |
| Files of earlier versions, and files that were checked but never deployed | Remove with the next clean-up, unless something else still uses them |
| SFTP accounts, from v0.4.7 | Turn off at once and end their connections. Their system users go when the site is deleted for good |
| Trash of the page **Files**, from v0.4.7 | Retain until the site is deleted for good. No backup has it |
| Backups and retained releases | Preserve under existing retention rules |
| Deployment history and audit events | Archive |
| Application secrets | Retain encrypted and inactive |
| Static manifests and release directories | Retain under the archived ID, except [old files](DEPLOYMENT.md#static-website) whose removal is already recorded |
| External proxy destination | Leave untouched |

## Inspect retired environments

**v0.3.7-dev.3 · local root CLI only.** List archived identities, then copy the exact lowercase environment UUID from the first column. Check both IDs if the original domain is in use again.

```bash
keelstead site retired
keelstead site purge "$ENVIRONMENT_UUID" --check
```

A bare `keelstead site purge UUID` produces the same read-only preview. A plain preview accepts only one exact UUID and never issues a confirmation. It prints referenced inventory rows, deployments, release IDs, managed paths, logical sizes, database and role identities, retained history, local receipts and blockers. An exit status of 0 means the inspection completed without detected blockers. Status 1 means blocked or unavailable, and 2 means invalid arguments. No result authorizes removal.

Use inventory 18 or later and queue layout 6 or 7 (v0.3.9 needs 5, v0.3.7 and v0.3.8 need 4) for the preview. A missing queue, unsafe path, unknown dependency or unavailable service prevents a complete result. Settle other activity and investigate any reported conflict separately. Listing reads only the inventory and also works on older inventories. The figures estimate logical data size. They exclude unknown resources, SQLite page reuse, images and retained copies. Receipts cannot prove that an archive contains the target. See the [recovery design](milestones/v0.3.7-recovery.md).

The [preview](milestones/v0.3.7.md#step-d--read-only-preview) leaves the site retired. Only retired **leaf environments** can qualify for [permanent removal](BACKUP-RECOVERY.md#planned-retired-data-removal). No other environment, including another retired one, may depend on the target's history or share its release ID.

At the [last test VPS count](milestones/v0.3.7.md#vps-lineage-count), 17 of 54 retired environments passed the dependency check. Ownership, activity and backup checks can narrow that list further. **Removal will not reclaim Docker image space.** Existing backups also keep their own retention schedules.

## Inventory 27 and the retirement audit

**Development build, disposable lab only.** The read-only preview works on schema 26. Leave existing hosts there until the separate upgrade review. Inventory 27 adds historical evidence, a journal and completion records for retired environments.

Start from a settled schema 26 inventory. Stop producers and timers, let jobs settle, resolve holds, then pause agent dispatch. Take a fresh full host backup, verify its ciphertext locally and its decrypted contents off-host, and save a matched rollback set using the [recovery procedure](milestones/v0.3.7-recovery.md#e1-migration-and-downgrade). Set `ID` to the full archive UUID.

```bash
keelstead inventory upgrade --to=27 --backup="$ID"
keelstead audit export --purge
```

Read the host, backup ID and date at the terminal before confirming. No unattended approval exists. The CLI rejects a backup from another host, a site backup, a changed inventory, future completion times and backups older than 24 hours. A repeat on a validated 27 requires no prompt. The inventory upgrade leaves the queue version unchanged. If a queue exists it must be idle and paused. A CLI-only installation with no queue does not create one.

The export writes structured inventory events as JSON lines to standard output. Protect them as operator evidence. The existing `audit export` continues to read the management audit. Verify the new inventory, job history, unchanged routes and a new full backup before resuming only the producers that were previously active. **v0.3.6 cannot open schema 27.** Prefer forward repair. A downgrade requires offline restoration of the approved matching pre-upgrade set.

## Inventory schema 28

**New in v0.3.14.** See the [upgrade guide](UPGRADE-v0.3.14.md) for the whole procedure. Installing v0.3.14 changes no data. A server on schema 27 keeps every earlier feature and can still return to v0.3.13. Schema 28 adds [release folders](#release-folders) and [files before a proxied application](DEPLOYMENT.md#files-before-the-application).

**This upgrade is one-way. v0.3.13 cannot open schema 28.** Returning needs an offline restore of the set taken before the upgrade, which loses all later work.

1. Finish the [schema 27 upgrade](#inventory-27-and-the-retirement-audit) first. The command refuses to skip a step.
2. Let running work finish, resolve holds and pause agent dispatch. An existing queue must be idle and paused.
3. Take a full host backup, [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive) and save the matching programs, inventory, queue and settings. Take it with v0.3.14. The upgrade refuses a v0.3.13 backup that covers retired sites. The backup must be less than 24 hours old, and nothing may change the inventory after it.
4. Run the upgrade with the UUID of that backup. Read the server, backup and date at the terminal, then type `yes`.

```bash
keelstead inventory upgrade --to=28 --backup="$ID"
keelstead doctor
```

Check your sites, take a new full backup and resume dispatch. Existing releases keep their current behavior and show **Set by the image** or **Whole bundle**. An interrupted upgrade leaves 27 or 28 complete. Repeat the command to see which.

## Inventory schema 29

**New in v0.4.1.** Installing v0.4.1 changes no data. A server on schema 28 keeps every earlier feature and can still [return to v0.3.14](UPGRADE-v0.4.1.md#return-to-v0314). Schema 29 adds sites set up from one form, private sites, release labels and updates that run database migrations.

**This upgrade is one-way. v0.3.14 cannot open schema 29.** Returning needs an offline restore of the set taken before the upgrade, which loses all later work.

1. Finish the [schema 28 upgrade](#inventory-schema-28) first. The command refuses to skip a step.
2. Let running work finish, settle private releases, resolve holds and pause agent dispatch. An existing queue must be idle and paused.
3. Take a full host backup with v0.4.1, [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive) and save the matching programs, inventory, queue and settings. The backup must be less than 24 hours old, and nothing may change the inventory after it.
4. Run the upgrade with the UUID of that backup. Read the server, backup and date at the terminal, then type `yes`.

```bash
keelstead inventory upgrade --to=29 --backup="$ID"
keelstead doctor
```

Check your sites and take a new full backup. Resume dispatch if it was running before. The upgrade changes no site, release, address or variable. An interrupted upgrade leaves 28 or 29 complete. Repeat the command to see which.

**While a site's setup still has a migration to run,** `site activate`, the dashboard and CI cannot put a release online. Choose **Continue** on the site. It runs the migrations first. To give up instead, retire the site and create it again.

## Inventory schema 30

**New in v0.4.2.** Installing v0.4.2 changes no data. A server on schema 29 keeps every earlier feature and can still [return to v0.4.1](UPGRADE-v0.4.2.md#return-to-v041). Schema 30 adds several databases for one site and names you choose.

**This upgrade is one-way. v0.4.1 cannot open schema 30.** Returning needs an offline restore of the set taken before the upgrade, which loses all later work.

1. Finish the [schema 29 upgrade](#inventory-schema-29) first. The command refuses to skip a step.
2. Let running work finish, settle private releases, resolve holds and pause agent dispatch. An existing queue must be idle and paused.
3. Take a full host backup with v0.4.2, [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive) and save the matching programs, inventory, queue and settings. The backup must be less than 24 hours old, and nothing may change the inventory after it.
4. Run the upgrade with the UUID of that backup. Read the server, backup and date at the terminal, then type `yes`.

```bash
keelstead inventory upgrade --to=30 --backup="$ID"
keelstead doctor
```

Check your sites and take a new full backup. Resume dispatch if it was running before. The upgrade restarts no site and changes no database name or password. An interrupted upgrade leaves 29 or 30 complete. Repeat the command to see which.

## Inventory schema 31

**New in v0.4.3.** Installing v0.4.3 changes no data. A server on schema 30 keeps every feature of v0.4.2 and can still [return to v0.4.2](UPGRADE-v0.4.3.md#return-to-v042). Schema 31 adds [two-factor login](SECURITY.md#two-factor-login), credentials for private images, and a port, health path and grace period you can change. Until then the dashboard shows this command instead.

**This upgrade is one-way. v0.4.2 cannot open schema 31.** Returning needs an offline restore of the set taken before the upgrade, which loses all later work.

1. Finish the [schema 30 upgrade](#inventory-schema-30) first. The command refuses to skip a step.
2. Let running work finish, settle private releases, resolve holds and pause agent dispatch. An existing queue must be idle and paused.
3. Take a full host backup with v0.4.3, [verify it off the server](BACKUP-RECOVERY.md#check-a-downloaded-archive) and save the matching programs, inventory, queue and settings. The backup must be less than 24 hours old, and nothing may change the inventory after it.
4. Run the upgrade with the UUID of that backup. Read the server, backup and date at the terminal, then type `yes`.

```bash
keelstead inventory upgrade --to=31 --backup="$ID"
keelstead doctor
```

Check your sites and take a new full backup. Resume dispatch if it was running before. The upgrade restarts no site and changes no port, health path or limit. An interrupted upgrade leaves 30 or 31 complete. Repeat the command to see which.

The agent then moves its [queue to schema 7](JOBS.md#queue-7-on-v043) by itself, at its next start or when you first turn on two-factor login.

## Inventory schema 32

**New in v0.4.4.** Installing v0.4.4 changes no data. A server on schema 30 or 31 keeps every feature it had and can still [return to the release before](UPGRADE-v0.4.4.md#return-to-an-earlier-release). Schema 32 adds [further names and imported certificates](#names-and-certificates), [routing settings](#routing-settings), [saved commands](#saved-commands), [cron jobs](#cron-jobs) and workers with a command of your own. Until then the dashboard shows this command instead.

**This upgrade is one-way. v0.4.3 cannot open schema 32.** Returning needs an offline restore of the set taken before the upgrade, which loses all later work.

1. Finish the [schema 31 upgrade](#inventory-schema-31) first. The command refuses to skip a step, and each step needs a backup of its own.
2. Follow steps 2 and 3 of the schema 31 upgrade with v0.4.4 installed.
3. Run the upgrade with the UUID of that new backup, and type `yes` at the terminal.

```bash
keelstead inventory upgrade --to=32 --backup="$ID"
keelstead doctor
```

Check your sites and take a new full backup. The upgrade restarts no site, reloads nothing and leaves ports, limits, credentials and two-factor login as they are. The queue stays at schema 7. An interrupted upgrade leaves 31 or 32 complete. Repeat the command to see which.

## Inventory schema 33

**New in v0.4.5.** Installing v0.4.5 changes no data. A server on schema 32 keeps every feature it had and can still [return to v0.4.4](UPGRADE-v0.4.5.md#return-to-v044). Schema 33 adds [sites from PHP files](#php-files) with Composer packages, other PHP versions and writable folders, and [access secrets](SECURITY.md#access-secrets) for private repositories and packages. Until then the dashboard and `keelstead site files` show this command instead.

**This upgrade is one-way. v0.4.4 cannot open schema 33.** Returning needs an offline restore of the set taken before the upgrade, which loses all later work.

1. Finish the [schema 32 upgrade](#inventory-schema-32) first. The command refuses to skip a step, and each step needs a backup of its own.
2. Follow steps 2 and 3 of the [schema 31 upgrade](#inventory-schema-31) with v0.4.5 installed.
3. Run the upgrade with the UUID of that new backup, and type `yes` at the terminal.

```bash
keelstead inventory upgrade --to=33 --backup="$ID"
keelstead doctor
```

Check your sites and take a new full backup. The upgrade restarts no site, reloads nothing and does not turn a site from a finished image into one from files. The queue stays at schema 7. An interrupted upgrade leaves 32 or 33 complete. Repeat the command to see which.

## Inventory schema 34

**New in v0.4.6.** Installing v0.4.6 changes no data. A server on an older schema keeps every feature it had, and CI keys made with `ci key` work as before. Schema 34 adds [the list of CI keys](CI-CD.md#set-up-ci-in-the-dashboard), the address for CI, the place where PHP settings are stored, the switch for the commands of CI, and what became of what CI sent. The queue stays at schema 7. If you return to v0.4.5 with the set from before the upgrade while a deployment of CI waits in the queue, the earlier agent does not run it and you can cancel it. Until then the dashboard shows this command instead.

**This upgrade is one-way. v0.4.5 cannot open schema 34.** Returning needs an offline restore of the set taken before the upgrade, which loses all later work.

1. Finish the upgrade to schema 33 first. The command refuses to skip a step, and each step needs a backup of its own.
2. Follow steps 2 and 3 of the [schema 31 upgrade](#inventory-schema-31) with v0.4.6 installed.
3. Run the upgrade with the UUID of that new backup, and type `yes` at the terminal.

```bash
keelstead inventory upgrade --to=34 --backup="$ID"
keelstead doctor
```

Every key that has deployed before gets into the list as `old`. The upgrade restarts no site and does not touch the SSH file. An interrupted upgrade leaves 33 or 34 complete. Repeat the command to see which.

After a restore from a backup, every key is removed for good, and the address and the switch for commands are gone. They belonged to the old server. That also ends keys the backup does not know, and it stays so if the backup is on schema 32 or 33 and you upgrade later. Add new keys, or below schema 34 run `ci key` again.

## Inventory schema 35

**New in v0.4.7.** Installing v0.4.7 changes no data. A server on schema 34 keeps every feature of v0.4.6, and its routing settings stay readable for v0.4.6. Schema 35 adds the names of visitors for basic authentication, SFTP accounts, how often each backup schedule runs and how long it keeps its backups, the trash of each site, and the list of Cloudflare's networks that you accepted last. The new routing settings need it too. The queue stays at schema 7. Until then the dashboard shows this command instead.

**This upgrade is one-way. v0.4.6 cannot open schema 35.** Returning needs an offline restore of the set taken before the upgrade, which loses all later work.

1. Finish the upgrade to schema 34 first. The command refuses to skip a step, and each step needs a backup of its own.
2. Follow steps 2 and 3 of the [schema 31 upgrade](#inventory-schema-31) with v0.4.7 installed.
3. Run the upgrade with the UUID of that new backup, and type `yes` at the terminal.

```bash
keelstead inventory upgrade --to=35 --backup="$ID"
keelstead doctor
```

The upgrade restarts no site, reloads nothing and changes no routing settings. Each backup schedule stays daily and deletes nothing. An interrupted upgrade leaves 34 or 35 complete. Repeat the command to see which.

After a restore from a backup, visitors keep their names and passwords. SFTP accounts are off and have no user on the new server. A site that is restored alone does not get an account whose name is taken there, and the command names it. Every schedule deletes nothing again, and the trash is empty. The accepted list of Cloudflare's networks comes back with a server, not with a single site.

## Inventory schema 36

**New in v0.5.1.** Installing v0.5.1 changes no data. A server on schema 35 keeps every feature of v0.4.8. Schema 36 adds the start command of each version from files, and which sites get their database address written for Node.js. The queue stays at schema 7. Until then the dashboard shows this command instead.

**This upgrade is one-way. v0.4.8 cannot open schema 36.** Returning needs an offline restore of the set taken before the upgrade, which loses all later work.

1. Finish the upgrade to schema 35 first. The command refuses to skip a step, and each step needs a backup of its own.
2. Follow steps 2 and 3 of the [schema 31 upgrade](#inventory-schema-31) with v0.5.1 installed.
3. Run the upgrade with the UUID of that new backup, and type `yes` at the terminal.

```bash
keelstead inventory upgrade --to=36 --backup="$ID"
keelstead doctor
```

The upgrade restarts no site and reloads nothing. Node.js sites that exist already keep the address and the names of their database. An interrupted upgrade leaves 35 or 36 complete. Repeat the command to see which.

## Inventory schema 37

**New in v0.5.2.** Installing v0.5.2 changes no data. Keelstead then also removes folders of published files that no version of a static or proxy site records, which only an interrupted deployment leaves. A server on schema 36 keeps every feature of v0.5.1. Schema 37 adds how each version of a static site answers, where its files came from, and which old files Keelstead has removed. The queue stays at schema 7. Until then the dashboard shows this command instead.

**This upgrade is one-way. v0.5.1 cannot open schema 37.** Returning needs an offline restore of the set taken before the upgrade, which loses all later work.

1. Finish the upgrade to schema 36 first. The command refuses to skip a step, and each step needs a backup of its own.
2. Follow steps 2 and 3 of the [schema 31 upgrade](#inventory-schema-31) with v0.5.2 installed.
3. Run the upgrade with the UUID of that new backup, and type `yes` at the terminal.

```bash
keelstead inventory upgrade --to=37 --backup="$ID"
keelstead doctor
```

**A stopped static site that you restore alone** comes back without a version, as every other type. The command says which files to deploy again.

The upgrade restarts no site and reloads nothing. Versions that are online answer as before. The next version of a static site loads its rules once. An interrupted upgrade leaves 36 or 37 complete. Repeat the command to see which.

## Inventory schema 38

**New in v0.6.1.** Installing v0.6.1 changes no data. A server on schema 37 keeps every feature of v0.5.2. Schema 38 adds the type Python, Go sites from files with the form of their database address, and the package groups of a site. The queue stays at schema 7. Until then the dashboard shows this command instead.

**This upgrade is one-way. v0.5.2 cannot open schema 38.** Returning needs an offline restore of the set taken before the upgrade, which loses all later work.

1. Finish the upgrade to schema 37 first. The command refuses to skip a step, and each step needs a backup of its own.
2. Follow steps 2 and 3 of the [schema 31 upgrade](#inventory-schema-31) with v0.6.1 installed.
3. Run the upgrade with the UUID of that new backup, and type `yes` at the terminal.

```bash
keelstead inventory upgrade --to=38 --backup="$ID"
keelstead doctor
```

The upgrade restarts no site and reloads nothing. Go sites that exist already keep the names of their database. An interrupted upgrade leaves 37 or 38 complete. Repeat the command to see which.

## Inventory schema 39

**New in v0.7.1.** Installing v0.7.1 changes no data. A server on schema 38 keeps every feature of v0.6.1. Schema 39 adds WordPress with its modes, versions of plugins and themes, and automatic security releases. It also adds Docker sites from one form, with kept folders and a start command, and proxies that keep the visitor's Host or follow DNS. The queue stays at schema 7. Until then the dashboard shows this command instead.

**This upgrade is one-way. v0.6.1 cannot open schema 39.** Returning needs an offline restore of the set taken before the upgrade, which loses all later work.

1. Finish the upgrade to schema 38 first. The command refuses to skip a step, and each step needs a backup of its own.
2. Follow steps 2 and 3 of the [schema 31 upgrade](#inventory-schema-31) with v0.7.1 installed.
3. Run the upgrade with the UUID of that new backup, and type `yes` at the terminal.

```bash
keelstead inventory upgrade --to=39 --backup="$ID"
keelstead doctor
```

The upgrade restarts no site and reloads nothing. A WordPress that already runs from your own code stays a PHP site. An interrupted upgrade leaves 38 or 39 complete. Repeat the command to see which.

## Inventory schema 40

**New in v0.8.1.** Installing v0.8.1 does not change the inventory, but its first start moves the queue to [schema 8](JOBS.md#queue-8-on-v081), which is one-way. Schema 40 adds the settings for alerts, for backups on other storage, for site checks and disk limits, and the public address of the dashboard. It also writes down from which site a restored one was made.

**This upgrade is one-way. v0.7.1 cannot open schema 40.** Returning needs an offline restore of the set taken before the upgrade, which loses all later work.

1. Finish the upgrade to schema 39 first. The command refuses to skip a step, and each step needs a backup of its own.
2. Follow steps 2 and 3 of the [schema 31 upgrade](#inventory-schema-31) with v0.8.1 installed.
3. Run the upgrade with the UUID of that new backup, and type `yes` at the terminal.

```bash
keelstead inventory upgrade --to=40 --backup="$ID"
keelstead doctor
```

The upgrade restarts no site, reloads nothing and sends no message. Afterwards email and Slack can be set up under **Server → Settings → Notifications**. They have no command. An interrupted upgrade leaves 39 or 40 complete. Repeat the command to see which.

### Recover an interrupted SQLite write

Read-only inspection refuses rollback journals, WAL and shared-memory files. A write that is just ending is not a crash. `inventory upgrade` waits up to five seconds for one, at its end since v0.4.3 and also at its start since v0.4.6. If `database sidecar present` still comes at the start, nothing was changed. If the message begins with `schema 35 committed`, the upgrade is done and only the queue needs a look. Let active writers settle before diagnosing a crash. Freeze submissions and timers, preserve the evidence and run the command as local root on the affected host, with the `keelstead` program that is installed there. `keelstead version` must show the same version as the agent. An older program refuses a newer inventory or queue. An already-current `inventory upgrade` can leave an inactive journal in place.

A running agent rolls back an unfinished inventory write itself before its next read. To preserve such a journal as evidence, stop the agent first.

```bash
keelstead inventory recover
```

The command takes exclusive host admission and SQLite writer reservations. v0.8.1 accepts the inventory layouts 26 to 40 and queue layouts 6 to 8. v0.7.1 stops at inventory 39 and queue 7. v0.6.1 stops at inventory 38, v0.5.2 at 37, v0.5.1 stops at inventory 36, v0.4.7 and v0.4.8 stop at inventory 35, v0.4.6 stops at inventory 34, v0.4.5 at 33, v0.4.4 at 32 and v0.4.3 at 31. [Queue 7](JOBS.md#queue-7-on-v043) follows inventory 31. Queue 6 came with v0.3.10. v0.3.9 needs queue 5, and v0.3.7 and v0.3.8 need queue 4. A CLI-only installation can have no queue. On a managed host investigate a missing queue. Never initialize a replacement to get past recovery.

- SQLite rolls back a hot journal as it opens the committed state. For an empty or zero-prefixed journal the command writes the existing `user_version` back unchanged in one transaction. SQLite removes its own journal. A clean database needs no write.
- The command checks the committed schema version, layout, integrity and foreign keys and compares the exact purge intent, resource, audit, completion and coverage rows with the state after cleanup. It requires no remaining sidecars. It reports each database separately. The two files commit independently, so a failure can follow successful recovery of one database.
- Stop on refusal, an unexpected schema, a missing expected database or an incomplete report. Preserve the files and investigate failed checks, active writers or an interrupted restore before another attempt. Never unlink a sidecar, change journal mode, edit a version number or make an unrelated write to clear a journal.

Recovery neither migrates the schema nor resumes jobs or removals. Recheck host identity, both schemas and the original operation before deciding what to do next. If a migration was interrupted, first establish which schema the inventory was committed at. Never downgrade on an unknown outcome.

## Permanently remove a retired environment

**Use disposable targets for rehearsal.** Permanent removal needs inventory 27 or later, queue layout 6 or 7 (v0.3.9 needs 5, v0.3.7 and v0.3.8 need 4), local root and a controlling terminal. Keep all other administrators and automation away from the target, including direct changes to PostgreSQL, systemd, Docker or the filesystem. Settle pending jobs and review holds. Stop any active target backup timer. Do not remove its unit files by hand.

1. Run the [plain preview](#inspect-retired-environments). Match the archived domain, application, environment UUID and any replacement. Resolve every blocker. A domain may now belong to a different site.
2. Take a **new full host backup** after retirement. [Verify both copies](BACKUP-RECOVERY.md#encrypted-backups), including the decrypted manifest on your workstation. Keep the recovery identity off the host. Check the retirement coverage digest, exact UUID, captured status and fingerprint. A site or fallback backup is insufficient.
3. Set `ID` to that archive UUID. The initial check requires a complete local archive from this inventory, at most 24 hours old. Review the remaining resources and compare both fingerprints and the encrypted file SHA-256 with the off-host copy.

```bash
keelstead site purge "$ENVIRONMENT_UUID" --check --backup="$ID"
```

The ten-minute window starts after the preview finishes hashing the payload and any selected archive. Before issuing a token, Keelstead adds the elapsed check time to the measured time for another pass over the plan under the writer lock. If that estimate reaches **nine minutes**, the check reports both durations and issues no token. This leaves at least one minute for typing and waiting for the writer. Retry during a quieter period or on faster storage. The estimate cannot guarantee that storage speed or queue length will stay the same.

Confirmation repeats the hashes before taking the writer lock. Under the lock, Keelstead checks file identities and rehearses inventory deletion in a rolled-back savepoint. Any mismatch or expiry requires another preview. Each uploads directory and each static release’s public tree permits up to 100,000 entries and 64 directory levels. Uploads have no fixed byte cap. Static manifests are limited to 32 MiB and each public tree to 1 GiB.

4. If you intend permanent removal, run the printed `--confirm=TOKEN` command within ten minutes. Type the archived domain exactly and enter the full SHA-256 of the verified off-host ciphertext. This is your attestation of off-host verification. Keep the token private. Changed plans require a fresh preview.
5. Check the completion ID with `keelstead site purge "$ENVIRONMENT_UUID" --status`, export the audit and verify a new full backup. Existing archives can still contain removed data. Keelstead removes the target and its private holding directory. Empty shared parents such as `sites/<application-uuid>/` and `.purge/` can remain by design. Expect no Docker image cleanup or secure media erasure.

**A site from files** also has its kept folders, the folders of its versions and what Composer downloaded for it. The preview lists each kept folder by its path, with its size and what the backup leaves out. **The sizes are those at the check.** What is written afterwards into a left-out folder or a folder of a version goes too. With `--waive-backup` the same holds for the kept folders. The removal takes one folder at a time and lets other work go on in between. The files of its versions go as well, unless another site, a staging copy, a check or a container still has them. [Access secrets](SECURITY.md#access-secrets) stay, because they belong to the server. Damaged files of a retired site stop the backup of the whole server. The error then names the command that removes the site.

**Waiving recovery can permanently lose data.** Retired PostgreSQL environments have no coverage proof in this release, even if their dumps verify. Leave them retired unless the operator deliberately accepts that loss. The separate `--check --waive-backup` choice requires the domain and then the exact phrase `PURGE WITHOUT BACKUP`. All ownership, dependency, capacity and service checks still apply. Never use this option for the VPS trial.

### Interrupted removal

```bash
keelstead site retired
keelstead site purge "$ENVIRONMENT_UUID" --status
keelstead audit export --purge
```

Stop and investigate any unexpected resource or identity. Keep the holding folders intact. Reconciliation and service startup never resume removal.

**If inspection reports an inventory or queue sidecar**, freeze changes and let writers finish. Follow [SQLite recovery](#recover-an-interrupted-sqlite-write) with `keelstead inventory recover`. After success, repeat status, audit export and the backup-bound check. Verify the same operation, archive, checkpoint and remaining work against the saved evidence. Stop on a mismatch, a persistent sidecar or any unexpected change. Recovery alone never approves or continues removal.

**If no resource has started or been verified**, local root can cancel the recorded intent even when the original plan no longer matches. Check the operation UUID in status, then run the abandonment command.

```bash
keelstead site purge "$ENVIRONMENT_UUID" --abandon
```

Type that exact **operation UUID** at the controlling terminal. The command removes only empty private operation folders and refuses unexpected contents. It records `abandoned`, clears the work list, releases the reservation and unpins the archive. Verify the audit, retired status and a fresh full backup. A later removal requires a new operation and confirmation.

**Once any resource has started**, even if its effect is uncertain, abandonment is refused. Preserve the journal, holding contents, audit and backup. Resolve the reported blocker without changing target identities. Use the status command's new check for the **same UUID and operation**. Review the remaining steps, then confirm again at the terminal. A pinned archive is checked again even after 24 hours. Loss of that archive requires an explicit waiver or recovery of the verified copy. Once recovery is waived, every resume needs a fresh waiver. If the remaining identities cannot be verified, stop and reconcile against a verified private restore with the maintainer. Never edit progress rows, force deletion or overwrite surviving sites. Full captures remain blocked until the operation settles. A completed operation reports its original result. There is no automatic undo.

## Backups

Run `keelstead site backup DOMAIN` for one environment or `keelstead backup create` for the host. Use `keelstead backup verify ID` on the host and `keelstead backup verify ID --stdin` with a decrypted tar on the operator computer. Follow the [capture and verification procedure](BACKUP-RECOVERY.md#encrypted-backups) before relying on either command.

Use `keelstead backup schedule [DOMAIN] --daily=HH:MM` in UTC. Omit the domain for a host backup. From v0.4.7 with [schema 35](#inventory-schema-35) a schedule can also run hourly or weekly, and it can delete its own old backups:

```bash
keelstead backup schedule orders.example.com --hourly=05 --keep=7
keelstead backup schedule orders.example.com --daily=03:30 --keep=30
keelstead backup schedule --weekly=Sun@02:00 --keep=90 --offsite
```

`--hourly` takes the minute. `--keep` takes 7, 14, 30 or 90 days, or `manual`, which deletes nothing. A weekly schedule starts at 14 days. Without `--keep` the present choice stays, and a new schedule is manual. The command prints it. It refuses a schedule whose backups would not fit, as the dashboard does. The terminal asks for no password here, so read [what a schedule deletes](BACKUP-RECOVERY.md#what-a-schedule-deletes) first. See [timers and cancellation](BACKUP-RECOVERY.md#scheduled-backups) for inspection and `keelstead backup unschedule SCHEDULE_ID`.

Append `--offsite` to capture or schedule commands for [verified HTTPS transfer](BACKUP-RECOVERY.md#off-site-storage). Run `keelstead backup push ID` to transfer or retry an existing local backup.

**New in v0.8.1.** `--offsite=NAME` and `keelstead backup push ID --to=NAME` use a [destination of the dashboard](BACKUP-RECOVERY.md#destinations). Without a name they use `/etc/keelstead/offsite.json`, as before.

```bash
keelstead backup create --offsite=Hetzner
keelstead backup schedule orders.example.com --daily=03:30 --keep=30 --offsite=Hetzner
keelstead backup push "$ID" --to=Hetzner
```

Destinations are added, changed and removed only in the dashboard. A [disk limit](BACKUP-RECOVERY.md#disk-limits) counts for the dashboard and CI, and never for a command in the terminal.

Run `keelstead backup history` to find failed or partial captures. Check `keelstead doctor` for the age of the last complete local host set. Preview local retention with `keelstead backup prune --keep=2 --check`. It counts all kinds together: backups by hand, before an update or promotion, and from every schedule. Review [retention safeguards](BACKUP-RECOVERY.md#attempts-and-local-retention) before confirming deletion.

## Private host restore

| Command | Effect |
|---|---|
| `keelstead backup restore ID --archive=/root/host.tar --check` | Verify the decrypted whole-host set and show a destination-specific confirmation token. Requires an empty, initialized server. |
| `keelstead backup restore ID --archive=/root/host.tar --confirm=TOKEN` | Repeat verification, fetch pinned images and recover the sites on loopback HTTPS. Requires at least schema 22. |

Both commands read the 32-byte source key from standard input. Follow the [fresh-server drill](BACKUP-RECOVERY.md#fresh-server-drill) for receipt checks, isolation, space requirements and cleanup. Keep the age private identity off the replacement server.

## Restore one site and return it to service

Use [single-site restore](BACKUP-RECOVERY.md#restore-a-site-without-overwriting-production) for a pre-migration or fallback archive. The new private hostname keeps the current deployment available for comparison. Both restore steps require the source key on standard input. Confirmation requires at least schema 22 on the destination.

| Preview | Effect after replacing `--check` with `--confirm=TOKEN` |
|---|---|
| `keelstead backup restore ID --archive=/root/site.tar --to=recovered.test --check` | Import the saved active release, settings, databases, uploads and migration history under a new identity. The databases get new logins and passwords. Users you added are listed, so you can add them to the copy. From v0.7.1 a reverse proxy comes back without a version and without its approval: the command prints how to approve its destination on this server and how to put it online. If it served files before the application, only the archive has them: the command names their folder, so you can unpack and send them again. |
| `keelstead backup cutover recovered.test --check` | Return a recovered production site to its original public hostname after verifying HTTPS. Its [further names and imported certificates](BACKUP-RECOVERY.md#names-and-certificates-after-a-restore) come back too. Background work remains disabled. |

Reconcile writes since capture and follow the [cutover procedure](BACKUP-RECOVERY.md#public-cutover) before confirming. Confirming may start production integrations immediately.
