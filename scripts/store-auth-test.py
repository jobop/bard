"""Run the HTTP Store authentication matrix with isolated processes and certificates."""
import base64
from contextlib import ExitStack
import http.client
import json
import os
from pathlib import Path
import secrets
import socket
import ssl
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "samples/sdk"))
from team import Bard, wait

BINARY = Path(sys.argv[1]).resolve(strict=True)
CUSTOM_STORE = Path(sys.argv[2]).resolve(strict=True) if len(sys.argv) == 3 else None

def store_command(file):
    return [CUSTOM_STORE, file] if CUSTOM_STORE else [BINARY, "store", file]

HEADERS = ("bearer", "apiKey", "basic")


def address():
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        return "127.0.0.1:%d" % listener.getsockname()[1]


def stop(proc):
    if proc.poll() is None:
        proc.terminate()
        proc.wait(timeout=8)


def exercise(directory, mode):
    lab = directory / mode
    lab.mkdir()
    subprocess.run(["sh", ROOT / "scripts/demo.sh"], cwd=lab, check=True,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    work = lab / ".demo"
    endpoint = address()
    registry = address()
    while endpoint == registry:
        registry = address()
    tls_registry = mode in ("basic", "apiKey")
    header = "X-Company-Key" if mode == "apiKey" else "Authorization"
    names = ("alice", "bob")
    variables = {p: "BARD_TEST_" + p.upper() for p in names}
    values = {v: secrets.token_hex(24) for v in variables.values()}
    env = {k: v for k, v in os.environ.items() if not k.startswith("BARD_")}

    def credential(p):
        key = variables[p]
        if mode == "basic":
            return dict(username="service-" + p, passwordEnv=key)
        return {"valueEnv" if mode == "apiKey" else "tokenEnv": key}

    def mtls(name):
        return dict(cert=name + ".pem", key=name + ".key", ca="ca.pem")

    def cli(who, *args):
        return subprocess.run([BINARY, "--socket", work / who, *args], cwd=work, env=env,
                              capture_output=True, text=True, timeout=15)

    server = dict(listen=registry, archives={"demo": endpoint}, catalog="catalog.json")
    if tls_registry:
        server.update(mtls("registry"), nodes={p: "demo" for p in names})
    else:
        server.update(auth=dict(mode="none"))
    auth = dict(mode=mode)
    store = dict(namespace="demo", listen=endpoint, auth=auth,
                 storage=dict(type="file", path="data"))
    if mode == "mtls":
        store.update(mtls("archive.demo"))
    if mode in HEADERS:
        # Ordinary HTTPS uses the endpoint hostname, independent of registry mTLS.
        (work / "ip.ext").write_text("subjectAltName=IP:127.0.0.1\n")
        subprocess.run(["openssl", "x509", "-req", "-in", "archive.demo.csr", "-CA", "ca.pem",
                        "-CAkey", "ca.key", "-CAcreateserial", "-days", "2", "-extfile", "ip.ext",
                        "-out", "ip.pem"], check=True, cwd=work, capture_output=True)
        store.update(cert="ip.pem", key="archive.demo.key")
        auth.update(clients=[dict(publisher=p, **credential(p)) for p in names])
        if mode == "apiKey":
            auth.update(header=header)

        # Two publishers cannot share a credential, even via different env names.
        invalid = json.loads(json.dumps(store))
        invalid["auth"]["clients"][1] = dict(invalid["auth"]["clients"][0], publisher="bob")
        (work / "invalid.json").write_text(json.dumps(invalid))
        result = subprocess.run(store_command("invalid.json"), cwd=work, env={**env, **values},
                                timeout=5, capture_output=True, text=True)
        assert result.returncode and "duplicate Store credential" in result.stderr
        assert all(v not in result.stderr for v in values.values())

    with ExitStack() as stack:
        def launch(command, config, publisher=None, secrets_env=None):
            file = work / ((publisher or command) + ".cfg")
            file.write_text(json.dumps(config))
            args = ["--socket", work / publisher] if publisher else []
            args.extend([command, file])
            if publisher:
                args.append("--no-install")
            argv = store_command(file) if command == "store" else [BINARY, *args]
            proc = subprocess.Popen(argv, cwd=work, env={**env, **(secrets_env or {})})
            stack.callback(stop, proc)
            return proc

        launch("server", server)
        service = launch("store", store, secrets_env=values)
        readers = [] if mode == "none" else ["bob"]
        for name in names:
            store_auth = dict(mode=mode)
            local = {}
            if mode == "mtls":
                store_auth.update(mtls(name + ".demo"))
            if mode in HEADERS:
                store_auth.update(credential(name), ca="ca.pem")
                if mode == "apiKey":
                    store_auth.update(header=header)
                local = {variables[name]: values[variables[name]]}
            url = ("http://" if mode == "none" else "https://") + endpoint
            cfg = dict(namespace="demo", publisher=name, server=registry, syncSeconds=1,
                       storage=dict(type="http", endpoint=url, auth=store_auth))
            if tls_registry:
                cfg.update(mtls(name + ".demo"))
            else:
                cfg.update(auth=dict(mode="none"))
            if name == "alice":
                cfg.update(sdkReaders=readers, sessions=dict(
                    fix=dict(harness="dsh", native=True, path="dsh.jsonl", readers=readers),
                    private=dict(harness="opencode", path="export.json")))
            proc = launch("daemon", cfg, name, local)

            def ready():
                assert proc.poll() is None and service.poll() is None
                r = cli(name, "topology")
                return not r.returncode and not json.loads(r.stdout)["stale"]
            wait(ready)
            if name == "alice":
                publisher = proc

        # Direct SDKs use the same identity and ACLs, without a local socket.
        def direct(who):
            def files(name):
                return {k: str(work / v) for k, v in mtls(name + ".demo").items()}
            options = dict(server=("https://" if tls_registry else "http://") + registry,
                           store=url, namespace="demo", publisher=who, readers=readers if who == "alice" else [])
            if tls_registry:
                options.update(tls=files(who))
            if mode == "mtls":
                options.update(store_tls=files(who))
            if mode in HEADERS:
                raw = values[variables[who]]
                if mode == "basic":
                    raw = "Basic " + base64.b64encode(("service-" + who + ":" + raw).encode()).decode()
                elif mode == "bearer":
                    raw = "Bearer " + raw
                options.update(store_tls=dict(ca=str(work / "ca.pem")), store_auth=(header, raw))
            client = Bard("x-orders", **options)
            stack.callback(client.close)
            return client

        sender, reader = direct("alice"), direct("bob")
        root = sender.open("direct")
        sender.append("direct", 1, "first")
        sender.append("direct", 2, "second")
        job = reader.open("check", sender.dispatch("direct", root)["headers"])
        body = reader.fetch(job, "alice/direct")
        assert json.loads(Path(body["path"]).read_bytes())["events"] == ["first", "second"]
        result = cli("alice", "finalize", "alice/fix", "--snapshot-only")
        assert not result.returncode and json.loads(result.stdout)["confirmed"], result.stderr
        sdk = Bard("x-orders", binary=BINARY, socket=work / "alice")
        sdk.append("log", 1, "first")
        saved = sdk.append("log", 2, "second")
        assert sdk.append("log", 2, "second") == saved
        try:
            sdk.append("log", 2, "conflicting event")
        except RuntimeError as error:
            assert "409" in str(error)
        else:
            raise AssertionError("backend failed to reject conflicting revision")
        wait(lambda: cli("alice", "upload", "alice/private").returncode == 0)
        stop(publisher)

        def fetch(alias):
            r = cli("bob", "fetch", "alice/" + alias)
            return json.loads(r.stdout) if not r.returncode else None
        snapshot = wait(lambda: fetch("fix"))
        assert Path(snapshot["path"]).read_bytes() == (work / "dsh.jsonl").read_bytes()
        assert fetch("fix")["cached"]
        events = wait(lambda: fetch("log"))
        assert json.loads(Path(events["path"]).read_bytes())["events"] == ["first", "second"]
        if mode != "none":
            assert not fetch("private")
        if mode in HEADERS:
            context = ssl.create_default_context(cafile=str(work / "ca.pem"))

            def request(method, alias, *credentials):
                conn = http.client.HTTPSConnection(endpoint, context=context, timeout=5)
                try:
                    conn.putrequest(method, "/v2/sessions/alice/" + alias)
                    conn.putheader("Bard-Node", "alice")
                    conn.putheader("Bard-Namespace", "demo")
                    for value in credentials:
                        conn.putheader(header, value)
                    conn.endheaders()
                    return conn.getresponse().status
                finally:
                    conn.close()

            secret = values[variables["bob"]]
            valid = secret
            if mode == "basic":
                valid = "Basic " + base64.b64encode(("service-bob:" + secret).encode()).decode()
            if mode == "bearer":
                valid = "Bearer " + secret
            assert request("GET", "fix") == 401
            assert request("GET", "fix", valid + "bad") == 401
            assert request("GET", "fix", valid, valid) == 401
            assert request("GET", "fix", valid) == 200
            assert request("GET", "private", valid) == 403
            assert request("PUT", "fix", valid) == 403
            assert all(v not in (work / "catalog.json").read_text() for v in values.values())
            # Keep Bob's existing cached bytes while rotating his Store secret.
            stop(service)
            replacement = dict(values)
            replacement[variables["bob"]] = secrets.token_hex(24)
            launch("store", store, secrets_env=replacement)

            def rotated():
                try:
                    return request("GET", "fix", valid) == 401
                except OSError:
                    return False
            wait(rotated)
            rejected = cli("bob", "fetch", "alice/fix")
            assert rejected.returncode and "401" in rejected.stderr, rejected
        print(f"Store {mode}, registry {'mtls' if tls_registry else 'none'} passed", flush=True)


with tempfile.TemporaryDirectory(prefix="bard-auth-") as tmp:
    for method in ("none", "mtls", *HEADERS):
        exercise(Path(tmp), method)
