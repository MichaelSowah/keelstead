# SPDX-License-Identifier: AGPL-3.0-only
import json
import unittest

from package_release import RC, digest, metadata


class PackageMetadata(unittest.TestCase):
    def test_exact_formats(self):
        self.assertEqual(metadata(RC, None), (RC + "\n").encode())
        rev = "1" * 40
        raw = json.dumps({"revision": rev}).encode()
        self.assertEqual(metadata(rev, raw), (rev + "\ndashboard-sha256=" + digest(raw) + "\n").encode())
        for bad, manifest in [(RC, raw), (rev, None), ("2" * 40, raw), (rev + "\n", raw)]:
            with self.assertRaises(ValueError):
                metadata(bad, manifest)


if __name__ == "__main__":
    unittest.main()
