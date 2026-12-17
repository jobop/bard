"""One direct SDK origin, two disconnected registries and a seeded load balancer."""

from contextlib import ExitStack
from http.client import HTTPConnection
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
from pathlib import Path
from random import Random
import sys
import time
from threading import Thread

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "sdk/python"))
from bard_sdk import Bard


def address(name):
    return json.loads(Path(name + ".json").read_text())["listen"]


replicas = [address(name) for name in ("one", "two")]
state = Path("routing.json")


def post(address, path, body, publisher):
    conn = HTTPConnection(address, timeout=5)
    try:
        conn.request("POST", path, body, {"Bard-Node": publisher, "Bard-Namespace": "demo"})
        res = conn.getresponse()
        data = res.read()
        assert res.status == 200, (address, path, res.status, data)
        return data
    finally:
        conn.close()


class Balancer(BaseHTTPRequestHandler):
    random = Random(17400)
    log = []

    def do_POST(self):
        assert self.path == "/sdk/lifecycle"
        body = self.rfile.read(int(self.headers["Content-Length"]))
        publisher = self.headers["Bard-Node"]
        index = self.random.randrange(2)
        # Force the first dispatch of every trace away from its root.
        if len(self.log) % 9 == 1:
            index = 1 - self.log[-1][0]
        data = post(replicas[index], self.path, body, publisher)
        self.log.append((index, body, publisher, data))
        self.send_response(200)
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *args):
        pass


def send():
    expected = {}
    with ExitStack() as stack:
        proxy = stack.enter_context(HTTPServer(("127.0.0.1", 0), Balancer))
        Thread(target=proxy.serve_forever, daemon=True).start()
        stack.callback(proxy.shutdown)

        def client(name):
            sdk = Bard(
                "x-route",
                server=f"http://127.0.0.1:{proxy.server_port}",
                store="http://" + address("archive"),
                namespace="demo",
                publisher=name,
            )
            stack.callback(sdk.close)
            return sdk

        host, worker = client("routehost"), client("routeworker")
        for i in range(12):
            root = host.open("root")
            first = host.dispatch("root", root)
            worker.open(f"work{i}", first["headers"])
            sibling = host.dispatch("root", root)
            worker.open(f"parallel{i}", sibling["headers"])
            receipt = host.receive("root", first)
            assert host.receive("root", first) == receipt
            later = host.dispatch("root", root)
            worker.open(f"after{i}", later["headers"])
            expected[first["span"]] = [f"work{i}", []]
            expected[sibling["span"]] = [f"parallel{i}", []]
            expected[later["span"]] = [f"after{i}", [f"routeworker/work{i}"]]
        # Replay a subset out of order, without healing every missing parent.
        for index, body, publisher, original in reversed(Balancer.log[2::3]):
            assert post(replicas[1 - index], "/sdk/lifecycle", body, publisher) == original
    state.write_text(json.dumps(expected))
    print("12 traces accepted across two isolated replicas, including duplicates")


def verify():
    expected = json.loads(state.read_text())

    def matches(address):
        graph = json.loads(post(address, "/topology", b"null", "routehost"))
        calls = graph.get("calls", {})
        actual = {
            key: [c["callee"].split("/")[1], c.get("prior", [])]
            for key, c in calls.items()
            if c["caller"] == "routehost/root"
        }
        return actual == expected

    for address in replicas:
        for _ in range(125):
            if matches(address):
                break
            time.sleep(0.2)
        else:
            raise AssertionError(f"incomplete causal graph on {address}")
    print("Both replicas recovered the same 36 calls, with exact branch and trace isolation")


if __name__ == "__main__":
    {"send": send, "verify": verify}[sys.argv[1]]()
