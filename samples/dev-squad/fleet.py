"""Build and deploy one isolated, reusable three-worker E2B pool."""

import json
import os
import secrets
import shlex
import shutil
import subprocess
import tarfile
import tempfile
import time
from pathlib import Path

import httpx
from e2b import Sandbox
from image_build import dependencies, prepare_image
from plan import BASE, HARNESSES, NODES, save
from runtime import SOURCES, package_harness, runtimes, upload

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
TTL = 3600
MODEL = "deepseek-ai/DeepSeek-V4.1-Flash"


def build(folder):
    # Never inherit billing credentials in dependency installation or builds.
    env = {
        k: v
        for k, v in os.environ.items()
        if k not in ("SILICONFLOW_API_KEY", "E2B_API_KEY", "GH_TOKEN", "GITHUB_TOKEN")
    }
    folder.mkdir(parents=True, exist_ok=True)

    def run(*args, cwd=ROOT, **settings):
        subprocess.run(args, cwd=cwd, env={**env, **settings}, check=True)

    for name, package in (("bard", "./cmd/bard"), ("link", "./samples/dev-squad")):
        run(
            "go",
            "build",
            "-trimpath",
            "-buildvcs=false",
            "-o",
            folder / name,
            package,
            CGO_ENABLED="0",
            GOOS="linux",
            GOARCH="amd64",
        )
    plugins = ROOT / "plugins"
    esbuild = plugins / "node_modules/.bin/esbuild"
    if not esbuild.exists():
        run("npm", "ci", "--no-audit", "--no-fund", cwd=plugins)
    run(
        esbuild,
        HERE / "adapter.mjs",
        "--bundle",
        "--platform=node",
        "--format=esm",
        "--banner:js=import {createRequire} from 'node:module';const require=createRequire(import.meta.url);",
        "--outfile=" + str(folder / "adapter.mjs"),
    )
    run("npm", "run", "build", cwd=plugins)
    runtimes(folder, run)
    dependencies(folder, run)
    for harness in HARNESSES:
        package_harness(folder, harness)
    # An offline dependency bundle can be reused across runs.
    pi = folder / "pi.tgz"
    if not pi.exists():
        with tempfile.TemporaryDirectory() as tmp:
            run(
                "npm",
                "install",
                "--no-fund",
                "--no-audit",
                "--no-save",
                "--ignore-scripts",
                "--os=linux",
                "--cpu=x64",
                "--libc=glibc",
                "@mariozechner/pi-coding-agent@0.73.1",
                cwd=tmp,
            )
            run("tar", "-czf", folder / "pi.partial", "node_modules", cwd=tmp)
            (folder / "pi.partial").replace(pi)
    cli = (HERE.parent / "observe-cli.cjs").read_text()
    (folder / "cli").write_text(cli)
    with tarfile.open(folder / "app.tgz", "w:gz", compresslevel=3) as tar:

        def put(src, path, executable=False):
            info = tar.gettarinfo(str(src), path)
            info.mode = 0o700 if executable else 0o600
            with src.open("rb") as f:
                tar.addfile(info, f)

        for name in ("link", "bard", "adapter.mjs"):
            put(folder / name, name, True)
        put(folder / "cli", "bin/bard", True)
        rg = shutil.which("rg")
        if rg and Path(rg).read_bytes()[:4] == b"\x7fELF":
            put(Path(rg).resolve(), "bin/rg", True)


class Fleet:
    def __init__(self, output, model):
        self.output, self.model = output, model
        self.pool = secrets.token_hex(8)
        self.boxes, self.handles, self.instances = {}, [], {}
        self.http = httpx.Client(timeout=50, follow_redirects=False)

    def rpc(self, node, path, **data):
        box = self.boxes[node]
        # Replay one lost response with the same request ID. A timeout must
        # never launch another user turn or consume a second queued event.
        data["requestId"] = secrets.token_hex(16)
        for attempt in range(2):
            try:
                res = self.http.post(
                    "https://" + box.get_host(8920) + "/" + path,
                    json=data,
                    headers={"e2b-traffic-access-token": box.traffic_access_token},
                )
                break
            except (
                httpx.TimeoutException,
                httpx.NetworkError,
                httpx.RemoteProtocolError,
            ):
                if attempt:
                    raise
                time.sleep(2)
        if not res.is_success:
            raise RuntimeError(f"{node} /{path}: HTTP {res.status_code}")
        return res.json()

    def start(self, node, name, command, routes=None):
        box = self.boxes[node]
        handle = box.commands.run(
            f"cd {BASE} && umask 077 && exec {command} >{name}.log 2>&1",
            timeout=0,
            background=True,
            stdin=routes is not None,
        )
        self.handles.append(handle)
        if routes is not None:
            time.sleep(1)
            box.commands.send_stdin(handle.pid, json.dumps(routes) + "\n")
        time.sleep(1)

    def create(self, folder):
        oc = prepare_image(folder)
        save(self.output / "pool.json", {"pool": self.pool, "nodes": {}})
        last = 0
        for node in NODES:
            time.sleep(max(0, last + 15 - time.monotonic()))
            last = time.monotonic()
            box = Sandbox.create(
                template=oc if node == "n2" else "base",
                timeout=TTL,
                allow_internet_access=False,
                network={"allow_public_traffic": False},
                metadata={"experiment": "bard-team", "pool": self.pool, "node": node},
                retries=0,
                request_timeout=60,
                idempotency_key=f"bard-{self.pool}-{node}",
            )
            if not box.traffic_access_token:
                raise RuntimeError("E2B private traffic token required")
            self.boxes[node] = box
            save(
                self.output / "pool.json",
                {
                    "pool": self.pool,
                    "nodes": {k: b.sandbox_id for k, b in self.boxes.items()},
                },
            )
            print(node, "created, TTL 3600 s", flush=True)
            box.commands.run("mkdir -p -m 700 " + BASE)
            harness = HARNESSES[NODES.index(node)]
            packages = (["node.tgz"] if harness == "dsh" else []) + [
                harness + ".tgz",
                "app.tgz",
                harness + "-config.tgz",
            ]
            if harness == "opencode":
                box.commands.run(
                    "cd "
                    + BASE
                    + " && test -x bin/opencode && test -d home/config/opencode/node_modules/@opencode-ai/plugin"
                )
                packages.remove("opencode.tgz")
            for name in packages:
                upload(box, BASE, folder / name)
        self.boot()

    def boot(self, links=NODES, daemons=NODES, workers=NODES):
        for i, node in enumerate(NODES, 1):
            if node not in links:
                continue
            hosts = {n: b.get_host(8950) for n, b in self.boxes.items() if n != node}
            box = self.boxes[node]
            box.update_network(
                network={"allow_out": list(hosts.values()), "deny_out": ["0.0.0.0/0"]},
                retries=0,
            )
            routes = {
                str(28700 + j): dict(
                    Host=hosts[n], Token=self.boxes[n].traffic_access_token
                )
                for j, n in enumerate(NODES, 1)
                if n != node
            }
            if i != 1:
                routes["28700"] = routes["28701"]
            self.start(node, "link", "./link", routes)
            if i == 1:
                self.start(
                    node, "server", "./bard server --auth none --listen 127.0.0.1:28700"
                )
        for i, node in enumerate(NODES, 1):
            box = self.boxes[node]
            harness = HARNESSES[i - 1]
            if node not in daemons:
                continue
            addr = f"127.0.0.1:{28700 + i}"
            cfg = dict(
                auth={"mode": "none"},
                node=node,
                namespace="default",
                listen=addr,
                advertise=addr,
                server="127.0.0.1:28700",
                syncSeconds=2,
                otlpListen="127.0.0.1:28731",
                autoPublish={
                    harness: {"native": True, "path": BASE + "/" + SOURCES[i - 1]}
                },
            )
            box.files.write(BASE + "/daemon.json", json.dumps(cfg))
            box.commands.run("cd " + BASE + " && mkdir -p sessions work")
            self.start(
                node,
                "daemon",
                "./bard --socket bard.sock daemon --no-install daemon.json",
            )
        for i, node in enumerate(NODES):
            box = self.boxes[node]
            harness = HARNESSES[i]
            if node not in workers:
                continue
            self.start(
                node,
                "worker",
                'env -i PATH="$PATH" HOME=/home/user USER=user LANG=C.UTF-8 PI_OFFLINE=1 node worker.mjs '
                + shlex.quote(self.model)
                + " "
                + harness,
            )
            for _ in range(12):
                time.sleep(2)
                try:
                    state = self.rpc(node, "status")
                    self.instances[node] = state["instance"]
                    print(node, "resident worker ready", flush=True)
                    break
                except (httpx.HTTPError, RuntimeError):
                    continue
            else:
                logs = box.commands.run(
                    "cd " + BASE + " && tail -n 4 worker.log daemon.log link.log"
                ).stdout
                raise RuntimeError(node + " startup: " + logs[:700])

    def close(self):
        self.http.close()
