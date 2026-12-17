"""Run from the Bard repository root after go build -o bard ./cmd/bard."""

import os
import sys
import time
import socket
import subprocess
import tempfile
import json
import logging
from pathlib import Path
from contextlib import contextmanager

sys.path.insert(0, str(Path.cwd() / "sdk/python"))
from bard_sdk import Bard
from moto.server import ThreadedMotoServer
import boto3

logging.getLogger("werkzeug").setLevel(logging.ERROR)


def port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


class Lab:
    def __init__(self, mode, tmp, namespaces=()):
        self.mode = mode
        self.tmp = tmp
        self.procs = {}
        self.clients = []
        self.address = "127.0.0.1:" + str(port())
        self.target = "127.0.0.1:" + str(port())
        while self.address == self.target:
            self.target = "127.0.0.1:" + str(port())
        self.store = "http://" + self.target
        self.endpoints = {"server": self.address, "store": self.target}
        if mode == "s3":
            for name in ("AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_SESSION_TOKEN"):
                os.environ.pop(name, None)
            os.environ.update(
                AWS_ACCESS_KEY_ID="test",
                AWS_SECRET_ACCESS_KEY="test",
                AWS_EC2_METADATA_DISABLED="true",
                AWS_DEFAULT_REGION="us-east-1",
                NO_PROXY="127.0.0.1,localhost",
            )
            self.store = dict(
                type="s3", bucket="bard-test", endpoint=self.target, insecure=True
            )
        common = ["--auth", "none", "--listen"]
        self.args = {
            "server": [
                "server",
                *common,
                self.address,
                "--store",
                "s3" if mode == "s3" else self.target,
                "--catalog",
                "./catalog.json",
            ],
            "store": [
                "store",
                *common,
                self.target,
                "--storage",
                "file",
                "--path",
                "./bodies",
            ],
        }
        self.stores = {}
        if namespaces:
            archives = {}
            for i, ns in enumerate(namespaces):
                if mode == "s3":
                    archives[ns] = "s3"
                    continue
                # Separate endpoints serve each namespace on the same local database.
                key = "store-" + ns if i else "store"
                addr = self.target
                if i:
                    while addr in self.endpoints.values():
                        addr = "127.0.0.1:" + str(port())
                self.endpoints[key] = archives[ns] = addr
                self.stores[ns] = "http://" + addr
                self.args[key] = [
                    "store",
                    *common,
                    addr,
                    "--storage",
                    "file",
                    "--path",
                    "./bodies",
                    "--namespace",
                    ns,
                ]
            config = dict(
                auth={"mode": "none"},
                listen=self.address,
                catalog="./catalog.json",
                archives=archives,
            )
            Path(tmp, "server.json").write_text(json.dumps(config))
            self.args["server"] = ["server", "server.json"]

    def start(self, key):
        addr = self.endpoints[key]
        if key == "store" and self.mode == "s3":
            service = ThreadedMotoServer(
                ip_address="127.0.0.1", port=int(addr.split(":")[1]), verbose=False
            )
            service.start()
            self.procs[key] = service
            return
        cmd = [str(Path("bard").resolve()), *self.args[key]]
        p = self.procs[key] = subprocess.Popen(
            cmd, cwd=self.tmp, stdout=subprocess.DEVNULL
        )
        for _ in range(300):
            if p.poll() is not None:
                raise RuntimeError("start failed")
            try:
                socket.create_connection(
                    ("127.0.0.1", int(addr.split(":")[1])), timeout=0.2
                ).close()
                return
            except OSError:
                time.sleep(0.02)
        raise TimeoutError(key)

    def stop(self, key):
        p = self.procs.pop(key)
        if isinstance(p, ThreadedMotoServer):
            p.stop()
            p._server.server_close()
        else:
            p.kill()
            p.wait()

    def client(self, name, namespace="default"):
        c = Bard(
            "x-load",
            publisher=name,
            server="http://" + self.address,
            store=self.stores.get(namespace, self.store),
            namespace=namespace,
            timeout=8,
        )
        self.clients.append(c)
        return c

    def pair(self, i):
        w = self.client("producer" + str(i))
        r = self.client("reader" + str(i))
        root = w.open("work")
        w.publish("work", 1, {"lane": i})
        active = r.open("next", w.dispatch("work", root)["headers"])
        return w, r, active, "producer" + str(i) + "/work"


@contextmanager
def fixture(mode, namespaces=()):
    with tempfile.TemporaryDirectory() as tmp:
        t = Lab(mode, tmp, namespaces)
        try:
            for name in t.endpoints:
                if name != "server":
                    t.start(name)
            if mode == "s3":
                boto3.client("s3", endpoint_url="http://" + t.target).create_bucket(
                    Bucket="bard-test"
                )
            t.start("server")
            yield t
        finally:
            for c in t.clients:
                c.close()
            for key in list(t.procs):
                t.stop(key)


def read(r, active, sid):
    path = Path(r.fetch(active, sid)["path"])
    try:
        return json.loads(path.read_bytes())
    finally:
        path.unlink(missing_ok=True)
