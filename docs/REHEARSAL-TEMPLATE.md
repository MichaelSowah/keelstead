# VPS rehearsal template

Copy this into a versioned runbook. Fill in the source and target versions, schemas, package hashes, host identity, approved scope, stop conditions and responsible reviewers. Remove inapplicable steps before review. A previous run's approval or exception never carries forward.

## A · Record the baseline

Record UTC time, OS, architecture, installed versions, inventory and queue checks, jobs, dispatch, timers, listeners, sites, containers and route configuration. Start independent monitoring. Define the expected changes at each gate and stop on unexplained differences.

Under `set -o pipefail`, save complete command output for review. For a first-line display use `keelstead site retired | sed -n '1p'`. A short reader such as `head` can close the pipe early, causing SIGPIPE and aborting the script.

## B · Freeze writes and prepare recovery

Record the starting service states, freeze producers, drain work and pause dispatch. Protect the original binaries, units, configuration, databases and audit in a matched recovery set. For each full backup, record its UUID, UTC time, size and ciphertext SHA-256. Verify it on-host and verify the decrypted stream off-host.

Before Gate E, confirm both [private restore](BACKUP-RECOVERY.md#run-the-private-restore) prerequisites.

1. Prepare a fresh initialized guest for each restore. Match the source OS and architecture from A (amd64 for the v0.3.7 VPS). Isolate guests from production and keep registry access to the required retained image digests through verification. Preview checks the platform. Confirmation pulls images.
2. Locate the source host's encrypted key export saved by `keelstead recovery export` during [initialization](INSTALLATION.md#4-download-and-confirm-recovery). Confirmation clears the pending download. Have the operator verify decryption privately. Each guest needs its own confirmed export as well. Stop if recovery material or required access is missing.

At inventory 27, full captures write `purge_coverage` rows for captured retirements after the inventory snapshot. The raw inventory file hash can change. Run the [read-only checks](REHEARSAL-v0.3.7.md#a--read-only-baseline) around every capture. Compare the layout, integrity, foreign keys and all five purge tables. Allow only the expected new coverage for the verified archive. Preserve earlier coverage and continue checking ciphertext hashes on transfer.

## C · Install and migrate

Pin and verify the package. List service changes and the expected schema before migration. Record the exact backup used, operator confirmation, migration time, accepted layout, downgrade boundary and post-upgrade checks. Obtain review before continuing.

## D · Prepare the approved test

Identify the disposable target by UUID. Record its unique marker, release and any replacement separately. Establish the survivor baseline and explicitly exclude pre-existing resources from the test.

## E · Verify recovery before the change

Capture and verify the pre-change archive. Restore it privately on the first guest and check the target, replacement, survivor records and services. Stop on a refused or incomplete restore. Record the exact approved operation and archive, then obtain separate operator confirmation. Never use a waiver for a purge rehearsal.

## F · Verify preservation and close

Check the recorded outcome, audit history and all survivors. Verify the post-change archive and restore it on a second fresh guest. Record database checks, service health and any limitations. Resume only previously active producers, dispatch and timers. Report monitoring totals, failures and gaps. Destroy disposable guests and keys. Record the verdict and any exceptions in the milestone.
