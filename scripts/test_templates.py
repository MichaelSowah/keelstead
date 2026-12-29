# SPDX-License-Identifier: AGPL-3.0-only
# Runs templates/ci/build.sh and publish.sh as a developer does, with stand-ins
# for the container engine, Go, curl and jq. Nothing is built or pushed. macOS
# has an old bash that goes on after a failed [[ ]], so run it there too, or
# name another bash in TEST_BASH.
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent.parent
BASH = os.environ.get("TEST_BASH", "/bin/bash")
STAND_IN = """#!/usr/bin/env python3
import json, os, sys
name, args = os.path.basename(sys.argv[0]), sys.argv[1:]
with open(os.environ["CALLS"], "a") as f:
    print(name, *args, file=f)
if name == "docker":
    if args[0] == "run": print("box")
    if args[0] == "port": print(os.environ.get("BINDING", "127.0.0.1:32768"))
    if args[0] == "image": print("sha256:image")
    if args[0] == "exec" and "--version" in args: print("v26.15.1")
    if args[0] == "push": print("tag: digest: sha256:" + "a" * 64 + " size: 1")
if name == "curl": print(200, end="")
if name == "openssl": print("no checksum")
if name == "go" and args[0] == "build": open(args[args.index("-o") + 1], "w").close()
if name == "jq": print(json.load(open(args[2]))[args[1][1:]] if args[0] == "-er" else "{}")
"""


class Templates(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.tmp)
        self.repo, self.bin = self.tmp / "repo", self.tmp / "bin"
        self.bin.mkdir()
        for name in "docker", "curl", "go", "jq":
            self.stand_in(name)
        for folder in self.repo, self.repo / "apps/api":
            folder.mkdir(parents=True)
            for name in "package.json", "package-lock.json", "go.mod", "composer.lock":
                (folder / name).write_text("{}\n")
        git = ["git", "-C", str(self.repo), "-c", "user.name=test", "-c", "user.email=test@example.org", "-c", "commit.gpgsign=false"]
        for args in ["init", "-q"], ["add", "-A"], ["commit", "-qm", "test"]:
            subprocess.run(git + args, check=True)

    def stand_in(self, name):
        (self.bin / name).write_text(STAND_IN)
        (self.bin / name).chmod(0o755)

    def run_script(self, script, values):
        calls, receipt = self.tmp / "calls", self.tmp / "build.json"
        calls.write_text("")
        env = {"PATH": "%s:%s" % (self.bin, os.environ["PATH"]), "HOME": str(self.tmp), "CALLS": str(calls),
               "METADATA": str(receipt), "CA_BUNDLE": str(self.repo / "go.mod"), "TAG": "example.org/team/api:one"}
        env.update(values)
        r = subprocess.run([BASH, str(ROOT / "templates/ci" / script)], cwd=self.repo, text=True,
                           env={k: v for k, v in env.items() if v is not None}, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        return r, [line.split() for line in calls.read_text().splitlines()]

    def refused(self, script, values, *words):
        r, calls = self.run_script(script, values)
        self.assertEqual(r.returncode, 1, r.stderr)
        self.assertEqual(len(r.stderr.splitlines()), 1, r.stderr)
        for word in words:
            self.assertIn(word, r.stderr)
        return calls

    def test_build_refuses(self):
        for values, words in [
            ({"TAG": None}, ["TAG"]),
            ({"ARCH": "x86_64"}, ["ARCH", "amd64 or arm64", "'x86_64'"]),
            ({"PORT": "0"}, ["PORT", "1 to 65535", "'0'"]),
            ({"PORT": "65536"}, ["PORT", "1 to 65535", "'65536'"]),
            ({"PORT": "80/udp"}, ["PORT", "1 to 65535", "'80/udp'"]),
            ({"HEALTH": "health"}, ["HEALTH", "/health", "'health'"]),
            ({"HEALTH": "/up?full=1"}, ["HEALTH", "/health", "'/up?full=1'"]),
            ({"APP_DIR": "/srv/api"}, ["APP_DIR", "inside the repository", "'/srv/api'"]),
            ({"APP_DIR": "../api"}, ["APP_DIR", "inside the repository", "'../api'"]),
            ({"APP_DIR": "my api"}, ["APP_DIR", "inside the repository", "'my api'"]),
            ({"RUNTIME": "go", "GO_MAIN": "cmd/api"}, ["GO_MAIN", "./cmd/api", "'cmd/api'"]),
        ]:
            with self.subTest(values):
                self.assertEqual(self.refused("build.sh", values, *words), [])
                self.assertFalse((self.tmp / "build.json").exists())

    def test_build_refuses_a_lock_without_checksum(self):
        self.stand_in("openssl")
        calls = self.refused("build.sh", {}, "package-lock.json", "64", "'no'")
        self.assertEqual([c[0] for c in calls], ["openssl"])

    def test_build_removes_a_container_on_a_public_address(self):
        calls = self.refused("build.sh", {"BINDING": "0.0.0.0:32768"}, "127.0.0.1", "'0.0.0.0:32768'")
        self.assertEqual(calls[-1], ["docker", "rm", "-f", "box"])
        self.assertNotIn("curl", [c[0] for c in calls])
        self.assertFalse((self.tmp / "build.json").exists())

    def test_build_accepts(self):
        for values in [
            {}, {"ARCH": "arm64"}, {"PORT": "1"}, {"PORT": "65535"}, {"HEALTH": "/"}, {"HEALTH": "/api/v1/up_~-.x"},
            {"APP_DIR": "apps/api"}, {"APP_DIR": "apps/api/"}, {"APP_DIR": "./apps/api"},
            {"RUNTIME": "go"}, {"RUNTIME": "go", "GO_MAIN": "."}, {"RUNTIME": "php85"},
        ]:
            with self.subTest(values):
                r, calls = self.run_script("build.sh", values)
                self.assertEqual(r.returncode, 0, r.stderr)
                self.assertIn("build", [c[1] for c in calls if c[0] == "docker"])
                (self.tmp / "build.json").unlink()

    def test_publish_refuses(self):
        for built, tag, words in [
            ("example.org/team/api:one", None, ["TAG"]),
            ("example.org/team/api:one", "example.org/team/api:two", ["TAG", "example.org/team/api:one", "'example.org/team/api:two'"]),
            ("example", "example", ["example.org/team/api:build-1", "'example'"]),
            ("example.org/api@sha256:one", "example.org/api@sha256:one", ["example.org/team/api:build-1", "'example.org/api@sha256:one'"]),
        ]:
            with self.subTest(tag=tag, built=built):
                (self.tmp / "build.json").write_text(json.dumps({"tag": built, "id": "sha256:image"}))
                self.assertNotIn("docker", [c[0] for c in self.refused("publish.sh", {"TAG": tag}, *words)])

    def test_publish_accepts(self):
        for tag in "example.org/team/api:one", "example.org:5000/team/api:Build_1.2-3", "127.0.0.1:5015/api:php84-abc":
            with self.subTest(tag):
                (self.tmp / "build.json").write_text(json.dumps({"tag": tag, "id": "sha256:image"}))
                r, calls = self.run_script("publish.sh", {"TAG": tag})
                self.assertEqual((r.returncode, r.stdout), (0, tag.rsplit(":", 1)[0] + "@sha256:" + "a" * 64 + "\n"), r.stderr)
                self.assertIn(["docker", "push", tag], calls)


if __name__ == "__main__":
    unittest.main()
