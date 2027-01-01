#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""Package and verify Linux release archives. Never execute an input archive."""
import argparse
import gzip
import io
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tarfile
import tempfile
import urllib.request

sys.dont_write_bytecode = True
from dashboard import ROOT, digest, revision, verify

VERSION = "v0.8.1-rc.2"
# Pre-dashboard archives have one-line metadata. Only accept known, reviewed
# hashes for those builds. Current releases always require a dashboard.
LEGACY = json.loads(Path(__file__).with_name("legacy_packages.json").read_text())
BINS = ("keelstead", "keelstead-agent", "keelstead-api")
UNITS = ("keelstead-agent.service", "keelstead-api.service", "keelstead-password@.service",
         "keelstead-archive@.service", "keelstead-api.socket", "keelstead-password.socket", "keelstead-archive.socket",
         "keelstead-files@.service", "keelstead-files.socket", "keelstead-sftp.service",
         "keelstead-firewall-undo.service", "keelstead-firewall-undo.timer")
COMMON = {*BINS, *UNITS, "keelstead-api.sysusers", "keelstead-api.tmpfiles", "LICENSE", "REVISION", "composer.phar", "composer.LICENSE", "uv", "uv.LICENSE", "wp-cli.phar", "wp-cli.LICENSE"}
# The one place that names the Composer program. The agent has the same file.
COMPOSER = json.loads((ROOT / "internal/composer/program.json").read_text())
# The same for uv, which installs the packages of Python. It has one program for
# each processor.
UV = json.loads((ROOT / "internal/wheel/program.json").read_text())
# The same for WP-CLI, which manages WordPress.
WP_CLI = json.loads((ROOT / "internal/wordpress/program.json").read_text())


def require(ok, message):
    if not ok:
        raise ValueError(message)


def metadata(rev, manifest):
    require(re.fullmatch("[a-f0-9]{40}", rev), "invalid revision")
    if rev in LEGACY:
        require(manifest is None, "unexpected legacy manifest")
        return (rev + "\n").encode()
    require(manifest and json.loads(manifest)["revision"] == rev, "missing or stale manifest")
    return f"{rev}\ndashboard-sha256={digest(manifest)}\n".encode()


def pinned_file(name, program, path):
    """Return a pinned program that is one file, from a file or from its address."""
    if path:
        data = Path(path).read_bytes()
    else:
        with urllib.request.urlopen(program["address"], timeout=60) as response:
            data = response.read((16 << 20) + 1)
    require(digest(data) == program["sha256"], f"this is not {name} " + program["version"])
    return data


def composer(path):
    return pinned_file("Composer", COMPOSER, path)


def wp_cli(path):
    return pinned_file("WP-CLI", WP_CLI, path)


def uv(arch, path=None):
    """Return the pinned uv program, from its archive in a file or at its address."""
    pinned = UV[arch]
    if path:
        data = Path(path).read_bytes()
    else:
        with urllib.request.urlopen(pinned["address"], timeout=60) as response:
            data = response.read((64 << 20) + 1)
    require(digest(data) == pinned["sha256"], "this is not uv " + UV["version"])
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as tf:
        [item] = [i for i in tf if i.isfile() and i.name.endswith("/uv")]
        data = tf.extractfile(item).read()
    require(digest(data) == pinned["program"], "unexpected uv program")
    return data


def check(archive, arch, rev, expected):
    data = archive.read_bytes()
    require(digest(data) == expected, "archive checksum mismatch")
    names = COMMON | {"SHA256SUMS"}
    if rev in LEGACY:
        names -= {"composer.phar", "composer.LICENSE", "uv", "uv.LICENSE", "wp-cli.phar", "wp-cli.LICENSE", "keelstead-archive@.service", "keelstead-archive.socket",
                  "keelstead-files@.service", "keelstead-files.socket", "keelstead-sftp.service",
                  "keelstead-firewall-undo.service", "keelstead-firewall-undo.timer"}
        require(expected == LEGACY[rev].get(arch), "unknown legacy package")
    else:
        names.add("dashboard.json")
    files = {}
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as tf:
        for item in tf:
            require(item.isfile() and item.name in names and item.name not in files
                    and item.size <= 64 << 20, "unexpected archive member")
            files[item.name] = tf.extractfile(item).read()
    require(set(files) == names, "incomplete package")
    sums = files.pop("SHA256SUMS").decode().splitlines()
    require(sorted(sums) == sorted(f"{digest(b)}  {n}" for n, b in files.items()), "payload checksum mismatch")
    if "composer.phar" in names:
        require(digest(files["composer.phar"]) == COMPOSER["sha256"], "unexpected Composer program")
    if "uv" in names:
        require(digest(files["uv"]) == UV[arch]["program"], "unexpected uv program")
    if "wp-cli.phar" in names:
        require(digest(files["wp-cli.phar"]) == WP_CLI["sha256"], "unexpected WP-CLI program")
    manifest = files.get("dashboard.json")
    require(files["REVISION"] == metadata(rev, manifest), "REVISION mismatch")
    with tempfile.TemporaryDirectory() as tmp:
        for name in BINS:
            exe = Path(tmp) / name
            exe.write_bytes(files[name])
            info = subprocess.check_output(["go", "version", "-m", exe], text=True)
            for flag in ("GOOS=linux", "GOARCH=" + arch, "vcs.revision=" + rev, "vcs.modified=false"):
                require("\tbuild\t" + flag + "\n" in info, f"{name} metadata mismatch for {flag}")
            if manifest and name == "keelstead-api":
                require(manifest in files[name] and "\tbuild\t-tags=dashboard\n" in info,
                        "unbuilt or mismatched dashboard")
    print(archive.name, expected, files["REVISION"].decode().strip().replace("\n", " "))


def build(arch, program=None, python=None, wordpress=None):
    require(re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?", VERSION), "a development version is never packaged")
    rev = revision()
    raw = verify(rev)
    files = {"dashboard.json": raw, "REVISION": metadata(rev, raw), "LICENSE": (ROOT / "LICENSE").read_bytes()}
    files["composer.phar"] = composer(program)
    files["composer.LICENSE"] = (ROOT / "packaging/composer/LICENSE").read_bytes()
    files["uv"] = uv(arch, python)
    files["uv.LICENSE"] = (ROOT / "packaging/uv/LICENSE").read_bytes()
    files["wp-cli.phar"] = wp_cli(wordpress)
    files["wp-cli.LICENSE"] = (ROOT / "packaging/wp-cli/LICENSE").read_bytes()
    for unit in UNITS:
        files[unit] = (ROOT / "packaging/systemd" / unit).read_bytes()
    for kind in ("sysusers", "tmpfiles"):
        files["keelstead-api." + kind] = (ROOT / f"packaging/{kind}.d/keelstead-api.conf").read_bytes()
    with tempfile.TemporaryDirectory() as tmp:
        for name in BINS:
            flags = ["-tags", "dashboard"] if name == "keelstead-api" else []
            exe = Path(tmp) / name
            subprocess.run(["go", "build", "-buildvcs=true", "-trimpath", "-ldflags=-s -w",
                            *flags, "-o", exe, "./cmd/" + name], cwd=ROOT, check=True,
                           env=dict(os.environ, CGO_ENABLED="0", GOOS="linux", GOARCH=arch))
            files[name] = exe.read_bytes()
    require(revision() == rev and verify(rev) == raw, "inputs changed during build")
    files["SHA256SUMS"] = "".join(f"{digest(files[n])}  {n}\n" for n in sorted(files)).encode()
    dest = ROOT / "bin" / VERSION
    dest.mkdir(parents=True, exist_ok=True)
    archive = dest / f"keelstead-{VERSION}-linux-{arch}.tar.gz"
    with archive.open("wb") as output, gzip.GzipFile(filename="", fileobj=output, mode="wb", mtime=0) as zipped:
        with tarfile.open(fileobj=zipped, mode="w") as tf:
            for name, content in sorted(files.items()):
                info = tarfile.TarInfo(name)
                info.size = len(content)
                info.mode = 0o755 if name in (*BINS, "uv") else 0o644
                tf.addfile(info, io.BytesIO(content))
    checksum = digest(archive.read_bytes())
    check(archive, arch, rev, checksum)
    Path(str(archive) + ".sha256").write_text(f"{checksum}  {archive.name}\n")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("arch", choices=("amd64", "arm64"))
    sub = parser.add_subparsers(dest="action", required=True)
    maker = sub.add_parser("build")
    maker.add_argument("--composer", help="the pinned composer.phar, instead of downloading it")
    maker.add_argument("--uv", help="the pinned archive of uv for this processor, instead of downloading it")
    maker.add_argument("--wp-cli", help="the pinned wp-cli.phar, instead of downloading it")
    reader = sub.add_parser("verify")
    reader.add_argument("archive", type=Path)
    reader.add_argument("revision")
    reader.add_argument("sha256")
    args = parser.parse_args()
    if args.action == "build":
        build(args.arch, args.composer, args.uv, args.wp_cli)
    else:
        check(args.archive, args.arch, args.revision, args.sha256)
