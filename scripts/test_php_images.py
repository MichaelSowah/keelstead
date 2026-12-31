# SPDX-License-Identifier: AGPL-3.0-only
# Runs packaging/php/images.py as the GitHub job does, with small images, a
# stand-in for Docker and a registry inside this program. Nothing leaves this
# computer. With TEST_REGISTRY, such as 127.0.0.1:5000, a real registry keeps
# the images, and this program only stands in front of it.
import base64
import gzip
import hashlib
import http.client
import http.server
import io
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import threading
import unittest
import urllib.parse
import uuid

ROOT = Path(__file__).resolve().parent.parent
SCRIPT = ROOT / "packaging/php/images.py"
SOURCE, REVISION = "https://github.com/example/panel", "c" * 40
VERSIONS = {"8.4": "8.4.29", "8.5": "8.5.14", "8.6": "8.6.1"}
INDEX = "application/vnd.oci.image.index.v1+json"
DOCKER = """#!/usr/bin/env python3
import os, shutil, sys
args = sys.argv[1:]
if args[0] == "image": print(os.environ["IMAGE_ID"])
if args[0] == "save": shutil.copy(os.environ["SAVED"], args[args.index("--output") + 1])
if args[0] == "run": print(os.environ["SAYS"], end="")
"""


def digest(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


class Registry(http.server.ThreadingHTTPServer):
    """Refuses to write without the login, sends downloads to another name of
    itself and can stop after some writes."""
    daemon_threads = True

    def __init__(self):
        super().__init__(("127.0.0.1", 0), Handler)
        self.blobs, self.manifests, self.hidden, self.left, self.writes, self.leaks = {}, {}, set(), None, [], 0
        self.upstream, self.lock = os.environ.get("TEST_REGISTRY"), threading.Lock()
        threading.Thread(target=self.serve_forever, daemon=True).start()

    def handle_error(self, request, address):
        pass


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def answer(self, code, data=b"", **headers):
        self.send_response(code)
        for k, v in headers.items():
            self.send_header(k.replace("_", "-"), v)
        if "Content_Length" not in headers:
            self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(data)

    def every(self):
        s, port = self.server, self.server.server_port
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        url = urllib.parse.urlsplit(self.path)
        said = self.headers.get("Authorization", "")
        if url.path == "/token":
            login = "Basic " + base64.b64encode(b"robot:secret").decode()
            if said not in ("", login):
                return self.answer(403)
            return self.answer(200, json.dumps({"token": "writer" if said else "reader"}).encode())
        if url.path.startswith("/elsewhere/"):
            s.leaks += bool(said)
            return self.forward("GET", url.path[len("/elsewhere"):], b"")
        writes = self.command not in ("GET", "HEAD")
        if said not in (["Bearer writer"] if writes else ["Bearer writer", "Bearer reader"]):
            return self.answer(401, WWW_Authenticate='Bearer realm="http://127.0.0.1:%d/token",service="test"' % port)
        if writes:
            with s.lock:
                if s.left == 0:
                    self.close_connection = True
                    return
                if s.left is not None:
                    s.left -= 1
            s.writes.append(url.path)
        if self.command == "GET" and "/blobs/" in url.path:
            return self.answer(307, Location="http://localhost:%d/elsewhere%s" % (port, url.path))
        self.forward(self.command, self.path, body)
    do_GET = do_HEAD = do_POST = do_PUT = every

    def forward(self, method, path, body):
        s = self.server
        name = path.rpartition("/")[2]
        if name in s.hidden:
            return self.answer(404)
        if s.upstream:
            c = http.client.HTTPConnection(s.upstream, timeout=60)
            c.request(method, path, body, {k: self.headers[k] for k in ("Accept", "Content-Type") if self.headers[k]})
            r = c.getresponse()
            headers = {k.replace("-", "_"): v for k, v in r.getheaders() if k in ("Content-Type", "Content-Length", "Docker-Content-Digest")}
            if r.getheader("Location"):
                headers["Location"] = r.getheader("Location").replace("http://" + s.upstream, "")
            data = r.read()
            c.close()
            return self.answer(r.status, data, **headers)
        url = urllib.parse.urlsplit(path)
        if method == "POST":
            return self.answer(202, Location="/v2/upload/%s?state=1" % uuid.uuid4())
        if url.path.startswith("/v2/upload/"):
            want = urllib.parse.parse_qs(url.query)["digest"][0]
            s.blobs[want] = body
            return self.answer(201 if digest(body) == want else 400)
        repository, kind = re.fullmatch(r"/v2/(.+)/(blobs|manifests)/[^/]+", url.path).groups()
        kept = s.blobs if kind == "blobs" else s.manifests
        key = name if kind == "blobs" else (repository, name)
        if method == "PUT":
            data = json.loads(body)
            parts = [(repository, m["digest"]) in s.manifests for m in data.get("manifests", [])]
            parts += [p["digest"] in s.blobs for p in [data[k] for k in ("config",) if k in data] + data.get("layers", [])]
            if not all(parts) or name.startswith("sha256:") and digest(body) != name:
                return self.answer(400, b"unknown part")
            s.manifests[repository, name] = s.manifests[repository, digest(body)] = body
            return self.answer(201)
        if key not in kept:
            return self.answer(404)
        self.answer(200, kept[key], Content_Length=str(len(kept[key])))


class PHPImages(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.base = Path(tempfile.mkdtemp())
        cls.addClassCleanup(shutil.rmtree, cls.base)
        (cls.base / "docker").write_text(DOCKER)
        (cls.base / "docker").chmod(0o755)
        for php in VERSIONS:
            for processor in "amd64", "arm64":
                r = cls.save(cls.base / "images" / ("php-%s-%s" % (php, processor)), php, processor)
                assert r.returncode == 0, r.stderr

    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.tmp)
        self.registry = Registry()
        self.addCleanup(self.registry.server_close)
        self.addCleanup(self.registry.shutdown)
        self.repository = "127.0.0.1:%d/team-%s/php" % (self.registry.server_port, uuid.uuid4().hex[:8])

    @classmethod
    def save(cls, folder, php="8.4", processor="amd64", content=b"php", env={}, **change):
        """An archive as Docker writes it: here one layer is packed and one not."""
        layers = [cls.layer(b"system " + php.encode()), cls.layer(content + processor.encode())]
        config = {"os": "linux", "architecture": processor, "created": "2026-12-28T07:35:21.9Z",
                  "config": {"Env": ["PATH=/bin", "PHP_VERSION=" + VERSIONS.get(php, "")],
                             "Labels": {"org.opencontainers.image." + k: v for k, v in (("source", SOURCE), ("revision", REVISION), ("licenses", "MIT"))}},
                  "rootfs": {"type": "layers", "diff_ids": [digest(d) for d in layers]}, **change}
        raw = json.dumps(config).encode()
        saved = cls.base / "saved.tar"
        with tarfile.open(saved, "w") as t:
            for name, data in ("manifest.json", json.dumps([{"Config": "config", "Layers": ["one", "two"]}]).encode()), \
                    ("config", raw), ("one", gzip.compress(layers[0])), ("two", layers[1]):
                entry = tarfile.TarInfo(name)
                entry.size = len(data)
                t.addfile(entry, io.BytesIO(data))
        return cls.script("save", php, folder, env={"DOCKER": str(cls.base / "docker"), "SAVED": str(saved), "IMAGE_ID": digest(raw), "SAYS": VERSIONS.get(php, ""), **env})

    @staticmethod
    def layer(data):
        out = io.BytesIO()
        with tarfile.open(fileobj=out, mode="w") as t:
            entry = tarfile.TarInfo("file")
            entry.size = len(data)
            t.addfile(entry, io.BytesIO(data))
        return out.getvalue()

    @staticmethod
    def script(*args, cwd=None, env={}):
        env = {"PATH": os.environ["PATH"], "SOURCE": SOURCE, "REVISION": REVISION, **env}
        return subprocess.run([sys.executable, "-I", str(SCRIPT), *map(str, args)], cwd=cwd, env=env, text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE)

    def copy(self):
        return Path(shutil.copytree(self.base / "images", self.tmp / uuid.uuid4().hex))

    def push(self, images=None, token="secret", **env):
        (self.tmp / "published.json").unlink(missing_ok=True)
        return self.script("push", self.repository, *sorted((images or self.base / "images").iterdir()), cwd=self.tmp,
                           env={"REGISTRY_USER": "robot", "REGISTRY_TOKEN": token, **env})

    def check(self):
        return self.script("check", "published.json", cwd=self.tmp)

    def ok(self, r):
        self.assertEqual(r.returncode, 0, r.stderr)
        return r.stdout

    def refused(self, r, *words):
        self.assertEqual(r.returncode, 1, r.stdout)
        self.assertNotIn("Traceback", r.stderr)
        for word in words:
            self.assertIn(word, r.stderr)

    def get(self, name, method="GET", data=None, kind=INDEX):
        c = http.client.HTTPConnection("127.0.0.1", self.registry.server_port)
        c.request(method, "/v2/%s/manifests/%s" % (self.repository.partition("/")[2], name), data,
                  {"Authorization": "Bearer writer", "Accept": INDEX + ", " + kind, "Content-Type": kind})
        r = c.getresponse()
        body = r.read()
        c.close()
        return body if r.status in (200, 201) else None

    def test_publish(self):
        self.ok(self.push())
        out = self.ok(self.check())
        for php, version in VERSIONS.items():
            fixed = self.get(version + "-20261228")
            self.assertEqual(self.get(php), fixed)
            self.assertEqual([m["platform"] for m in json.loads(fixed)["manifests"]], [{"os": "linux", "architecture": a} for a in ("amd64", "arm64")])
            self.assertIn('{PHP: "%s", Image: "%s@%s", Version: "%s", Built: "2026-12-28"' % (php, self.repository, digest(fixed), version), out)
        tags = {p.rpartition("/")[2] for p in self.registry.writes if "/manifests/" in p and "sha256:" not in p}
        self.assertEqual(tags, set(VERSIONS) | {v + "-20261228" for v in VERSIONS.values()})
        self.assertEqual(self.registry.leaks, 0)
        # Again, as when only the answer was lost.
        self.registry.writes.clear()
        self.ok(self.push())
        self.assertEqual([p for p in self.registry.writes if "/manifests/" not in p], [])
        self.assertEqual(self.ok(self.check()), out)

    def test_push_refuses_before_it_sends_anything(self):
        def record(folder, **change):
            path = folder / "image.json"
            path.write_text(json.dumps({**json.loads(path.read_text()), **change}))

        def wrong_sum(images):
            with open(images / "php-8.5-arm64/image.tar", "r+b") as f:
                f.seek(3000)
                f.write(b"x")

        def another_image(images):
            folder = images / "php-8.5-arm64"
            tested = json.loads((folder / "image.json").read_text())["id"]
            shutil.rmtree(folder)
            self.ok(self.save(folder, "8.5", "arm64", b"other"))
            record(folder, id=tested)

        def changed_layer(images):
            folder = images / "php-8.5-arm64"
            data = (folder / "image.tar").read_bytes()
            at = data.index(b"\x1f\x8b") + 30
            data = data[:at] + bytes([data[at] ^ 1]) + data[at + 1:]
            (folder / "image.tar").write_bytes(data)
            record(folder, sha256=digest(data)[7:])

        def another_commit(images):
            shutil.rmtree(images / "php-8.5-arm64")
            self.ok(self.save(images / "php-8.5-arm64", "8.5", "arm64", env={"REVISION": "d" * 40}, config={
                "Env": ["PHP_VERSION=8.5.14"], "Labels": {"org.opencontainers.image." + k: v for k, v in (("source", SOURCE), ("revision", "d" * 40), ("licenses", "MIT"))}}))

        for change, word in [
            (wrong_sum, "wrong SHA-256"), (another_image, "not the tested image"), (changed_layer, "a layer was changed"), (another_commit, "revision"),
            (lambda i: shutil.rmtree(i / "php-8.5-arm64"), "8.5 on arm64"),
            (lambda i: [shutil.rmtree(i / ("php-8.6-" + a)) for a in ("amd64", "arm64")], "8.6 on amd64"),
            (lambda i: shutil.copytree(i / "php-8.5-arm64", i / "twice"), "second image"),
            (lambda i: record(i / "php-8.5-arm64", processor="amd64"), "another processor"),
        ]:
            with self.subTest(word):
                images = self.copy()
                change(images)
                self.refused(self.push(images), word)
                self.assertEqual(self.registry.writes, [])
        self.refused(self.push(token="wrong"), "no access")
        self.assertEqual(self.registry.writes, [])

    def test_fixed_tag_never_moves(self):
        self.ok(self.push())
        before = [self.get(t) for t in ("8.4", "8.6", "8.6.1-20261228")]
        self.registry.writes.clear()
        images = self.copy()
        shutil.rmtree(images / "php-8.6-amd64")
        self.ok(self.save(images / "php-8.6-amd64", "8.6", "amd64", b"rebuilt"))
        self.refused(self.push(images), "8.6.1-20261228", "never moves")
        self.assertEqual(self.registry.writes, [])
        self.assertEqual([self.get(t) for t in ("8.4", "8.6", "8.6.1-20261228")], before)

    def test_registry_stops(self):
        self.ok(self.push())
        want, writes = (self.tmp / "published.json").read_text(), len(self.registry.writes)
        repository = self.repository
        for left in [*range(1, writes, 3), writes - 1]:
            with self.subTest(left):
                self.repository = repository.replace("/php", "/cut%d/php" % left)
                self.registry.left = left
                if not self.registry.upstream:
                    self.registry.blobs.clear()
                self.refused(self.push())
                self.assertFalse((self.tmp / "published.json").exists())
                self.registry.left = None
                for php, version in VERSIONS.items():
                    # The tag that people follow has a whole image, or there is none.
                    if self.get(php):
                        self.assertEqual(self.get(php), self.get(version + "-20261228"))
                        for m in json.loads(self.get(php))["manifests"]:
                            self.assertIsNotNone(self.get(m["digest"], kind=m["mediaType"]))
                self.ok(self.push())
                self.ok(self.check())
                self.assertEqual((self.tmp / "published.json").read_text(), want.replace(repository, self.repository))

    def test_check_refuses(self):
        self.ok(self.push())
        path = self.tmp / "published.json"
        good = path.read_text()
        entries = json.loads(good)
        image = lambda data: entries[1]["image"].partition("@")[0] + "@" + digest(data)
        index = json.loads(self.get("8.5"))
        amd, arm = index["manifests"]

        def with_index(tag, **change):
            data = json.dumps({**index, **change}).encode()
            self.assertIsNotNone(self.get(tag, "PUT", data))
            return {"image": image(data), "tag": tag}
        for change, word in [
            ({"ids": {**entries[1]["ids"], "arm64": "sha256:" + "0" * 64}}, "not the tested"),
            ({"revision": "d" * 40}, "revision"), ({"source": "https://example.org"}, "source"), ({"licenses": "GPL"}, "licenses"),
            ({"version": "8.5.15"}, "version"), ({"built": "2026-12-27"}, "build date"), ({"tag": "8.4"}, "another image"), ({"tag": "none"}, "404"),
            (with_index("one", manifests=[arm]), "exactly amd64 and arm64"),
            (with_index("three", manifests=[amd, arm, {**amd, "platform": {"os": "unknown", "architecture": "unknown"}}]), "exactly amd64 and arm64"),
            (with_index("same", manifests=[amd, amd]), "exactly amd64 and arm64"),
            (with_index("mixed", manifests=[{**arm, "platform": amd["platform"]}, {**amd, "platform": arm["platform"]}]), "not the tested"),
        ]:
            with self.subTest(change):
                path.write_text(json.dumps([entries[0], {**entries[1], **change}, entries[2]]))
                self.refused(self.check(), "PHP 8.5" if word != "404" else "/none", word)
        path.write_text(json.dumps(entries[:2]))
        self.refused(self.check(), "8.6")
        path.write_text(good)
        self.registry.hidden.add(json.loads(self.get(arm["digest"], kind=arm["mediaType"]))["layers"][0]["digest"])
        self.refused(self.check(), "is missing")

    def test_node(self):
        self.other("node", "Node.js", {"24": "24.24.0", "26": "26.15.1"}, "NODE_VERSION", 'Node: "%s"')

    def test_python(self):
        self.other("python", "Python", {"3.13": "3.13.18", "3.14": "3.14.11", "3.15": "3.15.3"}, "PYTHON_VERSION", 'Python: "%s"')

    def test_go(self):
        self.other("go", "Debian", {"13": "13.8"}, "DEBIAN_VERSION", "Go: true")

    def other(self, name, shown, versions, variable, field):
        """These images go the same way, and never as PHP or back."""
        images, kind = self.tmp / name, {"KIND": name}
        self.repository = self.repository.replace("/php", "/" + name)
        for node, version in versions.items():
            for processor in "amd64", "arm64":
                labels = {"org.opencontainers.image." + k: v for k, v in (("source", SOURCE), ("revision", REVISION), ("licenses", "MIT"))}
                config = {"Env": [variable + "=" + version], "Labels": labels}
                self.ok(self.save(images / ("%s-%s-%s" % (name, node, processor)), node, processor, name.encode(), {**kind, "SAYS": version}, config=config))
        self.refused(self.push(images), "images.py")
        self.refused(self.push(**kind), "images.py")
        place, self.repository = self.repository, self.repository.replace("/" + name, "/php")
        self.refused(self.push(images, **kind), "is not the place of the %s images" % shown)
        self.repository = place
        self.assertEqual(self.registry.writes, [])
        self.ok(self.push(images, **kind))
        out = self.ok(self.script("check", "published.json", cwd=self.tmp, env=kind))
        for node, version in versions.items():
            self.assertIn('{%s, Image: "%s@%s", Version: "%s", Built: "2026-12-28"' % (field % node if "%" in field else field, self.repository, digest(self.get(node)), version), out)
        self.refused(self.check(), "expected PHP")

    def test_save_refuses(self):
        for values, word in [
            ({"env": {"IMAGE_ID": "sha256:" + "0" * 64}}, "another image"), ({"env": {"SAYS": "8.4.30"}}, "8.4.30"), ({"env": {"SOURCE": ""}}, "source"),
            ({"os": "windows"}, "Linux"), ({"architecture": "riscv64"}, "processor"), ({"created": ""}, "built"), ({"config": {}}, "version"),
            ({"rootfs": {"diff_ids": [digest(b""), digest(b"")]}}, "a layer"), ({"rootfs": {"diff_ids": []}}, "too many"),
        ]:
            with self.subTest(values):
                self.refused(self.save(self.tmp / uuid.uuid4().hex, **values), word)


if __name__ == "__main__":
    unittest.main()
