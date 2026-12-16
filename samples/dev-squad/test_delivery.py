"""Exercise the real Git transport against an offline bare remote."""

import hashlib
import os
import subprocess
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

from delivery import BASE, Delivery, checked, eligible, validate_repo


class Box:
    def __init__(self, path):
        self.path = path
        self.files = self.commands = self
        (self.path / "work").mkdir(parents=True)

    def read(self, name, format):
        return (self.path / Path(name).relative_to(BASE)).read_bytes()

    def write(self, name, content):
        (self.path / Path(name).relative_to(BASE)).write_bytes(content)

    def run(self, cmd, timeout):
        return subprocess.run(
            ["bash", "-c", cmd.replace(BASE, str(self.path))],
            capture_output=True,
            text=True,
            check=True,
            timeout=timeout,
        )


class TestDelivery(unittest.TestCase):
    def test_no_secret_or_untrusted_path(self):
        for path in (
            "../file.js",
            "repo/.git/config.json",
            ".env",
            ".github/workflows/push.sh",
            "/dir/file.js",
            "a\\b.js",
            "node_modules/p/a.js",
            "foo/../main.js",
            "session.jsonl",
            "game.key",
        ):
            self.assertFalse(eligible(path), path)
        for path in ("游戏/index.html", "game.js", "music/intro.ogg"):
            self.assertTrue(eligible(path))
        with patch.dict(os.environ, GH_TOKEN="sensitive-fixture"):
            data = b"sensitive-fixture"
            with self.assertRaises(ValueError):
                checked(data, hashlib.sha256(data).hexdigest())
        with self.assertRaises(ValueError):
            checked(b"wrong", "0" * 64)
        with self.assertRaises(ValueError):
            validate_repo("jobop/bard")
        with patch(
            "delivery.subprocess.check_output", return_value=b'{"private":false}'
        ):
            with self.assertRaises(ValueError):
                validate_repo("user/public")

    def test_prototype_and_empty_output(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmp = Path(tmp)
            repo = tmp / "remote.git"
            subprocess.run(["git", "init", "-q", "--bare", repo], check=True)
            fleet = SimpleNamespace(
                output=tmp, boxes={n: Box(tmp / n) for n in ["n1", "n2", "n3"]}
            )
            with patch("delivery.validate_repo", return_value=str(repo)):
                d = Delivery(fleet, "user/repo", True)
            trace = "b" * 32
            (tmp / "n1/work/proto.js").write_bytes(b"proto")
            sha = d.publish(
                1, trace, {"proto.js": hashlib.sha256(b"proto").hexdigest()}
            )
            self.assertEqual(d.checkout(2, "n2"), sha)
            self.assertEqual((tmp / "n2/work/proto.js").read_bytes(), b"proto")
            self.assertIsNone(d.publish(2, trace, {}))
            self.assertFalse(d.available)
            with self.assertRaises(ValueError):
                d.checkout(3, "n3")

    def test_direct_upstream_query(self):
        from report import upstream_responses

        cmd = '{"command":"cd /home/user/app && ./bard upstream 2>&1 | head -50"}'
        ok = '{"recall":[],"sessions":{},"upstream_status":"no_readable_sessions"}'
        actions = [
            ("bash", cmd, ok),
            ("bash", cmd, "Permission denied"),
            ("bash", '{"command":"echo bard upstream"}', ok),
        ]
        self.assertEqual(list(upstream_responses(actions)), [[]])

    def test_unwrapped_fetch_is_verified_only_for_exact_paths(self):
        import json
        from unittest.mock import Mock

        from report import verify_direct

        box = Mock()
        digest = "a" * 64
        box.commands.run.return_value.stdout = digest + "  file"
        call = dict(
            name="bash",
            arguments=json.dumps(
                dict(command="cd /home/user/app && ./bard fetch n2/s 2>&1")
            ),
        )
        data = dict(
            session="n2/s",
            version=digest,
            path=BASE + "/bard.sock.cache/" + digest + ".ttl.snapshot",
        )

        def check(allowed):
            msg = [
                dict(role="user", content="turn"),
                dict(role="assistant", tool_calls=[dict(id="test", function=call)]),
                dict(role="tool", tool_call_id="test", content=json.dumps(data)),
            ]
            return verify_direct(box, [msg], "turn", [], allowed)

        self.assertIsNone(check(set())[0]["digest"])
        box.commands.run.assert_not_called()
        self.assertEqual(check({"n2/s"})[0]["digest"], digest)
        data["path"] += ";echo invalid"
        self.assertEqual(check({"n2/s"}), [])
        box.commands.run.assert_called_once()

    def test_git_branch_pins_and_reentry(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmp = Path(tmp)
            repo = tmp / "remote.git"
            subprocess.run(["git", "init", "-q", "--bare", repo], check=True)
            fleet = SimpleNamespace(
                output=tmp, boxes={n: Box(tmp / n) for n in ["n1", "n2", "n3"]}
            )
            with patch("delivery.validate_repo", return_value=str(repo)):
                d = Delivery(fleet, "user/repo")
            trace = "a" * 32

            def publish(turn, body):
                (tmp / "n2/work/game.js").write_bytes(body)
                return d.publish(
                    turn, trace, {"game.js": hashlib.sha256(body).hexdigest()}
                )

            (tmp / "n1/work/prototype.js").write_bytes(b"original")
            first = publish(2, b"one")
            self.assertEqual(d.checkout(3, "n3"), first)
            self.assertEqual(d.checkout(4, "n2"), first)
            self.assertEqual(publish(4, b"one"), first)
            second = publish(4, b"two")
            self.assertNotEqual(first, second)
            for i, n in ((5, "n3"), (6, "n1")):
                self.assertEqual(d.checkout(i, n), second)
                self.assertEqual((tmp / n / "work/game.js").read_bytes(), b"two")
                self.assertNotIn(
                    "github.com", (tmp / n / "work/.git/config").read_text()
                )
            self.assertEqual(
                (tmp / "n1/delivery-6.prior/prototype.js").read_bytes(), b"original"
            )
            self.assertEqual((tmp / "n3/delivery-5.prior/game.js").read_bytes(), b"one")
            with self.assertRaises(ValueError):
                d.publish(4, "b" * 32, {"game.js": "1" * 64})
            with self.assertRaises(ValueError):
                d.checkout(4, "n1")


if __name__ == "__main__":
    unittest.main()
