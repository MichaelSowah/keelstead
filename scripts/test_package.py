# SPDX-License-Identifier: AGPL-3.0-only
import json
from pathlib import Path
import tempfile
import unittest
from unittest import mock

import package_release
from package_release import COMMON, COMPOSER, LEGACY, composer, digest, metadata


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


if __name__ == "__main__":
    unittest.main()
