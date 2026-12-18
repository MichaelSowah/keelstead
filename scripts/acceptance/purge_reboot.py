#!/usr/bin/env python3
# Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
# SPDX-License-Identifier: AGPL-3.0-only
"""Compare a disposable lab's interrupted static purge across a real reboot."""

import argparse
import hashlib
import json
import sqlite3
import subprocess
import uuid
from pathlib import Path


def require(ok, message):
    if not ok:
        raise SystemExit(message)


def command(*args):
    return subprocess.check_output(args, text=True, timeout=15).strip()


def snapshot(target, archive):
    require(Path("/proc/1/comm").read_text().strip() == "systemd", "need systemd as PID 1")
    for service in ("docker", "caddy", "postgresql@16-main", "keelstead-agent"):
        require(command("systemctl", "is-active", service) == "active", service)
    command("keelstead", "site", "purge", target, "--status")
    path = Path("/var/lib/keelstead/keelstead.db")
    with sqlite3.connect(path.as_uri() + "?mode=ro", uri=True) as db:
        db.execute("PRAGMA query_only=ON")
        db.execute("BEGIN")
        require(db.execute("PRAGMA user_version").fetchone() == (27,), "expected inventory 27")
        intents = db.execute("""
            SELECT i.id, i.plan_sha256, i.retirement_job FROM purge_intents i
            JOIN archived_sites a ON a.site_id=i.environment_id AND a.job_id=i.retirement_job
            JOIN sites s ON s.id=i.environment_id AND s.type='static'
            WHERE i.environment_id=? AND i.archive_id=? AND i.waived=0
            AND NOT EXISTS(SELECT 1 FROM databases WHERE site_id=i.environment_id)
            AND NOT EXISTS(SELECT 1 FROM purge_completions WHERE environment_id=i.environment_id)
            """, (target, archive)).fetchall()
        require(len(intents) == 1, "expected one pending archive-backed static purge")
        op, plan, retirement = intents[0]
        require(str(uuid.UUID(op)) == op, "invalid operation")
        steps = db.execute("""
            SELECT ordinal,kind,identity_sha256,state FROM purge_resources
            WHERE operation_id=? ORDER BY ordinal""", (op,)).fetchall()
        events = db.execute("""
            SELECT sequence,phase,ordinal,archive_id,waived FROM purge_audit
            WHERE operation_id=? ORDER BY sequence""", (op,)).fetchall()
        require(events and all(row[3:] == (archive, 0) for row in events), "archive pin changed")
        require(any(kind == "static" and state == "verified" for _, kind, _, state in steps),
                "interrupt after isolation is verified")
        require(steps[-1][1] == "inventory" and steps[-1][3] == "planned", "finalization already started")
    held = Path("/srv/keelstead-public/.purge") / op / target
    require(held.is_dir() and not held.is_symlink(), "missing isolated tree")
    require(not (held.parents[2] / target).exists(), "original tree reappeared")
    entries = []
    for item in [held, *sorted(held.rglob("*"))]:
        stat = item.lstat()
        require(not item.is_symlink() and (item.is_file() or item.is_dir()), "unexpected entry")
        entries.append((str(item.relative_to(held)), stat.st_ino, stat.st_mode, stat.st_size,
                        stat.st_mtime_ns, stat.st_ctime_ns))
    require(len(entries) > 1, "interrupt before all held entries are gone")
    return {
        "boot": Path("/proc/sys/kernel/random/boot_id").read_text().strip(),
        "target": target, "archive": archive, "operation": op,
        "plan": plan, "retirement": retirement, "steps": len(steps),
        "verified": sum(row[3] == "verified" for row in steps),
        "entries": len(entries), "sequence": events[-1][0],
        "checkpoint": hashlib.sha256(json.dumps([steps, events, entries]).encode()).hexdigest(),
        "routes": hashlib.sha256(Path("/etc/caddy/Caddyfile").read_bytes()).hexdigest(),
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("target", type=uuid.UUID)
    parser.add_argument("archive", type=uuid.UUID)
    parser.add_argument("--compare", type=Path)
    args = parser.parse_args()
    current = snapshot(str(args.target), str(args.archive))
    if args.compare:
        previous = json.loads(args.compare.read_text())
        require(previous.get("boot") and previous["boot"] != current["boot"], "boot ID did not change")
        require(dict(previous, boot=current["boot"]) == current, "pending operation or routes changed")
    print(json.dumps(current, sort_keys=True))


if __name__ == "__main__":
    main()
