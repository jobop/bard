#!/usr/bin/env bash
# Exercise real loopback OTLP, automatic publication and cold process recovery.
set -euo pipefail
cd "$(dirname "$0")/.."
lab=$(mktemp -d)
trap 'rm -rf "$lab"' EXIT
go build -buildvcs=false -o "$lab/bard" ./cmd/bard
cd "$lab"
export HOME=$lab
unset BARD_SOCKET BARD_WEB_ENABLED
python3 - <<'PY'
import hashlib, json, os, pathlib, socket, sqlite3, subprocess, time, urllib.request
from contextlib import ExitStack
P = pathlib.Path
count = int(os.getenv("SESSIONS","1000"))
payload = int(os.getenv("BODY_BYTES","16384"))
assert 257 <= count <= 8192 and 0 <= payload <= 65536
root = P("files").resolve()
root.mkdir()
def port():
    with socket.socket() as s:
        s.bind(("127.0.0.1",0))
        return "127.0.0.1:" + str(s.getsockname()[1])
server, otlp, store = port(), port(), port()
cfg = dict(auth=dict(mode="none"),server=server,storage=dict(type="http",endpoint=store),publisher="scale",namespace="test",otlpListen=otlp,syncSeconds=1,
           autoPublish=dict(pi=dict(path=str(root),native=True)))
P("node.json").write_text(json.dumps(cfg))
def alias(i):
    return "scale/otel-" + hashlib.sha256(("pi\0"+str(i)).encode()).hexdigest()[:32]
def path(i):
    return root / f"history_{i}.jsonl"
def write(i, marker):
    path(i).write_text(json.dumps(dict(type="session",id=str(i),marker=marker,padding="x"*payload))+"\n")
def span(i):
    def attr(key,value):
        return dict(key=key,value=dict(stringValue=value))
    return dict(name="bard.open",traceId=f"{i+1:032x}",spanId=f"{i+1:016x}",
                attributes=[attr("bard.harness","pi"),attr("gen_ai.conversation.id",str(i))])
for i in range(count):
    write(i,"first")
def cli(*args):
    return json.loads(subprocess.check_output(["./bard","--socket","test.sock",*args],stderr=subprocess.DEVNULL,timeout=15))
def graph():
    return cli("topology").get("sessions",{})
def wait(test):
    until=time.monotonic()+90
    while time.monotonic()<until:
        try:
            if test(): return
        except (OSError, subprocess.SubprocessError,ValueError,KeyError):
            pass
        time.sleep(.2)
    raise TimeoutError(P("log").read_text()[-1200:])
with ExitStack() as cleanup:
    log=cleanup.enter_context(open("log","wb"))
    def start(*args):
        p=subprocess.Popen(["./bard",*args],stdout=log,stderr=log)
        def stop():
            if p.poll() is None: p.kill()
            p.wait()
        cleanup.callback(stop)
        return p
    def daemon():
        return start("--socket","test.sock","daemon","--no-install","node.json")
    start("store","--auth","none","--listen",store,"--namespace","test")
    start("server","--auth","none","--listen",server,"--namespace","test","--store",store)
    d=daemon()
    wait(lambda: not cli("topology")["stale"])
    start_at=time.monotonic()
    for offset in range(0,count,256):
        rows=[span(i) for i in range(offset,min(count,offset+256))]
        data=dict(resourceSpans=[dict(scopeSpans=[dict(scope=dict(name="bard.discovery"),spans=rows)])])
        req=urllib.request.Request("http://"+otlp+"/v1/traces",json.dumps(data).encode(),{"Content-Type":"application/json"})
        with urllib.request.urlopen(req,timeout=20) as reply:
            assert reply.status==200
    wait(lambda:sum(m.get("retrieval")=="http" and m.get("readable") for m in graph().values())==count)
    elapsed=time.monotonic()-start_at
    target=alias(count-1)
    first=alias(0)
    assert cli("local")[first]["version"]==hashlib.sha256(path(0).read_bytes()).hexdigest()
    def verify(i):
        cached=cli("fetch",alias(i))
        assert P(cached["path"]).read_bytes()==path(i).read_bytes()
    verify(0)
    verify(count-1)
    write(count-1,"changed")
    changed=hashlib.sha256(path(count-1).read_bytes()).hexdigest()
    wait(lambda:graph()[target]["version"]==changed)
    verify(count-1)
    rss=next((line.split()[1] for line in P(f"/proc/{d.pid}/status").read_text().splitlines() if line.startswith("VmRSS:")),None) if P("/proc").exists() else None
    before_bytes=sum(f.stat().st_size for f in root.glob("*.jsonl"))
    d.kill()
    d.wait()
    with sqlite3.connect("test.sock.sources.db") as db:
        assert db.execute("pragma integrity_check").fetchone()[0]=="ok"
        assert db.execute("select count(*) from sources").fetchone()[0]==count
    saved = path(1).read_bytes()
    path(1).unlink()
    start_at=time.monotonic()
    d=daemon()
    def recovered():
        g=cli("topology")
        lost=g.get("sessions",{}).get(alias(1),{})
        # The stored snapshot must outlive the native file.
        return (not g["stale"] and lost.get("retrieval")=="http" and lost["readable"]
                and g["sessions"][target]["version"]==changed and len(cli("local"))==count-1)
    wait(recovered)
    restart=time.monotonic()-start_at
    verify(0)
    verify(count-1)
    assert P(cli("fetch",alias(1))["path"]).read_bytes()==saved
    print(json.dumps(dict(sessions=count,source_bytes=before_bytes,initial_s=round(elapsed,3),rss_kib=rss,restart_s=round(restart,3),after_restart=len(cli("local")))))
PY
