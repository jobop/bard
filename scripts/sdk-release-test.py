"""Offline release checks for the SDK workflow."""
import json
import shutil
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest.mock import patch
from urllib.error import HTTPError

from sdk_release import plan, release_notes, retry_tag, stage, versions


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

    def test_retry_source(self):
        path = "repos/jobop/bard/actions/runs/123"
        run = {"head_branch": "v0.1.1", "event": "push", "path": ".github/workflows/sdk.yml",
               "head_repository": {"full_name": "jobop/bard"}, "status": "completed", "head_sha": "abc"}
        job = {"name": "SDK transports and packages", "conclusion": "success"}
        data = {path: run, path + "/jobs": {"jobs": [job]},
                "repos/jobop/bard/commits/refs/tags/v0.1.1": {"sha": "abc"}}
        self.assertEqual(retry_tag("123", "jobop/bard", data.__getitem__), "v0.1.1")
        with self.assertRaises(ValueError):
            retry_tag("123/jobs", "jobop/bard", data.__getitem__)
        for changes in ({"head_branch": "main"}, {"path": "other"}, {"event": "pull_request"},
                        {"head_repository": {"full_name": "someone/bard"}}, {"head_sha": "other"},
                        {"status": "in_progress"}):
            data[path] = {**run, **changes}
            with self.subTest(changes=changes), self.assertRaises(ValueError):
                retry_tag("123", "jobop/bard", data.__getitem__)
        data[path] = run
        job["conclusion"] = "failure"
        with self.assertRaises(ValueError):
            retry_tag("123", "jobop/bard", data.__getitem__)

    @patch("sdk_release.urlopen")
    def test_registry_checks(self, request):
        request.return_value.__enter__.return_value.status = 200
        absent = HTTPError("", 404, "absent", {}, None)
        response = request.return_value.__enter__.return_value
        response.read.return_value = b'{}'
        request.side_effect = [absent, request.return_value]
        self.assertEqual(plan("v0.1.1", "both"),
                         {"version": "0.1.1", "channel": "latest", "npm": "true", "npm_auth": "token"})
        self.assertEqual(request.call_args_list[0].args[0], "https://registry.npmjs.org/@jobop%2fbard-sdk")
        request.side_effect = None
        response.read.return_value = b'{"versions":{"0.0.0-stage":{"stub":true}}}'
        self.assertEqual(plan("v0.1.1", "npm")["npm_auth"], "pending")
        response.read.return_value = b'{"versions":{"0.0.0-stage":{},"0.1.1":{}}}'
        self.assertEqual(plan("v1.2.3-rc.1", "npm"),
                         {"version": "1.2.3-rc.1", "channel": "next", "npm": "true", "npm_auth": "oidc"})
        self.assertEqual(plan("v0.1.1", "npm"), {"version": "0.1.1", "channel": "latest"})
        response.read.return_value = b'null'
        with self.assertRaises(ValueError):
            plan("v0.1.1", "npm")
        request.side_effect = HTTPError("", 403, "denied", {}, None)
        with self.assertRaises(HTTPError):
            plan("v0.1.1", "npm")
        request.side_effect = [absent]
        self.assertEqual(plan("v1.2.3-rc.1", "pypi")["pypi"], "true")
        self.assertIn("/1.2.3rc1/json", request.call_args.args[0])
        request.side_effect = HTTPError("", 503, "unavailable", {}, None)
        with self.assertRaises(HTTPError):
            plan("v1.2.3", "npm")


if __name__ == "__main__":
    unittest.main()
