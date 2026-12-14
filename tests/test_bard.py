import concurrent.futures
import json
from pathlib import Path
import socket
import subprocess
import sys
import tempfile
import time
import unittest

from bard.providers import antigravity, codex
from bard.registry import Registry
from bard.sources import Library
from bard.wire import Error
from demo import create


class BardTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name) / "demo"
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            create(self.root, sock.getsockname()[1])

    def config(self, name):
        return json.loads((self.root / (name + ".json")).read_text())

    def test_source_policy(self):
        lib = Library(self.config("alice"))
        meta = lib.catalog["alice/fix"]
        request = dict(session="alice/fix", version=meta["version"])
        with self.assertRaisesRegex(Error, "denied"):
            lib.read("eve", request)
        with self.assertRaisesRegex(Error, "invalid page"):
            lib.read("bob", dict(request, size=17))
        Path(self.root / "example.jsonl").write_text("changed")
        self.assertEqual(len(lib.read("bob", request)["records"]), 2)

    def test_topic_and_auth(self):
        config = self.config("server")
        config["nodes"]["bob"]["topic"] = "other"
        with self.assertRaisesRegex(Error, "cross-topic"):
            Registry(config)
        config["edges"] = []
        registry = Registry(config)
        with self.assertRaisesRegex(Error, "authentication"):
            registry.authenticate("alice", "invalid")
        registry.online["alice"] = (None, Library(self.config("alice")).catalog)
        self.assertFalse(registry.topology("bob", None)["sessions"])

    def test_provider_filters(self):
        raw = b'{"event":"step_update","step_update":{"text_delta":"skip"}}\n'
        raw += b'{"event":"result","result":{"response":"done","status":"SUCCESS"}}'
        self.assertEqual(list(antigravity.messages(raw)), [("assistant", "done")])
        self.assertEqual(list(codex.messages(b'{"type":"event_msg"}\n{"partial":')), [])

    def command(self, node):
        return [sys.executable, "-m", "bard", "--socket", str(self.root / (node + ".sock"))]

    def start(self, name):
        mode = "server" if name == "server" else "daemon"
        proc = subprocess.Popen(self.command(name) + [mode, str(self.root / (name + ".json"))])
        self.addCleanup(self.stop, proc)
        return proc

    def stop(self, proc):
        if proc.poll() is None:
            proc.terminate()
            proc.wait(timeout=5)

    def cli(self, node, *args, error=False):
        proc = subprocess.run(self.command(node) + list(args), capture_output=True,
                              text=True, timeout=20)
        self.assertEqual(proc.returncode, int(error), proc.stderr)
        return json.loads(proc.stderr if error else proc.stdout)

    def wait_graph(self):
        for _ in range(70):
            try:
                view = self.cli("bob", "topology")
                if len(view["sessions"]) == 3:
                    return view
            except AssertionError:
                pass
            time.sleep(0.1)
        self.fail("registration timeout")

    def test_end_to_end(self):
        server = self.start("server")
        alice = self.start("alice")
        self.start("bob")
        view = self.wait_graph()
        self.assertEqual(len(view["edges"]), 2)
        self.assertNotIn("staging", json.dumps(view))
        self.assertNotIn(str(self.root), json.dumps(view))
        self.assertTrue(self.cli("bob", "topology", "--since", view["version"])["unchanged"])
        sessions = view["sessions"]

        def read(node, sid, *args, error=False):
            return self.cli(node, "read", sid, "--version", sessions[sid]["version"],
                            *args, error=error)

        self.assertEqual(read("bob", "alice/fix", "--size", "1")["next"], 1)
        self.assertIn("staging", read("bob", "alice/fix", "--start", "1")["records"][0]["text"])
        with concurrent.futures.ThreadPoolExecutor(4) as pool:
            results = list(pool.map(lambda _: read("alice", "bob/check"), range(4)))
        for result in results:
            self.assertEqual(len(result["records"]), 1)
            self.assertEqual(result["records"][0]["text"], "Verify the fix.")
        self.assertFalse(sessions["alice/review"]["readable"])
        self.assertEqual(read("bob", "alice/review", error=True)["error"], "access denied")
        self.assertEqual(read("alice", "alice/review")["records"][0]["text"], "Review complete.")
        self.stop(server)
        self.assertTrue(read("alice", "alice/fix")["records"])
        self.assertEqual(read("bob", "alice/fix", error=True)["error"], "offline")
        self.start("server")
        self.wait_graph()
        self.assertTrue(read("bob", "alice/fix")["records"])
        self.stop(alice)
        self.assertFalse(self.cli("bob", "topology")["edges"])
        file = self.root / "example.jsonl"
        file.write_text(file.read_text().replace("staging", "dev"))
        self.start("alice")
        self.assertNotEqual(self.wait_graph()["version"], view["version"])
        self.assertEqual(read("bob", "alice/fix", error=True)["error"], "stale version")

    def test_tls_and_revocation(self):
        cert = str(self.root / "cert.pem")
        key = str(self.root / "key.pem")
        subprocess.run(["openssl", "req", "-newkey", "rsa:2048", "-nodes", "-x509",
                        "-subj", "/CN=localhost", "-addext", "subjectAltName=IP:127.0.0.1",
                        "-days", "1", "-out", cert, "-keyout", key],
                       capture_output=True, check=True)
        for node in ("server", "alice", "bob"):
            config = self.config(node)
            config.update(dict(cert=cert, key=key) if node == "server" else dict(ca=cert))
            (self.root / (node + ".json")).write_text(json.dumps(config))
        self.start("server")
        alice = self.start("alice")
        self.start("bob")
        session = self.wait_graph()["sessions"]["alice/fix"]
        args = ("bob", "read", "alice/fix", "--version", session["version"])
        self.assertTrue(self.cli(*args)["records"])
        self.stop(alice)
        config = self.config("alice")
        config["sessions"]["fix"]["readers"] = []
        (self.root / "alice.json").write_text(json.dumps(config))
        self.start("alice")
        self.assertFalse(self.wait_graph()["sessions"]["alice/fix"]["readable"])
        self.assertEqual(self.cli(*args, error=True)["error"], "access denied")
