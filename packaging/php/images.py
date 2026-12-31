#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
# Publishes Keelstead's own images. The workflows php-images.yml, node-images.yml,
# python-images.yml and go-image.yml in .github/workflows run all of it. Only the
# last command is also for people:
#   images.py save VERSION FOLDER           puts the image that build.sh has just
#                                           tested into a new folder
#   images.py push REPOSITORY FOLDER...     publishes all of these folders. It
#                                           needs no Docker and runs no image
#   images.py check published.json          compares what push published with the
#                                           registry. It changes nothing
# SOURCE and REVISION name the repository and its commit. REGISTRY_USER and
# REGISTRY_TOKEN are the login of the registry. check needs none for a public
# image. KIND is node, python or go; without it the images are for PHP.
import base64
import gzip
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request

# What differs between them. Ask prints the exact version inside an image. That
# of the image for Go is the version of Debian, because it has no Go.
KINDS = {
    "php": {"name": "PHP", "versions": ["8.4", "8.5", "8.6"], "variable": "PHP_VERSION", "field": "PHP", "list": "phpImages", "ask": ["php", "-r", "echo PHP_VERSION;"]},
    "node": {"name": "Node.js", "versions": ["24", "26"], "variable": "NODE_VERSION", "field": "Node", "list": "nodeImages", "ask": ["node", "-p", "process.versions.node"]},
    "python": {"name": "Python", "versions": ["3.13", "3.14", "3.15"], "variable": "PYTHON_VERSION", "field": "Python", "list": "pythonImages", "ask": ["python3", "-c", "import platform; print(platform.python_version())"]},
    "go": {"name": "Debian", "versions": ["13"], "variable": "DEBIAN_VERSION", "field": "", "list": "goImages", "ask": ["cat", "/etc/debian_version"]},
}
KIND = os.environ.get("KIND") or "php"
OWN = KINDS[KIND]
NAME, VERSIONS = OWN["name"], OWN["versions"]
PROCESSORS = ["amd64", "arm64"]
INDEX = "application/vnd.oci.image.index.v1+json"
MANIFEST = "application/vnd.oci.image.manifest.v1+json"
CONFIG = "application/vnd.oci.image.config.v1+json"
LAYER = "application/vnd.oci.image.layer.v1.tar+gzip"
LABEL = "org.opencontainers.image."
BLOCK = 1 << 20


class Refused(Exception):
    pass


def digest(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def sums(stream, out=None):
    """The digest and size of a stream, which is copied to out."""
    h, size = hashlib.sha256(), 0
    while True:
        data = stream.read(BLOCK)
        if not data:
            return "sha256:" + h.hexdigest(), size
        h.update(data)
        size += len(data)
        if out:
            out.write(data)


def compact(value):
    return json.dumps(value, separators=(",", ":"), sort_keys=True).encode()


def facts(config):
    """What the configuration of an image says. Its digest is the image ID."""
    settings = config.get("config") or {}
    labels = settings.get("Labels") or {}
    values = dict(v.split("=", 1) for v in settings.get("Env") or [])
    out = {"processor": config.get("architecture"), "version": values.get(OWN["variable"], ""), "built": config.get("created", "")[:10],
           "source": labels.get(LABEL + "source", ""), "revision": labels.get(LABEL + "revision", ""), "licenses": labels.get(LABEL + "licenses", "")}
    for name, pattern in ("processor", "amd64|arm64"), ("version", r"\d+\.\d+" if KIND == "go" else r"\d+\.\d+\.\d+"), ("built", r"\d{4}-\d\d-\d\d"), \
            ("source", r"https://\S+"), ("revision", "[0-9a-f]{40}"), ("licenses", r"\S.*"):
        if not re.fullmatch(pattern, out[name] or ""):
            raise Refused("the image has a wrong %s: %r" % (name, out[name]))
    if config.get("os") != "linux":
        raise Refused("the image is not for Linux")
    return out


def expected(found):
    for name in "source", "revision":
        want = os.environ.get(name.upper(), "")
        if found[name] != want:
            raise Refused("the image has the %s %r, not %r" % (name, found[name], want))


# save

def docker(*args):
    return subprocess.run([os.environ.get("DOCKER", "docker"), *args], check=True, stdout=subprocess.PIPE, text=True).stdout.strip()


def save(release, folder):
    name = "keelstead-%s:%s" % (KIND, release)
    ident = docker("image", "inspect", "--format", "{{.Id}}", name)
    folder = Path(folder)
    folder.mkdir(parents=True)
    with tempfile.TemporaryDirectory(dir=folder.parent) as tmp:
        tmp = Path(tmp)
        docker("save", "--output", str(tmp / "saved.tar"), ident)
        with tarfile.open(tmp / "saved.tar") as saved:
            read = lambda path: saved.extractfile(path).read()
            [entry] = json.loads(read("manifest.json"))
            raw = read(entry["Config"])
            # The ID of an image is the digest of its configuration, or of its
            # manifest where Docker keeps images in containerd.
            known = [digest(raw)]
            if "index.json" in saved.getnames():
                known += [m["digest"] for m in json.loads(read("index.json"))["manifests"]]
            if "sha256:" + ident.replace("sha256:", "") not in known:
                raise Refused("Docker saved another image than " + ident)
            config = json.loads(raw)
            found = facts(config)
            expected(found)
            if not found["version"].startswith(release + "."):
                raise Refused("the image has %s %s" % (NAME, found["version"]))
            said = docker("run", "--rm", "--pull=never", "--network", "none", "--entrypoint", OWN["ask"][0], ident, *OWN["ask"][1:])
            if said != found["version"]:
                raise Refused("the image says %s and has %s %s" % (found["version"], NAME, said))
            blobs = tmp / "blobs/sha256"
            blobs.mkdir(parents=True)
            layers = []
            if len(entry["Layers"]) != len(config["rootfs"]["diff_ids"]):
                raise Refused("the saved image has a layer too many or too few")
            for path, want in zip(entry["Layers"], config["rootfs"]["diff_ids"]):
                with saved.extractfile(path) as f:
                    packed = f.read(2) == b"\x1f\x8b"
                    f.seek(0)
                    with open(tmp / "layer", "wb") as out:
                        if packed:
                            shutil.copyfileobj(f, out, BLOCK)
                        else:
                            with gzip.GzipFile("", "wb", 6, out, mtime=0) as z:
                                shutil.copyfileobj(f, z, BLOCK)
                with open(tmp / "layer", "rb") as f:
                    got, size = sums(f)
                with gzip.open(tmp / "layer") as f:
                    if sums(f)[0] != want:
                        raise Refused("a layer of the saved image is not the one of its ID")
                (tmp / "layer").rename(blobs / got[7:])
                layers.append({"mediaType": LAYER, "digest": got, "size": size})
        manifest = compact({"schemaVersion": 2, "mediaType": MANIFEST, "config": {"mediaType": CONFIG, "digest": digest(raw), "size": len(raw)}, "layers": layers})
        for data in raw, manifest:
            (blobs / digest(data)[7:]).write_bytes(data)
        (tmp / "oci-layout").write_text('{"imageLayoutVersion":"1.0.0"}')
        (tmp / "index.json").write_bytes(compact({"schemaVersion": 2, "manifests": [{"mediaType": MANIFEST, "digest": digest(manifest), "size": len(manifest)}]}))
        with tarfile.open(folder / "image.tar", "w") as t:
            for part in "oci-layout", "index.json", "blobs":
                t.add(tmp / part, part)
    with open(folder / "image.tar", "rb") as f:
        total, size = sums(f)
    record = {KIND: release, "processor": found["processor"], "id": digest(raw), "sha256": total[7:]}
    (folder / "image.json").write_text(json.dumps(record, indent=1) + "\n")
    print("%s %s: %s, %d MiB" % (name, found["processor"], digest(raw), size >> 20))


# push

class Saved:
    """A folder that save made. Every byte of it is checked."""

    def __init__(self, folder):
        record = json.loads((Path(folder) / "image.json").read_text())
        self.release, self.id = record[KIND], record["id"]
        self.path = Path(folder) / "image.tar"
        with open(self.path, "rb") as f:
            if sums(f)[0] != "sha256:" + record["sha256"]:
                raise Refused("%s: wrong SHA-256 of image.tar" % folder)
        with tarfile.open(self.path) as self.tar:
            [top] = json.loads(self.read("index.json"))["manifests"]
            self.manifest = self.blob(top["digest"])
            self.digest, self.parts = top["digest"], json.loads(self.manifest)
            if self.parts["config"]["digest"] != self.id:
                raise Refused("%s: this is not the tested image %s" % (folder, self.id))
            config = json.loads(self.blob(self.id))
            self.facts = facts(config)
            expected(self.facts)
            if self.facts["processor"] != record["processor"] or not self.facts["version"].startswith(self.release + "."):
                raise Refused("%s: the image is for another processor or %s version" % (folder, NAME))
            layers = self.parts["layers"]
            if len(layers) != len(config["rootfs"]["diff_ids"]):
                raise Refused("%s: a layer too many or too few" % folder)
            for layer, want in zip(layers, config["rootfs"]["diff_ids"]):
                with self.open(layer["digest"]) as f:
                    if sums(f) != (layer["digest"], layer["size"]):
                        raise Refused("%s: a layer was changed" % folder)
                    f.seek(0)
                    with gzip.open(f) as z:
                        if sums(z)[0] != want:
                            raise Refused("%s: a layer is not of this image" % folder)
        self.variant = {"variant": config["variant"]} if config.get("variant") else {}

    def open(self, name):
        return self.tar.extractfile("blobs/sha256/" + name[7:])

    def read(self, path):
        return self.tar.extractfile(path).read()

    def blob(self, name):
        data = self.read("blobs/sha256/" + name[7:])
        if digest(data) != name:
            raise Refused("%s: a part was changed" % self.path)
        return data


class Registry:
    def __init__(self, repository):
        found = re.fullmatch(r"([a-z0-9.-]+(?::\d+)?)/([a-z0-9]+(?:[._/-]+[a-z0-9]+)*)", repository)
        if not found:
            raise Refused("the repository must look like ghcr.io/example/php, not %r" % repository)
        self.host, self.name = found.groups()
        self.base = "%s://%s" % ("http" if self.host.startswith("127.0.0.1:") else "https", self.host)
        self.user, self.token = os.environ.get("REGISTRY_USER", ""), os.environ.get("REGISTRY_TOKEN", "")
        self.bearer = ""

    def ours(self, url):
        """The login and the images go to the registry and nowhere else."""
        url = urllib.parse.urljoin(self.base, url)
        if not url.startswith(self.base + "/"):
            raise Refused("the registry sends us to another address")
        return url

    def login(self, challenge):
        fields = dict(re.findall(r'(\w+)="([^"]*)"', challenge))
        if not challenge.lower().startswith("bearer ") or "realm" not in fields:
            raise Refused("the registry wants a login of an unknown kind")
        query = {"service": fields.get("service", self.host), "scope": "repository:%s:%s" % (self.name, "pull,push" if self.token else "pull")}
        req = urllib.request.Request(self.ours(fields["realm"]) + "?" + urllib.parse.urlencode(query))
        if self.token:
            req.add_unredirected_header("Authorization", "Basic " + base64.b64encode(("%s:%s" % (self.user, self.token)).encode()).decode())
        try:
            with urllib.request.urlopen(req, timeout=60) as r:
                data = json.load(r)
        except urllib.error.HTTPError as e:
            raise Refused("no access to %s/%s (%d): it does not exist, is private or the login is wrong" % (self.host, self.name, e.code))
        self.bearer = data.get("token") or data["access_token"]

    def call(self, method, path, body=None, size=0, kind="", missing=False):
        """Body is a function that opens it, because it may be sent twice."""
        for again in True, False:
            data = body() if body else None
            req = urllib.request.Request(self.ours(path), data=data, method=method)
            if body:
                req.add_header("Content-Type", kind or "application/octet-stream")
                req.add_header("Content-Length", str(size))
            else:
                req.add_header("Accept", ", ".join([INDEX, MANIFEST]))
            # A download can lead to another host, which must not see it.
            if self.bearer:
                req.add_unredirected_header("Authorization", "Bearer " + self.bearer)
            try:
                with urllib.request.urlopen(req, timeout=600) as r:
                    return r.headers, r.read() if method == "GET" else b""
            except urllib.error.HTTPError as e:
                if e.code == 401 and again:
                    self.login(e.headers.get("WWW-Authenticate", ""))
                elif e.code == 404 and missing:
                    return None, b""
                else:
                    raise Refused("%s %s%s: %d %s" % (method, self.host, urllib.parse.urlsplit(req.full_url).path, e.code, e.read(300).decode(errors="replace")))

    def manifest(self, name, missing=False):
        headers, data = self.call("GET", "/v2/%s/manifests/%s" % (self.name, name), missing=missing)
        if headers is None:
            return None
        if name.startswith("sha256:") and digest(data) != name:
            raise Refused("the registry answers %s with something else" % name)
        return data

    def put_manifest(self, name, kind, data):
        self.call("PUT", "/v2/%s/manifests/%s" % (self.name, name), lambda: data, len(data), kind)

    def size(self, name):
        headers, _ = self.call("HEAD", "/v2/%s/blobs/%s" % (self.name, name), missing=True)
        return None if headers is None else int(headers.get("Content-Length", -1))

    def put_blob(self, part, body):
        for wait in 5, 20, 0:
            try:
                if self.size(part["digest"]) == part["size"]:
                    return
                headers, _ = self.call("POST", "/v2/%s/blobs/uploads/" % self.name, lambda: b"")
                to = self.ours(headers["Location"])
                self.call("PUT", to + ("&" if "?" in to else "?") + "digest=" + part["digest"], body, part["size"])
                return
            except (OSError, http.client.HTTPException, Refused) as e:
                if not wait:
                    raise
                print("trying again:", e, file=sys.stderr)
                time.sleep(wait if self.base.startswith("https") else 0)


def index(pair):
    first = pair[0].facts
    return compact({
        "schemaVersion": 2, "mediaType": INDEX,
        "manifests": [{"mediaType": MANIFEST, "digest": s.digest, "size": len(s.manifest),
                       "platform": {"os": "linux", "architecture": s.facts["processor"], **s.variant}} for s in pair],
        "annotations": {LABEL + name: first[name] for name in ("source", "revision", "licenses")}})


def push(repository, folders):
    if repository.rpartition("/")[2] != KIND:
        raise Refused("%s is not the place of the %s images, which ends in /%s" % (repository, NAME, KIND))
    registry = Registry(repository)
    saved = {}
    for folder in folders:
        s = Saved(folder)
        if saved.setdefault((s.release, s.facts["processor"]), s) is not s:
            raise Refused("%s: a second image for %s %s on %s" % (folder, NAME, s.release, s.facts["processor"]))
    wanted = [(p, a) for p in VERSIONS for a in PROCESSORS]
    if sorted(saved) != sorted(wanted):
        raise Refused("expected one image for each of: %s" % ", ".join("%s on %s" % w for w in wanted))
    entries = []
    for release in VERSIONS:
        pair = [saved[release, a] for a in PROCESSORS]
        if len({(s.facts["version"], s.facts["licenses"]) for s in pair}) != 1:
            raise Refused("the two images for %s %s are not the same version" % (NAME, release))
        built, version = max(s.facts["built"] for s in pair), pair[0].facts["version"]
        entry = {KIND: release, "version": version, "built": built, "tag": "%s-%s" % (version, built.replace("-", "")),
                 "image": "%s@%s" % (repository, digest(index(pair))), "ids": {s.facts["processor"]: s.id for s in pair},
                 "source": pair[0].facts["source"], "revision": pair[0].facts["revision"], "licenses": pair[0].facts["licenses"]}
        # Before anything is sent. The same content is the rest of a run that
        # was cut off.
        there = registry.manifest(entry["tag"], missing=True)
        if there is not None and there != index(pair):
            raise Refused("%s:%s exists already with another image. This tag never moves. Images that are built on another day get another tag" % (repository, entry["tag"]))
        entries.append((entry, pair))
    for entry, pair in entries:
        for s in pair:
            with tarfile.open(s.path) as s.tar:
                for part in {p["digest"]: p for p in [s.parts["config"], *s.parts["layers"]]}.values():
                    registry.put_blob(part, lambda: s.open(part["digest"]))
            registry.put_manifest(s.digest, MANIFEST, s.manifest)
        data = index(pair)
        registry.put_manifest(entry["tag"], INDEX, data)
        compare(registry, entry)
        # People follow this tag, so it moves last and only to a whole image.
        registry.put_manifest(entry[KIND], INDEX, data)
        print("published %s:%s" % (repository, entry["tag"]), flush=True)
    Path("published.json").write_text(json.dumps([e for e, _ in entries], indent=1) + "\n")


# check

def compare(registry, entry):
    where = "%s %s: " % (NAME, entry[KIND])
    name = entry["image"].partition("@")[2]
    if registry.manifest(entry["tag"]) != registry.manifest(name):
        raise Refused(where + "the tag %s has another image" % entry["tag"])
    found = json.loads(registry.manifest(name))
    parts = {"%s/%s" % (m["platform"]["os"], m["platform"]["architecture"]): m["digest"] for m in found.get("manifests", [])}
    if found.get("mediaType") != INDEX or len(found["manifests"]) != 2 or set(parts) != {"linux/" + a for a in PROCESSORS}:
        raise Refused(where + "expected exactly amd64 and arm64, not %s" % ", ".join(sorted(parts)))
    built = []
    for processor in PROCESSORS:
        where = "%s %s on %s: " % (NAME, entry[KIND], processor)
        manifest = json.loads(registry.manifest(parts["linux/" + processor]))
        ident = manifest["config"]["digest"]
        if ident != entry["ids"][processor]:
            raise Refused(where + "the image ID is %s, not the tested %s" % (ident, entry["ids"][processor]))
        _, raw = registry.call("GET", "/v2/%s/blobs/%s" % (registry.name, ident))
        if digest(raw) != ident:
            raise Refused(where + "the configuration is not the one of its ID")
        said = facts(json.loads(raw))
        if said["processor"] != processor:
            raise Refused(where + "the image is for " + said["processor"])
        for part in "version", "source", "revision", "licenses":
            if said[part] != entry[part]:
                raise Refused(where + "the %s is %r, not %r" % (part, said[part], entry[part]))
        built.append(said["built"])
        for layer in manifest["layers"]:
            if registry.size(layer["digest"]) != layer["size"]:
                raise Refused(where + "the layer %s is missing" % layer["digest"])
    if max(built) != entry["built"] or not entry["version"].startswith(entry[KIND] + "."):
        raise Refused(where + "wrong build date or %s version" % NAME)


def check(path):
    entries = json.loads(Path(path).read_text())
    if [e.get(KIND) for e in entries] != VERSIONS:
        raise Refused("expected %s %s" % (NAME, ", ".join(VERSIONS)))
    for entry in entries:
        compare(Registry(entry["image"].partition("@")[0]), entry)
    abi = KIND in ("node", "python")
    lines = ["Checked. For %s in internal/engine/images.go, each with the %s that is there:" % (OWN["list"], "Support and ABI" if abi else "Support"), ""]
    lines += ['\t{%s, Image: "%s", Version: "%s", Built: "%s", Support: %s},' % ('%s: "%s"' % (OWN["field"], e[KIND]) if OWN["field"] else "Go: true", e["image"], e["version"], e["built"], ", ABI: " if abi else "") for e in entries]
    print("\n".join(lines))
    if os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as f:
            f.write("\n".join([*lines[:2], "```go", *lines[2:], "```", ""]))


def main(args):
    if len(args) == 3 and args[0] == "save" and args[1] in VERSIONS:
        save(*args[1:])
    elif len(args) > 2 and args[0] == "push":
        push(args[1], args[2:])
    elif len(args) == 2 and args[0] == "check":
        check(args[1])
    else:
        raise Refused("usage: images.py save VERSION FOLDER | push REPOSITORY FOLDER... | check published.json")


if __name__ == "__main__":
    try:
        main(sys.argv[1:])
    except (Refused, OSError, EOFError, http.client.HTTPException, KeyError, ValueError, subprocess.CalledProcessError, tarfile.TarError) as e:
        sys.exit("images.py: %s" % (e if isinstance(e, Refused) else repr(e)))
