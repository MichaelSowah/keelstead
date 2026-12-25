# New installations at the current inventory

**Built and accepted by the owner · 24 December 2026.** The run on a clean AMD64 machine is still open. Closes
[finding 1](../ACCEPTANCE-v0.3.md#findings) of the v0.3 closing acceptance.

## The problem

Up to v0.3.14 a new server starts at inventory 1. Reaching version 28 takes four
commands in a fixed order and three full backups, on a server that has nothing
to back up yet. Until then the dashboard keeps Node.js sites and release
folders locked. Schema 29 would add one more step.

## The change

1. **`keelstead init` creates the current inventory directly.** An existing
   server is never changed. It keeps its version and the reviewed upgrade
   with a backup and a typed confirmation.
2. **The whole-host restore accepts an empty target at the current version.**
   It must change in the same release. Before, it accepted inventory 1 only, so
   a new server could no longer be a restore target.

## What "empty" means for the restore

Version 1 was a cheap way to say "nothing here yet". The new check says it
directly. It accepts version 1, or the current version when all of this holds:

- the layout matches the released fingerprint of that version;
- the only job is the completed `init`;
- the only stored secret is the host's own proof;
- every other table is empty. The check names none of them, so a table added
  later cannot be forgotten;
- no backup is stored on the server;
- the queue, if the agent has started, never held a job.

An operator account may already exist.

Every version between the two is still refused. The restore already replaces
the target's inventory with a copy of the source's, so the restored server has
the **source's** version. A backup from inventory 28 gives a server at 28. A
backup from below 22 gives 22, as before.

## Rules for building it

- Create the tables in the private new file, before it is published. A failure
  leaves no inventory, as today.
- The new file must have the same layout fingerprint as an upgraded one. Test
  both against each other, so the two ways can never drift apart.
- Write no upgrade entry into the audit. No upgrade happened and there is no
  backup to name. The recovery check must accept its absence.
- A server installed this way cannot run a release older than the one that
  created it. Say so in the installation guide. It never could have run one.

## Tests

All passed on ARM64 on 24 December 2026.

| Test | Expected |
| --- | --- |
| New installation | Current version. Node.js, folders and labels work at once |
| Second `init` on any existing server | Changes nothing, at every version from 1 |
| Restore of a backup from 16 and from 25 to 29 to a new server | Works, at the source's version, or 22 for the oldest |
| Restore to a server with one site, backup, job or secret, or an upgraded one | Refused before any change |
| Restore to a server at 1 | Works, as today |
| `init` killed at 60 moments on Ubuntu | Each run left 16 to 25 without an inventory and 35 to 44 with a complete one. A second `init` finished every one |

The labs restore a full backup with two sites to a new server, and run the whole
[one-form setup](v0.4.1-plan.md) on a new server. The other labs start as an
older server from [a frozen copy](../../internal/host/testdata/inventory-v1.sql)
of the first inventory.

| Two clean Ubuntu 24.04 ARM64 machines, real installer | Result |
| --- | --- |
| First installation | Inventory 29 on both, no upgrade and no backup |
| Installation repeated | Changed nothing |
| Agent started, no job | Healthy on both |
| Full backup of the first restored on the second | Both sites came back, and the page answered over HTTPS, also after a restart |
| Restore to either machine afterwards | Refused |

**Still open:** the same on a clean AMD64 machine.

## Size and place

Small: the creation step, one check in the restore, and the guides. It follows
Part 2 of [v0.4.1](v0.4.1-plan.md) in the same release and is a commit of its
own.
