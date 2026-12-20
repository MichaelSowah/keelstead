# v0.3.8 VPS rehearsal

**[Attempt 2](milestones/v0.3.8.md#vps-rehearsal-attempt-2) passed on 20 December 2026.**
[Attempt 1](milestones/v0.3.8.md#vps-rehearsal-attempt-1) stopped at Gate D and returned the server to
v0.3.7; attempt 2 ran every gate again with the fixed package. Built from the [rehearsal template](REHEARSAL-TEMPLATE.md) and the
[v0.3.7 runbook](REHEARSAL-v0.3.7.md). No earlier approval or exception carries forward.

This runbook grants no access. The reviewer and operator approve each gate separately, starting with
the first read. The operator alone handles passwords, recovery identities and interactive
confirmations. Never run lab automation on the VPS.

**Scope.** Upgrade from **v0.3.7** to **v0.3.8** at **inventory 27, queue 4** with no migration. Check
the read-only dashboard through the SSH tunnel against the CLI, return to v0.3.7 once, then reinstall
v0.3.8 and leave management disabled. Only reading pages is in scope: **no backup, deploy,
settings change, worker change or restart from the dashboard**. Never alter
`hello.keelstead.dev` or `hello.keelstead.test`. No reboot, provider change or schema change. Stop at
the first mismatch and keep access to the provider console.

**Before Gate A.** Require the fixed [v0.3.8 package](milestones/v0.3.8.md#package-identity-and-checks)
from `5d72bdd` and its native AMD64 run, and the owner's `govulncheck` and `npm audit` on that code.
Stage it in a new directory on the host and verify its hashes there. `/root/ks038/pkg` and
`/root/ks038/8` hold the withdrawn build: keep them as evidence but never install from them. Keep
`/root/ks037` and attempt 1's `/root/ks038` and `~/ks038-review` until v0.3.8 is installed and
accepted. Keep `~/ks037-review` until the [v0.3.7 recovery drill](PRIVATE-RESTORES-v0.3.7.md) is done:
it holds both purge archives. Use new evidence directories for attempt 2, such as `/root/ks038b` and
`~/ks038b-review`.

## A · Read-only baseline

Compare the state recorded when [attempt 1](milestones/v0.3.8.md#vps-rehearsal-attempt-1) ended
with the live host. Expect Ubuntu 24.04 AMD64, the three v0.3.7 binaries equal to the files saved in
`/root/ks038/v037`, agent running with dispatch resumed, password socket active, API socket and
service inactive, port 9443 closed and no outstanding work. Run the
[v0.3.7 baseline commands](REHEARSAL-v0.3.7.md#a--read-only-baseline), and rerun the database checks
after every gate. Expect inventory 27 with the
[schema 27 layout](milestones/v0.3.7-recovery.md#final-schema-27-layout), queue 4, clean integrity and
foreign keys and an unchanged job fingerprint while work is frozen.

Attempt 1 left three expected differences from the v0.3.7 end state: the metric history file, full
backups `44190d69…` and `c63ac712…`, and their 34 coverage rows each. Attempt 1's final database
checks are in `/root/ks038/returned.checks`; expect the same output unless the operator ran work since.
Explain any difference before continuing.

```bash
cmp <(python3 /root/ks038/checks.py) /root/ks038/returned.checks && echo "database unchanged since attempt 1"
stat -c '%a %U %s %y %n' /var/lib/keelstead/metrics /var/lib/keelstead/metrics/history.bin
keelstead recovery status
```

Expect `700 root` for the metrics directory and `600 root 241936` for the history file, last modified
at about 05:46 UTC on 20 December 2026 (v0.3.7 does not write it), and a confirmed recovery export.
Record the existing operator state as in v0.3.7. Start the
[external HTTPS monitor](REHEARSAL-v0.3.6.md#2-mac--reviewer-starts-the-external-monitor) under a new
private evidence directory and probe the local site on the host throughout. Stop changes if a probe
fails.

## B · Freeze and protect the baseline

Follow [v0.3.7 Gate B](REHEARSAL-v0.3.7.md#b--freeze-and-protect-the-baseline) with new mode 0700
evidence directories: verify the approved package, freeze producers and timers, drain and pause
dispatch, and save a verified full v0.3.7 backup and matching recovery set off-host. Keep the v0.3.7
package and units for Gate E.

## C · Install v0.3.8

Use the [v0.3.7 service swap](REHEARSAL-v0.3.7.md#c--install-first-then-explicitly-migrate) with the
approved **v0.3.8** package and **no inventory upgrade**. The package's seven unit files are
byte-identical to v0.3.7's, so only the three programs change. Compare installed bytes with the package,
then check versions, the dashboard digest, inventory **still 27**, queue **still 4**, unchanged jobs,
routes, containers and responses. Stop on any schema change.

The history file from attempt 1 is reused. Within two minutes of the agent starting, expect it written
again:

```bash
stat -c '%a %U %s %y %n' /var/lib/keelstead/metrics /var/lib/keelstead/metrics/history.bin
```

Expect `700 root` for the directory, `600 root 241936` for the file and a modification time after the
install. Resume dispatch and the previously active timers only after the reviewer accepts this gate.

## D · Read-only dashboard checks

Run `keelstead api enable`, record the dashboard origin and open the tunnel and dedicated browser
profile as in [v0.3.5 step 16](REHEARSAL-v0.3.5.md#16-mac--reviewer-verifies-the-profile-ca-and-holds-open-the-tunnel).
The operator signs in manually. Record only UTC times, HTTP status and what each page shows. Do not
export network logs or save passwords in the profile.

Compare each page with the CLI run on the host at about the same time:

| Dashboard | CLI on the host |
|---|---|
| Sites list: status, last backup, workers | `keelstead site list`, `keelstead backup history` |
| Site Deployments, Domains & SSL, Database | `keelstead site status DOMAIN`, `keelstead ci history DOMAIN`, `keelstead database list` |
| Workers & Cron | `keelstead site worker DOMAIN --list`, `keelstead site scheduler DOMAIN --status` |
| Backups: recovery points, schedule; Restore shows the approved note | `keelstead backup history`, `systemctl list-timers --all 'keelstead-backup-*'` |
| Settings: names only, secrets hidden | `keelstead site env list DOMAIN` |
| Logs: Today and Yesterday, 100, 500 and 10,000 lines, Show older lines | `keelstead site logs DOMAIN --tail=500` |
| Jobs and job history | `keelstead job list` |
| Server Overview, Services, Storage & backups, Security | `keelstead doctor`, `keelstead agent status`, `keelstead site retired` |
| Users and Audit trail: this sign-in appears | `keelstead audit export` (count only) |
| Server Settings: v0.3.8, inventory 27, queue 4, recovery confirmed | `keelstead version`, A's database checks |

- **Logs.** The newest lines and their order match the CLI tail, and secrets show as `[redacted]`.
  On each container site, time the 10,000-line read: it must finish within 5 seconds. Static and
  proxy sites show that logs are for container sites only.
- **Large log pages.** This is the read that failed in attempt 1. On `hello.keelstead.dev`, open
  Today at 500 lines, then at 10,000 lines. Both replies are far over the old 16 KiB limit: 100 real
  nginx lines were 17.5 KB. Each page must show lines, never "The management service is
  unavailable". If the site has fewer than 100 lines today, use Yesterday or the other container
  site, and record which page reached over 100 lines.
- **Charts.** After at least 60 minutes on v0.3.8, the 1h range is filled and the 6h, 24h and 7d
  ranges show the time on v0.3.7 as gaps around attempt 1's samples from 05:18 to 05:46 UTC on
  20 December, where in range. Missing minutes are gaps, never zero.
- **No restore state.** No site shows a suspended worker or a private recovery note.
- **No writes.** Confirm in `keelstead job list` and the job fingerprint that reading pages submitted
  nothing.

Run `keelstead api disable`. Expect port 9443 closed and customer routes unchanged. Close the tunnel.

## E · Return to v0.3.7

Freeze and drain as in B and save a new verified full backup. Reinstall the v0.3.7 programs and units
saved in B with the same service swap and compare installed bytes. Expect v0.3.7 on all three
programs, inventory 27, queue 4, unchanged jobs and routes, and a clean `keelstead doctor`. Any
`backup verify` run in this rehearsal must have completed; see
[returning to v0.3.7](milestones/v0.3.8.md#returning-to-v037). Expect the history file to remain,
unchanged in size.

## F · Reinstall v0.3.8 and close

Reinstall v0.3.8 as in C. Expect the same checks, the history file kept with a gap for the time on
v0.3.7, and management disabled. Resume only the previously active dispatch and timers. Verify a final
full backup off-host. Report monitoring totals, failures and gaps, the final installed version, timer
state and any exceptions in the [milestone](milestones/v0.3.8.md).

## Stop and recovery rules

- Stop on a schema change, a failed probe, an unexplained job, an unexpected write, a page that
  disagrees with the CLI or any secret shown in the dashboard.
- To recover, disable management, freeze work and reinstall the v0.3.7 programs and units from B. No
  schema changed, so no database restore is needed unless the checks in A fail.
- Never edit the inventory or queue by hand, and never remove the history file to hide a problem.
