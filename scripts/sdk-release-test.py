"""Offline release checks for the SDK workflow."""
import json
import shutil
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest.mock import patch
from urllib.error import HTTPError

from sdk_release import plan, release_notes, stage, versions


class ReleaseTests(unittest.TestCase):
    def test_staged_versions(self):
        with TemporaryDirectory() as directory:
            root = Path(directory)
            sdk = Path(__file__).resolve().parents[1] / "sdk"
            for src, dest, manifest in (("python", "py", "pyproject.toml"), ("typescript", "ts", "package.json")):
                (root / dest).mkdir()
                for file in (manifest, "README.md"):
                    shutil.copyfile(sdk / src / file, root / dest / file)
            package, project = root / "ts/package.json", root / "py/pyproject.toml"
            stage(root, "v1.2.3")
            self.assertEqual(json.loads(package.read_text())["version"], "1.2.3")
            self.assertIn('version = "1.2.3"', project.read_text())
            for folder in ("ts", "py"):
                self.assertIn("/blob/v1.2.3/sdk/", (root / folder / "README.md").read_text())
            self.assertIn("@jobop/bard-sdk@1.2.3", (root / "ts/README.md").read_text())
            self.assertIn("bard-session-sdk==1.2.3", (root / "py/README.md").read_text())

    def test_release_notes(self):
        notes = release_notes("v1.2.3-rc.1")
        self.assertIn("bard-session-sdk==1.2.3rc1", notes)
        self.assertIn("@jobop/bard-sdk@1.2.3-rc.1", notes)
        self.assertIn("/tree/v1.2.3-rc.1/sdk", notes)
        self.assertNotIn("/main/", notes)
        self.assertNotIn("pip install", release_notes("v1.2.3-custom"))

    def test_channels(self):
        self.assertEqual(versions("v0.1.0"), ("0.1.0", "0.1.0", "latest"))
        for kind, suffix in (("alpha", "a"), ("beta", "b"), ("rc", "rc"), ("dev", ".dev")):
            version = f"2.0.0-{kind}.3"
            self.assertEqual(versions("v" + version), (version, f"2.0.0{suffix}3", "next"))
        for tag in ("main", "v1.2", "v01.2.3", "v1.2.3-foo", "v1.2.3-rc.01", "v1.2.3\nx=1"):
            with self.assertRaises(ValueError):
                versions(tag)

    @patch("sdk_release.urlopen")
    def test_registry_checks(self, request):
        request.return_value.__enter__.return_value.status = 200
        absent = HTTPError("", 404, "absent", {}, None)
        request.side_effect = [absent, request.return_value]
        self.assertEqual(plan("v0.1.0", "both"),
                         {"version": "0.1.0", "channel": "latest", "npm": "true"})
        request.side_effect = [absent]
        self.assertEqual(plan("v1.2.3-rc.1", "pypi")["pypi"], "true")
        self.assertIn("/1.2.3rc1/json", request.call_args.args[0])
        request.side_effect = HTTPError("", 503, "unavailable", {}, None)
        with self.assertRaises(HTTPError):
            plan("v1.2.3", "npm")


if __name__ == "__main__":
    unittest.main()
