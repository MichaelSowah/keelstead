# v0.3 closing acceptance

**Passed and accepted by the owner on 24 December 2026.** An independent
reviewer accepted the run after corrections. See the [results](#results). The owner decided to use local virtual
machines instead of a rented server. The
[v0.3.7 recovery drill](PRIVATE-RESTORES-v0.3.7.md#results) already worked that
way.

**Question.** Can someone take a clean Ubuntu server, install the released
v0.3.14, host sites, lose the server and get everything back on another one?
This must pass before [v0.4.1](milestones/v0.4.1-plan.md) server work starts.

## What is already proven

| Check | Where | What it left out |
| --- | --- | --- |
| Whole-host restore, three times, on the release source | [ARM64 containers](milestones/v0.3.14.md#clean-builds-and-lab-checks) | Docker, Caddy and PostgreSQL were already installed. No real boot. |
| Install and whole-host restore on complete Ubuntu machines | [v0.3.7 drill](PRIVATE-RESTORES-v0.3.7.md#results) | An older version, before folders and inventory 28 |
| Programs and labs on native AMD64 | [All 17 jobs](milestones/v0.3.14.md#native-amd64) | The real installer |
| Live server | [VPS rehearsal on rc.4](milestones/v0.3.14.md#vps-rehearsal-passed--23-december-2026) | A clean installation and a restore |

This run closes the gap: the **released package**, the **real installer**, a
**complete machine with its own kernel and disk**, and a **real reboot**.

## Machines

| | |
| --- | --- |
| Folder | `/Volumes/Apps/keelstead-acceptance`, readable only by the owner |
| Virtualization | QEMU from Homebrew with Apple's hypervisor, so ARM64 runs at close to full speed |
| Base image | Ubuntu 24.04 server cloud image for ARM64, checked against Ubuntu's signed `SHA256SUMS`. It never changes. |
| Each machine | Own copy-on-write disk of 30 GB, 4 processors, 4 GB of memory, new SSH key and identity |
| Network | Outbound through the Mac. Only SSH is forwarded in, on `127.0.0.1`. No public name or port. |
| Package | `keelstead-v0.3.14-linux-arm64.tar.gz`, SHA-256 `101b9038631b81e912e032be0f1bcdd5432728602162c03dfbc3eb62aa6cd268` |

**Synthetic data and new test keys only.** The run never connects to the VPS,
never uses its archives or keys and never opens an existing private key. The
owner does not need to type anything during the run. The session that prepares
the machines creates the throwaway key and password and answers the
confirmations. That is acceptable only because everything is disposable.

**Downloads that need the owner's approval first:**

- QEMU 11.2.0 from Homebrew, 112 MB, and any libraries it needs. Record the
  installed packages before and after, so the same list can be removed.
- The Ubuntu image from `cloud-images.ubuntu.com`, about 605 MB, with its
  checksums and signature.
- Inside the machines, the packages that `keelstead install` fetches from
  Ubuntu, Docker and Caddy.

## A. Install on a clean machine

1. Check the package hash, boot machine 1 and record its Ubuntu version and
   kernel. Take a list of listening ports, services and packages.
2. Verify `SHA256SUMS` inside the package and install the `keelstead` program.
   `keelstead install --dry-run` changes nothing.
3. Run `keelstead install` at a terminal, as the
   [installation guide](INSTALLATION.md) describes. It stops with exit code 3
   until the recovery export is saved.
4. Download the export, decrypt it on the Mac with the test key and confirm its
   checksum. Run the installer again. It changes nothing.
5. Install the agent, API and password units from the same package. Create the
   operator and turn management on.
6. Reboot. `keelstead doctor` passes and every service returns by itself.

**Pass:** no step outside the published guide was needed. Any missing or wrong
instruction is a finding, and the guide is corrected.

## B. Use it

Reuse [`sites.py`](../scripts/acceptance/folder/sites.py), which passed in the
container labs. A small wrapper replaces only its own installation step, keeps
the test registry running after a reboot and leaves out the single-site
restores. The lab covers those, and they would need the private key on the
machine.

1. Upgrade the inventory step by step to 28, with a verified backup each time.
2. Create all six site types. Deploy, stage, promote, roll back, restart, stop
   and start them. Container sites get PostgreSQL, uploads, one worker and a
   scheduler. An unrelated site answers requests throughout.
3. Write a known row to one database and a known file to its uploads. Schedule
   a daily backup.
4. Through the SSH tunnel, sign in to the dashboard in a separate test browser
   profile. The site list and one site page match the terminal.
5. Reboot. Every site gives the same answers as before, processes run once and
   the backup schedule is still there.
6. Take a full backup. Copy the encrypted archive and receipt to the Mac,
   compare the hash and
   [check it there](BACKUP-RECOVERY.md#check-a-downloaded-archive).

**Pass:** every check in the script and the reboot comparison. Dropped
connections during a Caddy reload are counted under
[F-1](milestones/v0.3.13.md#f-1--connection-timing). A wrong page is a failure.

## C. Lose it and restore

1. Record every site, revision, page, database row, upload hash and the
   inventory counts. Shut machine 1 down and keep its disk until D.
2. Install machine 2 from the clean image with
   [`--non-interactive`](INSTALLATION.md#unattended-setup) and its own new
   recovery export. This tests the second installation method.
3. Follow [Run the private restore](BACKUP-RECOVERY.md#run-the-private-restore)
   exactly: decrypt on the Mac, send the archive and the first machine's key
   export over SSH, preview, review, confirm. Record the time.
4. Compare with step 1:
   - every site answers every recorded path the same way over HTTPS;
   - the database row and upload are identical, and both can be written;
   - revisions, release folders and history match;
   - inventory 28 passes `integrity_check` and `foreign_key_check`;
   - workers and schedulers are suspended, and no backup timer or deployment
     access was installed;
   - `keelstead doctor` passes.
5. Reboot machine 2 and repeat the page, database and `doctor` checks.
6. Change the folder of one restored site and roll it back. The restored
   server is usable, not only readable. Workers stay suspended, because
   [resuming them](BACKUP-RECOVERY.md#resume-suspended-workers) needs a public
   switch first.
7. Remove the decrypted archive from machine 2.

**Pass:** no difference except the ones the
[recovery guide](BACKUP-RECOVERY.md#run-the-private-restore) states.

## D. Record and remove

1. Write the results here: versions, hashes, times, every check, every
   deviation and anything corrected in the guides.
2. A reviewer who did not take part reads this guide, the evidence and the
   results. The owner then accepts or rejects the run.
3. With the owner's approval of the exact list, delete all test machines, the
   test keys and the image, and remove QEMU and only the packages it added.

## Stop rules

- Stop at the first unexpected result and keep the machine as it is. Do not
  repair by hand to get past a check.
- After a failed restore, use a new machine. Never remove the pending marker.
- A fault in a program stops v0.4.1 until it is fixed, released or explicitly
  accepted by the owner. A fault in a guide is corrected, and that step runs
  again on a clean machine.
- Never contact the VPS, use a public domain or push from this run.

## What this does not prove

- **Another provider.** Their Ubuntu image, firewall and network can differ.
  Repeat part A the next time a new server is needed for any reason. It does
  not hold up v0.4.
- **The installer on AMD64.** It last ran on complete AMD64 machines with
  v0.3.7. The programs passed on native AMD64 with v0.3.14.
- **Public activation, off-site transfer and resuming workers after a
  restore.** The first two stay on the
  [v0.3.14 list](milestones/v0.3.14.md#not-proven-yet). The third needs a public
  domain.
- **Heavy load.** These machines share the Mac with other work.

## Results

**24 December 2026. Parts A, B and C passed with the released v0.3.14.** The
installer, the site life cycle, the backup and the restore showed no program
fault that loses data or serves a wrong page. The run found seven smaller
points, [listed below](#findings).

| | Machine 1 | Machine 2 |
| --- | --- | --- |
| System | Ubuntu 24.04.5 ARM64, Linux 6.8.0-155, QEMU 11.2.0 | The same clean image |
| Installed by | `keelstead install` at a terminal | `--non-interactive` |
| Services | Docker 29.10.2, Caddy 2.11.9, PostgreSQL 16.16 | The same versions |

The package matched its published SHA-256 and all 13 payload checksums. The
image matched Ubuntu's checksum list, whose signature by
`D2EB44626FDDC30B513D5BB71A5D6C4C7DB87C81` is good.

### A. Installation

- The dry run changed no file, package or listener.
- The installation takes about half a minute. It was timed at 33 seconds on
  machine 4.
- The installer stopped with exit code 3. A wrong checksum was refused. The
  export decrypted on the Mac and its confirmation was accepted.
- A second installer run changed nothing and restarted nothing.
- After a reboot `doctor` passed and every service was running by itself. Only SSH listened beyond loopback.
- **Extra:** the network blocked Ubuntu's package server during the first
  attempt. The installer stopped with a clear error. A later run resumed at the
  same step, asked only for confirmation and finished.

### B. Use

- The inventory went 25, 26, 27, 28 with a verified backup before each of the
  last three steps. With the agent running, the step to 27 was refused until
  dispatch was paused, as designed.
- All six site types passed deployment, staging, folders, promotion and
  rollback. The four container types also passed killed migrations, restart, stop
  and start.
- An unrelated site answered 2,897 requests. None returned a wrong page. 17
  were dropped, each within 0.04 seconds of a Caddy reload
  ([F-1](milestones/v0.3.13.md#f-1--connection-timing)).
- After a reboot, the 42 recorded responses of the seven live sites, all
  inventory rows, the database row and the uploads were identical. One of the
  8 databases held a table. Each worker and scheduler started exactly once.
- The dashboard listed the seven sites, opened one of them and kept its session
  after a reload. Its certificate matched the printed fingerprint.
- The full backup, 3.7 MB with 15 environments, matched its receipt on the Mac
  and passed the off-server check.

### C. Restore

- The preview took under a second and listed the right recovery point, sites
  and revisions. **The restore took 3 seconds.**
- All 42 responses, revisions, release folders, the database row and every
  upload matched machine 1. The eight retired environments answered on neither
  machine. Inventory 28 passed both integrity checks.
- Four workers and four schedulers were recorded and suspended. No backup timer
  existed, and only the machine's own SSH key had access.
- The application's own login read the old row and added one. It could not drop
  the table. A new upload was written as UID 65532.
- After a reboot everything was identical, including the new row and file.
  Changing a folder, rolling it back and a new full backup worked.

Every other difference was traced to its column:

| Difference | Reason |
| --- | --- |
| Four active containers have a new container ID and port | Created again on the new server |
| All sites carry the new server ID, and the server its own identity and recipient | The replacement keeps its own identity |
| 17 secrets are encrypted again, and the server's own key check is new | The replacement has its own key |
| Workers, schedulers and their containers are absent. Eight suspended entries and a recovery marker for 15 environments exist. | Documented |
| Two more jobs | The new server's setup and the restore |
| Four entries about retired sites are missing from the inventory | The backup proves its own coverage after its snapshot, so an archive never contains its own proof. [Documented](BACKUP-RECOVERY.md). |

### Findings

| | Finding | Result |
| --- | --- | --- |
| 1 | **A new installation starts at inventory 1.** Node.js sites and release folders need four manual upgrades and three backups first. The installation guide named only the first. | Guide corrected. The owner approved the fix on 24 December 2026: [new servers start at the current version](milestones/fresh-install-inventory.md), and the whole-host restore accepts them. |
| 2 | The installation guide covered only building from source, not the release package. | Corrected |
| 3 | `keelstead agent status` fails if it runs right after the agent's first start. Recorded on machine 2, where it was ready 0.17 seconds later. Also seen on screen on machine 1, without a log. Not on machine 4. systemd reports the unit as started before its socket listens. | Guide corrected. A small program fix is possible. |
| 4 | `age` 1.4 creates keys of 1,959 characters. Keelstead accepts them at the terminal and in the settings file. | None needed |
| 5 | Ubuntu's default package address uses plain HTTP. A network that blocks it stops the installer safely. | None needed |
| 6 | Reloads still drop some connections, F-1. | Open, already planned |
| 7 | The dashboard counts only single-site backups (`environmentBackups` in `internal/host/management_reads.go`). Right after a verified full backup, a site without its own backup still showed **No backup yet** and **Needs attention**. | Works as coded, but misleading. For the dashboard list. |

The corrected guides were followed on two more clean machines up to inventory 28
and a registered Node.js site. Machine 4 repeated the dry run, installation,
second run and agent setup with every command and time logged. It also confirmed
the warning in the guide: the restore preview passed the target check on
inventory 1 and stopped at the next one, because no proxy test service ran there.
It was refused after the first upgrade and again on 28.

### Deviations

- **Package address.** The local network's web filter had an invalid license and
  refused all plain HTTP, also on the Mac. The machines used Ubuntu's official
  server over HTTPS, set at first boot. Package signatures were checked as
  usual.
- **Machine 1 was created twice.** The first one met the blocked network. Its
  package address was then changed by hand to try the resumed installation, so it
  was not kept untouched. The full service and package lists come from it. The
  second machine 1 has a shorter baseline, and machine 4 a full one.
- **Commands.** Only the output of parts A to C was kept, not every command.
  Machine 4 has both.
- **Inventory 26** was reached in a first run of the script, which then stopped
  at the refusal above. The script was changed to pause dispatch and continued
  from 26 on the same machine. The refusal is correct, so this was a fault in the
  test. That first step to 26 has no log on machine 1. Machines 3 and 4 have one.
- **The site script was edited, not only wrapped.** Its container and offline
  guards became a check of the machine name, and 26 left its upgrade loop.
- The dashboard check looked for the sites, one site page and page errors. It did
  not compare every state with the terminal.
- `c3-restore.txt` ends with two refusals. They come from `site worker php.test
  --list` and `site scheduler php.test --status`, which only accept a production
  site, not a recovery copy. The log does not show the commands.
- The site script prints "backup, verification and private restore" lines. The
  single-site restores were left out, so those lines prove nothing here.
- The deployment images are the lab's small synthetic programs, not real
  frameworks. Laravel ran in the
  [v0.3.14 labs](milestones/v0.3.14.md#clean-builds-and-lab-checks).
- The recorded scripts, output and screenshots are kept privately.

### D. Closing

The five test machines, the throwaway keys and the package and backup copies
were deleted on 24 December 2026 with the owner's approval. QEMU, its libraries
and the Ubuntu image stay until the installer decision in finding 1 is settled
and tested on clean machines.
