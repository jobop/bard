"""Run both direct SDKs through the same loopback registry faults."""
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing
from http.client import HTTPConnection
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import sqlite3
import subprocess
from threading import Event, Thread

from bard_sdk import Bard


def check_outbox(stack, node, registry, store, denied):
    attempts = Counter()
    slow, fast = Event(), Event()

    class Registry(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def reply(self, status, data=b"", length=None):
            self.send_response(status)
            self.send_header("Content-Length", str(length or len(data)))
            self.end_headers()
            self.wfile.write(data)

        def do_POST(self):
            body = self.rfile.read(int(self.headers["Content-Length"]))
            if self.path == "/sdk/prepare":
                descriptor = json.loads(body)
                alias, rev = descriptor["alias"], descriptor["revision"]
                attempts[alias] += 1
                if alias in ("short", "large", "invalid", "prior", "gap") and attempts[alias] == 1:
                    return self.reply(503)
                if attempts[alias] == 2:
                    if alias == "short":
                        return self.reply(200, b'{"meta":', 340)
                    if alias == "large":
                        return self.reply(503, b"x" * 4097)
                    if alias == "invalid":
                        return self.reply(200, b"{")
                if alias == "slow" and rev == 1:
                    slow.set()
                    assert fast.wait(5), "unrelated write blocked"
                if alias == "fast":
                    assert slow.wait(5)
                    path = next(Path(self.headers["Bard-Node"]).glob("*.sqlite"))
                    with closing(sqlite3.connect(path)) as db:
                        assert set(db.execute("SELECT alias,rev FROM pending")) == {("slow", 1), ("fast", 1)}
                    fast.set()
            with closing(HTTPConnection(registry, timeout=10)) as conn:
                conn.request("POST", self.path, body, dict(self.headers))
                res = conn.getresponse()
                self.reply(res.status, res.read())

    proxy = stack.enter_context(ThreadingHTTPServer(("127.0.0.1", 0), Registry))
    Thread(target=proxy.serve_forever, daemon=True).start()
    stack.callback(proxy.shutdown)
    server = "http://127.0.0.1:%d" % proxy.server_port

    def sender():
        return Bard(publisher="queuepy", server=server, store=store, outbox_dir="queuepy")

    with closing(sender()) as client:
        for alias in ("short", "large", "invalid"):
            denied(lambda: client.publish(alias, 1, {}), f"queued {alias}@1")
        denied(client.flush, "queued short@1")
    # All aliases survive a client restart and an ambiguous reply.
    with closing(sender()) as client:
        assert client.flush() == 3 and client.flush() == 0
        denied(lambda: client.publish("prior", 1, {}, description="x" * 257), "queued prior@1")
        denied(lambda: client.publish("prior", 2, {}), "queued prior@2, blocked by prior@1 (rejected")
        assert client.flush() == 1
        denied(lambda: client.append("gap", 1, {}, description="x" * 257), "queued gap@1")
        denied(lambda: client.append("gap", 2, {}), "queued gap@2, blocked by gap@1 (rejected")
        assert client.append("gap", 1, {})["meta"]["count"] == 1
        assert client.flush() == 1 and client.append("gap", 3, {})["meta"]["count"] == 3
        with ThreadPoolExecutor(3) as pool:
            first = pool.submit(client.append, "slow", 1, {})
            assert slow.wait(5)
            second = pool.submit(client.append, "slow", 2, {})
            other = pool.submit(client.publish, "fast", 1, {})
            assert other.result()["meta"]["revision"] == first.result()["meta"]["count"] == 1
            assert second.result()["meta"]["count"] == 2
    attempts.clear()
    slow.clear()
    fast.clear()
    subprocess.run([node, "--experimental-strip-types", Path(__file__).with_name("sdk-outbox-test.mjs"),
                    server, store], check=True, timeout=30)
    print("Direct outbox: ambiguous replies, restart, error attribution and per-session ordering passed")
