# Closing the v0.3.7 private restore exception

**Recovery drill passed · 20 December 2026, 09:16–10:39 UTC.** Both VPS purge archives restored privately, each on its own fresh AMD64 guest emulated with QEMU on the operator's Mac, with their images pulled and the hello containers running. This closes the [one-run private restore exception](milestones/v0.3.7.md#private-restore-exception). See [Results](#results). Nothing in the drill touched the VPS or its live sites, apart from one approved read-only `docker inspect`. The plan below is kept as run. On 20 December 2026 the drill was briefly deferred to the end of v0.3 to avoid rental costs; once a local guest proved workable it moved back before the v0.3.9 live rehearsal.

## What is being proven

The v0.3.7 rehearsal verified both archives off-host but never completed a restore of either on the VPS's architecture with images pulled and the hello containers running.

| Archive | Backup ID | Ciphertext SHA-256 | Expected contents |
|---|---|---|---|
| Before removal | `41d09629-dfc8-44df-8c90-3d597a83c7af` | `2354894b81cb071e9ce53d002979e844782ab80f623ed56f6629a63826f0cbfa` | 58 environments, 521 members, coverage `1233309e…`, target `74c6b97b…` captured `a7ba5cbf…` |
| After removal | `427ce9cd-8547-43f7-aaa7-08b4a274fe2b` | `b9ca1177b7781bf7ef86c11b153139049151dee80cad8a5f56f6ea2a9c9cf5af` | 57 environments, 516 members, coverage `a30a5a6f…`, 34 captured, target absent |

Both come from server `2a0a7acd-12ad-4f80-aa4b-f0845127a691` at inventory 27 and queue 4. The ciphertexts, receipts and checksums are in the operator's private review folder from the v0.3.7 rehearsal.

**Program version.** Use the packaged **v0.3.7** AMD64 release (`ea3f83ab35b2813c8f3b918b8833903331b4d5d3444654cb19606e6a1ced577b`), the version that made the archives and the one the exception names. From v0.3.7 to the v0.3.8 package source, the restore path gained only a read-only query for the dashboard, and `backup verify` was renamed internally. The packaged v0.3.7 drill already proved the restore code end to end on ARM64.

## Results

Both restores passed on 20 December 2026. The reviewer accepted each preview before the operator confirmed it, then ran every check below read-only on the guest. Guests ran Ubuntu 24.04 `x86_64` under QEMU 11.2.0 with packaged v0.3.7 (`ea3f83ab…`, CLI `652df12a…`), Docker 29.10.2, Caddy 2.11.9 and PostgreSQL 16.16.

| | P1 · before removal | P2 · after removal |
|---|---|---|
| Backup | `41d09629-dfc8-44df-8c90-3d597a83c7af` | `427ce9cd-8547-43f7-aaa7-08b4a274fe2b` |
| Ciphertext SHA-256 | `2354894b…0cbfa` | `b9ca1177…cf5af` |
| Off-host check (P0) | 58 environments, 521 members, coverage `1233309e…`, 35 captured | 57 environments, 516 members, coverage `a30a5a6f…`, 34 captured, target absent |
| Guest server | `2b33ab7d-e03f-480a-9076-f3520d1fc491` | `6a1029c1-d941-499b-9efb-5b7cb8a22c9f` |
| Guest recovery export | `df0da828…`, confirmed | `55daea2b…`, confirmed |
| Recovery point | 2026-12-19 06:03:53 UTC | 2026-12-19 06:30:00 UTC |
| Recovery time (emulated) | 1 min 38 s | 1 min 46 s |
| Retired environments | 55 | 54 |
| Target `74c6b97b…` | Retired, release files and marker `retire-6ce2ab6a…` present | No site, environment, release or route records, no files, no container |

**Image retrieval.** Both guests pulled `docker.io/nginx/nginx-unprivileged@sha256:71d2ce6de87c7c4ead9f956db54d6002bf9eb4c60041ad49e4dc7c6fc659a2bc` as `linux/amd64`, the digest the VPS hello containers run. On each restore both hello containers started from it with no restarts.

**Checks passed on both guests:**

- `keelstead doctor` passed. `site list` showed the three active sites as `local-active` and healthy: `1e1b28bd-….restore.test` at revision 6, `hello.keelstead.test` at revision 10 (16 together) and `purge-ks037.keelstead.test` at revision 1.
- The replacement `50ed74a1…` served the exact `keep-6ce2ab6a…` bytes (`90eca21f…`) over loopback HTTPS, verified against the guest's Caddy local CA. Both hello sites returned `200` the same way.
- Inventory schema 27, `PRAGMA integrity_check` returned `ok` and `PRAGMA foreign_key_check` returned nothing. P2 kept all 1163 job rows.
- Workers and schedulers stayed suspended (7 suspended processes, no replicas or schedulers). No backup timers, deployment users or Keelstead SSH settings were installed.
- The VPS stayed unreachable from each guest and from its containers. `/root/host.tar` was removed after the checks.

**What remained of the target after removal (P2).** Its 4 job rows (create, private, activate and the deleting job `f97aaef5…`), 18 purge audit rows, one purge completion row and its coverage row under `41d09629`. This is the history the [v0.3.7 rehearsal](milestones/v0.3.7.md#removal-and-preservation) recorded after the purge.

**Captured counts.** The 35 and 34 captured entries are in each archive's own manifest, which P0 checked. An archive's own coverage rows are written after its snapshot, so the restored inventory holds the rows of earlier archives only: 34 from `post27` (`c50b1fc2`) after P1, and 34 from `post27` plus 35 from `purge-before` after P2. The P1 and P2 lists below now say this.

**Deviations and corrections, all recorded in the evidence:**

- The first guest 1 was installed with the wrong public recipient, a classic X25519 key from the rehearsal folder instead of the operator's post-quantum identity. Its export did not decrypt and was never confirmed. No archive was copied to it. The operator approved deleting it, and guest 1 was rebuilt with the recipient from `age-keygen -y`.
- Guests were reached as a `drill` user with `sudo` instead of root SSH. `sqlite3` was installed on each guest only to run the database checks.
- The reviewer's first whole-database scan for the target compared column names as text and matched nothing. It was rerun correctly, checked first against the replacement, and only the rerun counts.
- Both approved deviations below applied: the VPS stayed online, isolated from the guests, and guest internet access was open apart from the VPS block.

Evidence stays in the operator's private drill folder, outside the repository. Both guests and their recovery exports were destroyed after their checks.

## Roles

- **Operator.** Approves creating and destroying each guest, decrypts every archive and key export, types every confirmation, and keeps all key material. No key, password or confirmation token passes through the reviewer.
- **Reviewer.** Creates and deletes the local guests with the operator's approval, checks hashes and archives off-host, reads command output, and runs read-only checks on a guest only with the operator's approval for that gate. The reviewer never connects to the VPS without a separate approval for that exact command.

## P0 · Prepare (no server changes)

1. **Archives.** On the operator computer, check both ciphertexts against the table and against each `SHA256SUMS`. Run the packaged v0.3.7 `backup check` on each decrypted copy as in the rehearsal, and confirm the counts and coverage digests above. Delete the plaintext afterwards.
2. **Source key export.** The operator confirms privately that the VPS's host key export decrypts with its matching identity, as on 19 December. Keep it separate from both guests' exports. Stop if it is missing or fails.
3. **Image list.** Record the pinned image reference and digest of every active container site in the archives. Source: one read-only `docker inspect` of the running hello containers on the VPS, run by the operator or by the reviewer with approval for that exact command. Nothing else is read from the VPS.
4. **Two guests, one at a time.** Each guest is a fresh Ubuntu 24.04 **amd64** machine emulated by QEMU on the operator's Mac (see [Local guests](#local-guests)), with a new disk, a new SSH key and a new cloud-init identity, no sites and at least 20 GB of disk. Create the second guest only after the first is destroyed. Neither guest has a DNS record, and SSH is forwarded only to `127.0.0.1` on the Mac. Before any archive is copied in, a firewall rule inside the guest drops all traffic to the VPS address, and a test connection to the VPS must fail. Outbound access is otherwise open for package installation and image pulls; QEMU's user network cannot limit it by host.
5. **Install and initialize v0.3.7** on each guest per [installation](INSTALLATION.md). Verify the archive hash above first. Download and confirm each guest's own [recovery export](INSTALLATION.md#4-download-and-confirm-recovery), stored apart from the VPS export.
6. **Registry access.** On each guest, `docker pull` every digest from step 3 and confirm the platform is `linux/amd64`. Keep registry access through every later check, including after a reboot.

Stop before P1 if any step fails or anything is uncertain.

## Local guests

Set up on 20 December 2026 in `/Volumes/Apps/keelstead-drill`, readable only by the operator:

- **QEMU 11.2.0** from Homebrew, emulating `x86_64` with TCG (`-machine q35 -cpu max`), 4 CPUs and 4 GB of memory.
- **Base image** `ubuntu-24.04-server-cloudimg-amd64.img`, SHA-256 `ce8aacfc51dca2628edf87901336f21d0443bb9961d8523e727f33d76c2c77e2`, matching Ubuntu's `SHA256SUMS`. Each guest boots from its own copy-on-write disk on top of it, so the base image never changes.
- **Network** is QEMU user mode: the guest reaches out through the Mac, and only SSH is forwarded in, on `127.0.0.1`.
- A throwaway test guest booted as `x86_64` Ubuntu 24.04.5 in about 45 seconds, reached Docker's registry and was deleted.

Emulation is several times slower than real hardware. Record recovery times, but don't compare them with real servers. The drill proves that the archives restore and that their AMD64 images pull and run, not performance.

## P1 · Restore the before-removal archive on guest 1

Follow [Run the private restore](BACKUP-RECOVERY.md#run-the-private-restore) with `ID=41d09629-dfc8-44df-8c90-3d597a83c7af` and the VPS's key export. The operator runs the `--check` preview, reviews both server IDs, the environment count, names, revisions and storage, then types the confirmation. Record the recovery time.

Then check, recording each result:

- `keelstead doctor` passes and `keelstead site list` shows every expected site.
- **Target `74c6b97b…`** is retired, with its release, files and the marker `retire-6ce2ab6a-8dde-4b95-ae6e-09502a5531e7`.
- **Replacement `50ed74a1…`** is local-active at revision 1 and serves the exact `keep-6ce2ab6a…` bytes over loopback.
- **Both hello sites** run from the pinned digests in P0, answer over local HTTPS on their `SITE_UUID.restore.test` names, and keep all 16 revision records.
- Inventory is at schema 27, with `PRAGMA integrity_check` returning `ok` and `PRAGMA foreign_key_check` returning nothing. It records 55 retired environments. The 35 captured entries are in the archive's own manifest (P0); the restored inventory holds the 34 coverage rows of the earlier `post27` archive, because an archive's own coverage rows are written after its snapshot.
- Workers and schedulers are suspended. No backup timers or deployment access were installed.
- Afterwards, remove `/root/host.tar` from the guest.

## P2 · Restore the after-removal archive on guest 2

Repeat P1 on the second guest with `ID=427ce9cd-8547-43f7-aaa7-08b4a274fe2b`. Then check:

- Target `74c6b97b…` is absent: no site, environment, release or route records, no files and no container. Its job rows and the purge's own audit, completion and coverage rows remain as history.
- The 54 other retired environments, the replacement and both hello sites are intact, as in P1.
- Integrity and foreign key checks are clean, and deployment history is preserved.
- The guest restored 57 environments. The 34 captured entries are in the archive's own manifest (P0); the restored inventory also keeps the coverage rows of both earlier archives.
- Afterwards, remove `/root/host.tar` from the guest.

## P3 · Record and tear down

1. Record both restores in the v0.3.7 exception section and the v0.3.8 checklist. For each restore, include the backup ID, ciphertext hash, guest server ID, image digests pulled, recovery time and every check above.
2. Both guests hold real data. Once each guest's checks are recorded, stop it and delete its disk, seed image and SSH key; the operator then discards that guest's own recovery export. Keep the archives, the VPS key export and the evidence.
3. After both restores, remove the local setup with the operator's approval of the exact list: uninstall QEMU and only the Homebrew packages it added (recorded in `/Volumes/Apps/keelstead-drill/baseline`), delete the base image and the folder. Three packages QEMU upgraded (`jpeg-turbo`, `libyaml`, `xz`) stay at their newer versions.

## Stop rules

- Stop on any of the following:
  - an architecture mismatch;
  - a failed image pull;
  - a preview or restore error;
  - an active non-loopback origin;
  - a check that does not match the expected count.
- Keep a failed guest isolated, then destroy it. Retry only on a new guest. Never remove the pending marker to get past a check.
- **Guest network.** A guest can reach the internet through the Mac, not only the Ubuntu and Docker registries. The in-guest rule blocking the VPS, and a failed test connection to it, replace the registry-only limit. That deviation also needs the reviewer's approval in P0.
- **The VPS stays online.** [Backup recovery](BACKUP-RECOVERY.md#run-the-private-restore) asks for the source host to be offline during verification. This plan replaces that with guest isolation instead: no route to the VPS, no public names, suspended workers, and no timers. That deviation needs the reviewer's approval in P0.
- Never point `hello.keelstead.dev` or `hello.keelstead.test` at a guest, and never change the VPS.
