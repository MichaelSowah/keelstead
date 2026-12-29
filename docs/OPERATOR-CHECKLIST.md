# Human operator walkthrough

[Installer](INSTALLATION.md) · [CI/CD](CI-CD.md) · [CLI reference](CLI.md) · [Recovery](BACKUP-RECOVERY.md)

**Pending · required before inviting real users.** A person unfamiliar with the setup should follow the published instructions without help from the implementer. Use synthetic data, a dedicated repository and a disposable Ubuntu 24.04 AMD64 machine. A clean local VM with systemd is sufficient.

Use a clean checkout of the exact commit intended for the first users. Record `git rev-parse HEAD` and verify an empty `git status --porcelain` before building. Use that checkout throughout the exercise.

The [independent AI walkthrough](milestones/v0.1.6.md#independent-ai-walkthrough) of `d8fe9d4` was accepted to close v0.1. The boxes below record a human operator’s experience on the invitation build.

## 1. Establish the host

- [ ] Follow [installation](INSTALLATION.md) from a clean checkout. Record the Git revision, build architecture and `keelstead version`.
- [ ] Review the install preview. Confirm the recovery export on the workstation, test decryption off-host and run `keelstead doctor`. Preserve a separate working administrative SSH session.
- [ ] Confirm the server starts with an empty `keelstead site list`. Record the initial disk and memory readings. Keep private keys, application values and recovery material out of the report.

- [ ] Verify `keelstead doctor` reports application bridge isolation. Compare `keelstead network protect` with the scoped policy from the installation plan. Keep an independent SSH session available during host testing.

## 2. Build and deploy

- [ ] Choose a registry where these synthetic images may be published and the server can pull them anonymously. Use a unique repository for each test app. Follow [local builds](CI-CD.md#run-the-templates-outside-github) for the Go example and both PHP variants. Retain the three JSON receipts.
- [ ] Create `api.keelstead.test` with `--type=go --port=8080 --health=/health`. Register `php84.keelstead.test` and `php85.keelstead.test` with `--type=php --port=8080 --health=/health --database=postgresql`. Use a different approved repository and deployment identity for each site.
- [ ] Generate a separate restricted entry with `keelstead ci key DOMAIN --local < deploy.pub` for each site. Follow the [operator setup](CI-CD.md#prepare-the-host) and configure distinct SSH aliases on the workstation. Use the [SSH protocol](CI-CD.md#ssh-protocol-and-recovery) to deploy each image at revision 0.
- [ ] Check `keelstead ci history DOMAIN`, `keelstead site status DOMAIN` and `keelstead database status DOMAIN app` for the PHP sites. Verify matching runtime versions and confirm the active digest equals each build receipt.
- [ ] Follow the [Docker Image example](../README.md#launch-a-private-docker-site) including [local activation](../README.md#activate-local-https). Run the [static walkthrough](milestones/v0.1.4.md#try-it-locally) through rollback. Keep that site active for the reboot.
- [ ] Register a [proxy](DEPLOYMENT.md#reverse-proxy) using a dedicated, approved HTTP application that starts automatically after boot. Verify HTTP 200 from the upstream and a matching response through the proxy.

## 3. Check failures and recovery

- [ ] In a disposable app repository, commit an intentionally failing test. The builder reads `HEAD` and ignores uncommitted edits. Confirm no publish or deploy request follows. Commit the correction and rebuild.
- [ ] Send a stale expected revision or a tag instead of a digest. Check that the request fails and the original revision still serves.
- [ ] On the Go example, set `FAIL_HEALTH=1` with `site env set`. Attempt a fresh deployment. Verify that the previous revision stays healthy. Unset the flag and apply the new configuration with a healthy deployment.
- [ ] Disconnect a deployment client. Use the restricted `status` request and the operator's history and status commands before retrying. After the writer exits, check for [running one-off commands](CLI.md#one-off-application-commands) before using `site reconcile` to recover an interrupted switch.
- [ ] Capture the digest, revision, response body and expected HTTP status for each site. On the test host, use the following check for local HTTPS.

```bash
SITE=api.keelstead.test
CA=/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt
curl -fsSi --resolve "$SITE:8443:127.0.0.1" --cacert "$CA" "https://$SITE:8443/"
```

- [ ] Run [the capacity sampler](RUNTIME-MANAGEMENT.md#capacity-test) and record the workload and interval. Check available disk and memory before restarting the server.
- [ ] Enable [uploads and a custom memory limit](CLI.md#persistent-uploads-and-memory) on a PostgreSQL-backed test app. Restart the site and write a synthetic upload. Commit a small app change and build a second digest in the same approved repository. Deploy it, write a second upload and roll back the code. Record both hashes and check database access.
For example, write a synthetic file after enabling uploads and restarting PHP. Repeat with a different filename and value after deployment. A successful write prints the SHA-256 for later comparison.

```bash
keelstead site run php84.keelstead.test -- php -r 'if (file_put_contents("/uploads/first.txt", "first") === false) exit(1); echo hash_file("sha256", "/uploads/first.txt"), PHP_EOL;'
```

- [ ] Reboot the disposable host within an agreed maintenance window. Choose a startup deadline before rebooting. Repeat the HTTPS checks **before invoking Keelstead**. Record the first response for each site, including any early 502s while Docker starts. Repeat until all match twice or the deadline expires. Record elapsed time from the reboot request. Verify the two upload hashes, database connectivity and new write access after reboot. Verify body, status and revision for every hostname. Then run `keelstead doctor`, `keelstead site reconcile` and `keelstead site list`.
- [ ] Remove the dedicated SSH grants. Review and confirm retirement only for the test sites. Confirm upstream independence and retention of static snapshots and managed databases.

## 4. Record the independent result

Report the operator, date, commit, architecture, completed steps, sanitized job IDs, timings, recovery result and deviations. Name any step that needed undocumented help. Record who completed the walkthrough and when. Resolve any blocking steps and retest them before inviting users.

## Separate recovery check

- [ ] If a schedule deletes its old backups, look at the activity list after its first period. Compare the deleted backups with `keelstead backup history`, and set an expiry rule at the off-site provider.
- [ ] Before inviting users, restore a current full backup to an empty Ubuntu machine with isolated storage. A fresh VM is sufficient. Use the [fresh-server drill](BACKUP-RECOVERY.md#fresh-server-drill) with disposable application data. Verify private routes, database records, uploads, migration history and suspended worker definitions. After controlled cutover and explicit resume, verify worker counts and a single scheduler. Record the source and target versions, elapsed time and any manual repairs. Keep this result separate from the human walkthrough.
