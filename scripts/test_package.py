# SPDX-License-Identifier: AGPL-3.0-only
import io
import json
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest import mock

import package_release
from package_release import COMMON, COMPOSER, LEGACY, UV, WP_CLI, composer, digest, metadata, uv, wp_cli


class PackageMetadata(unittest.TestCase):
    def test_exact_formats(self):
        for legacy in LEGACY:
            self.assertEqual(metadata(legacy, None), (legacy + "\n").encode())
            with self.assertRaises(ValueError):
                metadata(legacy, json.dumps({"revision": legacy}).encode())
        rev = "1" * 40
        raw = json.dumps({"revision": rev}).encode()
        self.assertEqual(metadata(rev, raw), (rev + "\ndashboard-sha256=" + digest(raw) + "\n").encode())
        for bad, manifest in [(rev, None), ("2" * 40, raw), (rev + "\n", raw)]:
            with self.assertRaises(ValueError):
                metadata(bad, manifest)

    def test_composer(self):
        self.assertRegex(COMPOSER["sha256"], "^[0-9a-f]{64}$")
        self.assertTrue(COMPOSER["address"].startswith("https://getcomposer.org/download/" + COMPOSER["version"] + "/"))
        self.assertLessEqual({"composer.phar", "composer.LICENSE"}, COMMON)
        with tempfile.TemporaryDirectory() as tmp:
            file = Path(tmp) / "composer.phar"
            file.write_bytes(b"changed")
            with self.assertRaises(ValueError):
                composer(file)
            with mock.patch.dict(package_release.COMPOSER, sha256=digest(b"changed")):
                self.assertEqual(composer(file), b"changed")

    def test_wp_cli(self):
        self.assertRegex(WP_CLI["sha256"], "^[0-9a-f]{64}$")
        self.assertTrue(WP_CLI["address"].startswith("https://github.com/wp-cli/wp-cli/releases/download/v" + WP_CLI["version"] + "/"))
        self.assertLessEqual({"wp-cli.phar", "wp-cli.LICENSE"}, COMMON)
        with tempfile.TemporaryDirectory() as tmp:
            file = Path(tmp) / "wp-cli.phar"
            file.write_bytes(b"changed")
            with self.assertRaises(ValueError):
                wp_cli(file)
            with mock.patch.dict(package_release.WP_CLI, sha256=digest(b"changed")):
                self.assertEqual(wp_cli(file), b"changed")

    def test_uv(self):
        self.assertLessEqual({"uv", "uv.LICENSE"}, COMMON)
        for arch in "amd64", "arm64":
            for key in "sha256", "program":
                self.assertRegex(UV[arch][key], "^[0-9a-f]{64}$")
            self.assertTrue(UV[arch]["address"].startswith("https://github.com/astral-sh/uv/releases/download/" + UV["version"] + "/"))
        out = io.BytesIO()
        with tarfile.open(fileobj=out, mode="w:gz") as tf:
            for name in "uvx", "uv":
                item = tarfile.TarInfo("uv-x/" + name)
                item.size = len(name)
                tf.addfile(item, io.BytesIO(name.encode()))
        with tempfile.TemporaryDirectory() as tmp:
            file = Path(tmp) / "uv.tar.gz"
            file.write_bytes(out.getvalue())
            with self.assertRaises(ValueError):
                uv("arm64", file)
            pinned = {**UV["arm64"], "sha256": digest(out.getvalue())}
            with mock.patch.dict(package_release.UV, arm64=pinned), self.assertRaises(ValueError):
                uv("arm64", file)
            with mock.patch.dict(package_release.UV, arm64={**pinned, "program": digest(b"uv")}):
                self.assertEqual(uv("arm64", file), b"uv")


if __name__ == "__main__":
    unittest.main()
