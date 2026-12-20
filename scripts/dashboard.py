#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""Prepare the tagged build in a clean checkout."""
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
from urllib.parse import urlparse

ROOT = Path(__file__).resolve().parents[1]
OUTPUT = ROOT / "cmd/keelstead-api/dist"
IMAGE = "docker.io/library/node@sha256:11ddaf7ea968e78570a28877a08abb11492f64ddaeb30e583f352797c75294cf"
NPM = "11.17.0"
INTEGRITY = "PurxiZexEHDTE4SSaLI3ZrnbAGiZfeyUcQcxcP5D+hfytNAze/D1IzDuInTn9XVLIbAQUnQuSPXJx02LHjLvQw=="
PLATFORM = "linux/arm64"
BUILDER = {"image": IMAGE, "platform": PLATFORM, "node": "24.16.0", "npm": NPM}


def digest(data):
    return hashlib.sha256(data).hexdigest()


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT, text=True).strip()


def revision():
    if git("status", "--porcelain"):
        raise SystemExit("release requires a clean checkout")
    return git("rev-parse", "HEAD")


def manifest(directory, rev, source):
    files = {}
    for f in sorted(directory.rglob("*")):
        name = f.relative_to(directory).as_posix()
        if f.is_symlink():
            raise ValueError(name)
        if name in ("assets", "manifest.json"):
            continue
        if name != "index.html" and not re.fullmatch(r"assets/[\w-]+-[\w-]{8}\.(css|js|svg|woff2)", name, re.ASCII):
            raise ValueError(f"unexpected asset {name}")
        data = f.read_bytes()
        # Fonts are binary. Everything else must be UTF-8 text.
        text = "" if name.endswith(".woff2") else data.decode()
        if not data or "sourceMappingURL=" in text:
            raise ValueError(name)
        if name == "index.html":
            scripts = re.findall(r"<script\b[^>]*>.*?</script>", text, re.I | re.S)
            refs = re.findall(r'(?:src|href)="([^"]+)"', text)
            if (len(scripts) != 1 or not re.fullmatch(r'<script type="module" crossorigin src="/assets/[\w-]+\.js"></script>', scripts[0])
                    or re.search(r"<style|\son\w+\s*=", text, re.I)
                    or any(not re.fullmatch(r"/assets/[\w.-]+", r) or not (directory / r[1:]).is_file() for r in refs)):
                raise ValueError("unexpected shell HTML")
        if name.endswith(".css") and re.search(r"@import|url\(\s*['\"]?(?:https?:|//|data:)", text, re.I):
            raise ValueError("unexpected CSS dependency")
        if name.endswith(".js") and re.search(r"""(?:fetch|import)\(\s*["'`](?:https?:|//)""", text):
            raise ValueError("external request in bundle")
        files[name] = {"size": len(data), "sha256": digest(data)}
    if "index.html" not in files or len(files) < 3:
        raise ValueError("incomplete dashboard")
    info = {"revision": rev, "source": source, "builder": BUILDER, "files": files,
            "lock": digest((ROOT / "web/package-lock.json").read_bytes())}
    return (json.dumps(info, sort_keys=True, separators=(",", ":")) + "\n").encode()


def verify(rev):
    recorded = (OUTPUT / "manifest.json").read_bytes()
    if recorded != manifest(OUTPUT, rev, json.loads(recorded)["source"]):
        raise ValueError("stale dashboard, run scripts/dashboard.py")
    return recorded


def build_once(work, cache, rev, source):
    for name in git("ls-files", "web").splitlines():
        dest = work / Path(name).relative_to("web")
        dest.parent.mkdir(exist_ok=True, parents=True)
        shutil.copyfile(ROOT / name, dest)
    args = [os.getenv("CONTAINER_ENGINE", "podman"), "run", "--rm", "--platform", PLATFORM,
            "-v", f"{work}:/app", "-w", "/app"]
    subprocess.run([*args, "-v", f"{cache}:/cache", IMAGE, "sh", "-euc", f"""
        test "$(node -v)" = v{BUILDER['node']}
        npm pack npm@{NPM} --prefer-offline --cache=/cache --ignore-scripts --silent
        test "$(openssl dgst -sha512 -binary npm-{NPM}.tgz | openssl base64 -A)" = '{INTEGRITY}'
        tar xzf npm-{NPM}.tgz
        test "$(node package/bin/npm-cli.js -v)" = {NPM}
        node package/bin/npm-cli.js ci --ignore-scripts --cache=/cache --prefer-offline --no-audit --no-fund
        mv package node_modules/.builder
    """], check=True)
    stamp = git("show", "-s", "--format=%ct", rev)
    subprocess.run([*args, "--network=none", "-e", "LC_ALL=C", "-e", "TZ=UTC",
                    "-e", "SOURCE_DATE_EPOCH=" + stamp, "-e", "VITE_REVISION=" + rev,
                    "-e", "VITE_SOURCE=" + source, IMAGE, "node", "node_modules/.builder/bin/npm-cli.js",
                    "--ignore-scripts", "run", "build"], check=True)
    dist = work / "dist"
    if (dist / "manifest.json").exists():
        raise ValueError("unexpected generated manifest")
    return manifest(dist, rev, source)


def build():
    rev = revision()
    source = os.environ.get("KEELSTEAD_SOURCE", "https://github.com/MichaelSowah/keelstead/tree").rstrip("/") + "/" + rev
    url = urlparse(source)
    if url.scheme != "https" or not url.hostname or url.username or url.query or url.fragment:
        raise ValueError("expected an HTTPS source tree URL")
    cache = ROOT / "bin/dashboard-npm"
    cache.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp).resolve()
        encoded = build_once(root / "first", cache, rev, source)
        if encoded != build_once(root / "second", cache, rev, source):
            raise ValueError("clean dashboard builds differ")
        if revision() != rev:
            raise ValueError("source changed while building")
        if OUTPUT.exists():
            shutil.rmtree(OUTPUT)
        shutil.copytree(root / "first/dist", OUTPUT)
        (OUTPUT / "manifest.json").write_bytes(encoded)
        print(rev, "dashboard-sha256=" + digest(verify(rev)))


if __name__ == "__main__":
    build()
