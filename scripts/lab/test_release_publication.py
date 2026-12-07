"""Regression checks for promoting privately built objects into the serving directory."""

import hashlib
from pathlib import Path
import runpy
import tempfile
import unittest


publisher = Path(__file__).resolve().parents[1] / "publish-installation.py"
put_in_feed = runpy.run_path(str(publisher))["put_in_feed"]


class ServingCopies(unittest.TestCase):
    def test_serving_file_is_created_in_the_feed(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            source = root / "build"
            source.write_bytes(b"signed object")
            expected = hashlib.sha256(source.read_bytes()).hexdigest()
            feed = root / "feed"
            feed.mkdir()
            dest = feed / ("artifact-" + expected + ".bin")
            put_in_feed(source, dest, expected)
            self.assertFalse(source.samefile(dest))
            self.assertEqual(dest.read_bytes(), source.read_bytes())
            put_in_feed(source, dest, expected)
            dest.write_bytes(b"corrupt")
            with self.assertRaisesRegex(ValueError, "existing release object"):
                put_in_feed(source, dest, expected)
            self.assertEqual(dest.read_bytes(), b"corrupt")

    def test_failed_promotion_preserves_the_current_manifest(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            original = root / "installation.json"
            original.write_bytes(b"active manifest")
            incoming = root / "candidate"
            incoming.write_bytes(b"changed after verification")
            with self.assertRaisesRegex(ValueError, "changed during publication"):
                put_in_feed(incoming, original, "0" * 64, manifest=True)
            self.assertEqual(original.read_bytes(), b"active manifest")
            self.assertFalse(list(root.glob(".incoming-*")))


if __name__ == "__main__":
    unittest.main()
