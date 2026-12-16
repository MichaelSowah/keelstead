#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""Sample Linux host metrics and optional local HTTPS fixtures without a daemon."""
import argparse
import collections
import json
import math
from pathlib import Path
import re
import subprocess
import time


def sample():
    cpu = list(map(int, Path("/proc/stat").read_text().splitlines()[0].split()[1:9]))
    mem = {line.split(":")[0]: int(line.split()[1])
           for line in Path("/proc/meminfo").read_text().splitlines()}
    rss = collections.Counter()
    for path in Path("/proc").glob("[0-9]*/status"):
        try:
            status = path.read_text().splitlines()
            name = status[0].split()[-1]
            resident = next((int(x.split()[1]) for x in status if x.startswith("VmRSS:")), 0)
        except (OSError, ValueError):
            continue
        if name in {"dockerd", "containerd", "caddy", "frankenphp", "service", "php",
                    "keelstead", "postgres", "pg_dump", "registry"}:
            rss[name] += resident
    disks = [list(map(int, p.read_text().split())) for p in Path("/sys/block").glob("*/stat")
             if (p.parent / "device").exists()]
    return (sum(cpu), cpu[3]+cpu[4], mem["MemTotal"]-mem["MemAvailable"], rss,
            sum(x[2] for x in disks), sum(x[6] for x in disks))


def check(host):
    ca = "/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt"
    result = subprocess.run([
        "curl", "--noproxy", "*", "-s", "--max-time", "2", "--resolve",
        f"{host}:8443:127.0.0.1", "--cacert", ca, "-o", "/dev/null",
        "-w", "%{http_code} %{time_total}", f"https://{host}:8443/"
    ], capture_output=True, text=True, check=False)
    if result.returncode or not result.stdout.startswith("200 "):
        return None
    return 1000 * float(result.stdout.split()[1])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--seconds", type=int, choices=range(1, 301), metavar="1..300", default=30)
    parser.add_argument("sites", nargs="*", help="local .test hostnames with a read-only GET /")
    args = parser.parse_args()
    if any(not re.fullmatch(r"[a-z0-9.-]+\.test", x) for x in args.sites):
        parser.error("only local .test routes are supported")
    start = time.monotonic()
    first = sample()
    peak = first[2]
    rss = first[3].copy()
    latency = []
    errors = collections.Counter()
    while time.monotonic()-start < args.seconds:
        tick = time.monotonic()
        for host in args.sites:
            ms = check(host)
            if ms is None:
                errors[host] += 1
            else:
                latency.append(ms)
        snap = sample()
        rss |= snap[3]
        peak = max(peak, snap[2])
        time.sleep(max(0, .25-(time.monotonic()-tick)))
    last = sample()
    latency.sort()
    print(json.dumps({
        "seconds": round(time.monotonic()-start, 2),
        "successful_requests": len(latency), "errors": dict(errors),
        "p95_ms": round(latency[math.ceil(.95*len(latency))-1], 2) if latency else None,
        "cpu_percent": round(100*(1-(last[1]-first[1])/max(1, last[0]-first[0])), 2),
        "host_peak_mib": round(peak/1024, 1),
        "peak_rss_mib_by_process_name": {k: round(v/1024, 1) for k, v in rss.items()},
        "read_mib": round((last[4]-first[4])/2048, 2),
        "write_mib": round((last[5]-first[5])/2048, 2)
    }, sort_keys=True))
    return int(bool(errors))


if __name__ == "__main__":
    raise SystemExit(main())
