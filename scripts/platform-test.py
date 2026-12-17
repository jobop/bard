"""Exercise the native executable on loopback with an isolated home and no model."""

import argparse
from contextlib import ExitStack
import http.client
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import time


def stop(process):
    if process.poll() is None:
        process.kill()
        process.wait(timeout=10)


def exercise(binary, home, stack):
    env = {k: v for k, v in os.environ.items() if not k.startswith(("BARD_", "DSH_", "PI_", "XDG_"))}
    env.update(HOME=str(home), USERPROFILE=str(home))
    options = dict(cwd=home, env=env)

    def start(*args):
        child = subprocess.Popen([binary, *args], **options)
        stack.callback(stop, child)
        return child

    def cli(*args, check=True):
        return subprocess.run([binary, *args], **options, check=check, capture_output=True, timeout=12)

    def wait_for(node, child, session=None):
        deadline = time.monotonic() + 35
        while time.monotonic() < deadline:
            if child.poll() is not None:
                raise RuntimeError(f"{node} exited with {child.returncode}")
            result = cli("--socket", home / node, "topology", check=False)
            if result.returncode == 0:
                view = json.loads(result.stdout)
                if not view.get("stale") and (not session or session in view.get("sessions", {})):
                    return
            time.sleep(0.2)
        raise TimeoutError(f"{node} topology unavailable: {result.stderr!r} {result.stdout[:500]!r}")

    print(cli("version").stdout.decode().strip(), flush=True)
    local = start("--socket", home / "local", "daemon", "--no-install")
    wait_for("local", local)
    stop(local)
    def request(addr, path, status=200, method="GET"):
        deadline = time.monotonic() + 15
        while True:
            conn = http.client.HTTPConnection(addr, timeout=3)
            try:
                conn.request(method, path, headers={"Bard-Node": "spoof", "Bard-Namespace": "other"})
                resp = conn.getresponse()
                data = resp.read()
                if resp.status != status:
                    raise AssertionError((addr, path, resp.status, data[:150]))
                return data
            except OSError:
                if time.monotonic() >= deadline:
                    raise
                time.sleep(.1)
            finally:
                conn.close()

    with ExitStack() as ports:
        def address_for_test():
            s = ports.enter_context(socket.socket())
            s.bind(("127.0.0.1", 0))
            return f"127.0.0.1:{s.getsockname()[1]}"
        address, store, web = (address_for_test() for _ in range(3))

    registry_yaml = f"""registry:
  auth: {{mode: none}}
  listen: {address}
  namespace: demo
  archives: {{demo: "{store}"}}
"""
    store_yaml = f"""store:
  auth: {{mode: none}}
  listen: {store}
  namespace: demo
  storage: {{type: file, path: ./store}}
"""
    web_yaml = f"""web:
  auth: {{mode: none}}
  listen: {web}
  namespace: demo
  server: {address}
"""

    def launch(filename, contents):
        path = home / filename
        path.write_text(contents, encoding="utf-8")
        return start("server", path)

    env["BARD_WEB_ENABLED"] = "true"
    combined = launch("combined.yml", registry_yaml + store_yaml + web_yaml)
    request(address, "/readyz")
    request(address, "/web/", 403)
    request(store, "/web/", 403)
    request(web, "/web/")
    request(web, "/web/app.js")
    request(web, "/register", 404, "POST")
    request(web, "/web/data", 405, "POST")
    view = json.loads(request(web, "/web/data?node=spoof"))
    if view["node"] != "web" or view["namespace"] != "demo":
        raise AssertionError("browser changed the Web identity")
    if not json.loads(request(web, "/web/data?since=" + view["version"])).get("unchanged"):
        raise AssertionError("Web version probe failed")
    stop(combined)
    # A failed listener must terminate its siblings instead of leaving a partial service.
    invalid = home / "conflict.yaml"
    invalid.write_text(registry_yaml + web_yaml.replace(web, address), encoding="utf-8")
    if cli("server", invalid, check=False).returncode == 0:
        raise AssertionError("accepted conflicting listeners")
    launch("web.yaml", web_yaml)
    request(web, "/web/data", 502)
    launch("registry.yaml", registry_yaml)
    request(address, "/readyz")
    request(address, "/web/", 403)
    service = launch("store.yaml", store_yaml)
    request(store, "/web/", 403)
    del env["BARD_WEB_ENABLED"]
    source = home / "work sample.jsonl"
    source.write_bytes(b'{"type":"user/message","data":{"role":"user","content":"portable"}}\n')

    def daemon(node):
        config = dict(auth={"mode": "none"}, server=address, publisher=node, namespace="demo",
                      syncSeconds=1, subscriptionMode="full", storage=dict(type="http", endpoint=store))
        if node == "alice":
            config["sessions"] = {"work": dict(path=str(source), harness="dsh", native=True)}
        path = home / f"{node}.json"
        path.write_text(json.dumps(config), encoding="utf-8")
        return start("--socket", home / node, "daemon", path, "--no-install")

    publisher = daemon("alice")
    wait_for("alice", publisher, "alice/work")
    if "alice/work" not in json.loads(request(web, "/web/data"))["sessions"]:
        raise AssertionError("standalone Web did not see the published session")
    expected = source.read_bytes()
    stop(publisher)
    source.unlink()
    stop(service)
    start("store", "--auth", "none", "--listen", store, "--namespace", "demo",
          "--storage", "file", "--path", home / "store")
    for restart in (False, True):
        reader = daemon("bob")
        wait_for("bob", reader, "alice/work")
        result = json.loads(cli("--socket", home / "bob", "fetch", "alice/work").stdout)
        if Path(result["path"]).read_bytes() != expected or bool(result.get("cached")) != restart:
            raise AssertionError(f"wrong snapshot or cache status after restart={restart}")
        stop(reader)
    print("Local startup, cold Session Store transfer and reader crash recovery passed")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("binary", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="bard-") as tmp, ExitStack() as stack:
        home = Path(tmp)
        if os.name == "nt":
            # Inherit the runner's private ACL rather than the shell's default TMPDIR.
            subprocess.run(["icacls", tmp], check=True)
        exercise(args.binary.resolve(strict=True), home, stack)
