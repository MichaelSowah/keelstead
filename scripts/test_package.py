# SPDX-License-Identifier: AGPL-3.0-only
import json
import unittest

from package_release import LEGACY, digest, metadata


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


if __name__ == "__main__":
    unittest.main()
