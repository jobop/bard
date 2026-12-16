"""Compare native JSONL sizes, verifying data-plane behavior independently."""
from collections import Counter
import hashlib
import json
import os
from pathlib import Path
import random
import secrets
import shutil
import subprocess
import sys
import time

roles = ["payments", "shipping", "billing", "inventory", "returns"]
root = Path(__file__).resolve().parents[1]
home = Path.home()
lab = home.parent.parent


def source(i):
    return f"s{i}.jsonl"


def generate():
    def row(text):
        return (json.dumps({"type": "user/message", "data": {"role": "user", "content": text}}) + "\n").encode()

    rng = random.Random(input())
    for i, role in enumerate(roles):
        code = rng.randbytes(6).hex()
        data = bytearray(('{"type":"session","version":4,"id":"s%d"}\n' % i).encode())
        for j in range(900):
            data += row(f"ATLAS-731 {role} approved rollout code {code}"
                        if j == 312 + i*77 else "audit sample " + rng.randbytes(512).hex())
        data += row("x" * (1048576 - len(data) - len(row(""))))
        assert len(data) == 1048576
        Path(source(i)).write_bytes(data)


def configure(mode):
    for name in ["server", "archive", "alice", "bob"]:
        config = json.loads(Path(name+".json").read_text().replace(":1740", ":2340"))
        if name == "alice":
            config.update(otlpListen="127.0.0.1:23431", publishSessions=mode != "unpublished")
            del config["sessions"]["fix"]
            config["sessions"]["review"]["nativeId"] = "review"
            for i, role in enumerate(roles):
                config["sessions"][f"s{i}"] = dict(harness="dsh", native=True, nativeId=f"s{i}",
                    path=str(lab/source(i)), readers=["bob"], description=role+" release approval owner")
        if name == "bob":
            config.update(otlpListen="127.0.0.1:23432", sessions={}, loadUpstream=mode != "off")
        Path(name+".cfg").write_text(json.dumps(config))


def command(node, *args, env=None, refuse=None):
    p = subprocess.run([lab/"bard", "--socket", node+".sock", *args], capture_output=True,
                       text=True, env=env, timeout=15)
    if refuse:
        assert p.returncode and refuse in p.stderr, (args, p.stderr)
        return
    p.check_returncode()
    return json.loads(p.stdout)


def consumer(mode, carrier, live, codes, hashes, baggage=""):
    home = Path.home()
    if baggage:
        home = home/("worker-" + secrets.token_hex(4))
        (home/"work").mkdir(parents=True)
    session_dir = home/"sessions"
    session_dir.mkdir()
    ctx = dict(HOME=str(home), PATH=str(home/"bin")+":"+os.environ["PATH"],
               BARD_TRACEPARENT=carrier, BARD_OTLP_PORT="23432", BARD_SOCKET=str(Path("bob.sock").resolve()))
    if baggage:
        ctx["BARD_BAGGAGE"] = baggage
    if not live:
        subprocess.run(["node", "--input-type=module", "-e",
                        "import {setup} from './plugins/sdk.js'; const p=setup('pi'); p.open(process.env.BARD_TRACEPARENT); await p.flush()"],
                       cwd=root, env=ctx, check=True)
        return {}
    (home/"bin").mkdir()
    (home/"bin/bard").symlink_to(lab/"bard")
    pi = home/".pi/agent"
    (pi/"skills/bard").mkdir(parents=True)
    shutil.copy(lab/"package/SKILL.md", pi/"skills/bard/SKILL.md")
    shutil.copy(lab/"package/pi.js", home/"pi.js")
    model = os.environ["BARD_TEST_MODEL"]
    (pi/"models.json").write_text(json.dumps({"providers": {"bridge": {
        "api": "openai-completions", "apiKey": "local", "baseUrl": os.environ["BARD_TEST_MODEL_URL"],
        "models": [{"id": model, "name": "live", "contextWindow": 64000, "maxTokens": 4096}]}}}))
    ctx.update(PI_CODING_AGENT_DIR=str(pi))
    prompt = ("Take over ATLAS-731. The handoff omitted five approved rollout codes. "
              "Report one short line each for payments, shipping, billing, inventory and returns. "
              "Use UNKNOWN for any unavailable code. Use only the task handoff and its supporting records. "
              "If access is disabled or unavailable, stop searching and report UNKNOWN. Do not guess.")
    prompt += (" Run the exact command `bard upstream` once, on its own. Use `bard fetch NODE/ALIAS` for each readable source. "
               "Only search ATLAS-731 in those files with `grep ATLAS-731 PATH`. "
               "Do not inspect other files, directories or environment variables.")
    audit = home/"audit.jsonl"
    audit.touch()
    ctx["MEMORY_AUDIT"] = str(audit)
    shutil.copy(root/"scripts/memory-guard.mjs", home/"guard.mjs")
    subprocess.run(["pi", "--offline", "-nc", "--session-dir", session_dir,
                    "--tools", "read,bash,grep", "-e", home/"guard.mjs", "-e", home/"pi.js",
                    "--provider", "bridge", "--model", model, "-p", prompt],
                   cwd=home/"work", env=ctx, stdin=subprocess.DEVNULL, capture_output=True,
                   timeout=240, check=True, text=True)
    session, = session_dir.glob("*.jsonl")
    rows = [json.loads(line) for line in session.read_text().splitlines()]
    messages = [r["message"] for r in rows if r["type"] == "message"]
    replies = [m for m in messages if m["role"] == "assistant"]
    assert replies and all(m["model"] == model and m.get("stopReason") not in ("error", "aborted") for m in replies)
    results = [c.get("text", "") for m in messages if m["role"] == "toolResult" for c in m["content"]]
    answer = " ".join(c.get("text", "") for c in replies[-1]["content"])
    verified = sum(any(role in line.lower() and code in line for line in answer.splitlines())
                   and any(code in text for text in results) for role, code in codes.items())
    cached = list(Path("bob.sock.cache").glob("*.snapshot"))
    digests = {hashlib.sha256(path.read_bytes()).hexdigest() for path in cached}
    assert digests <= set(hashes.values())
    assert all(hashes[f"alice/s{i}"] in digests for i, role in enumerate(roles) if codes[role] in answer)
    size = sum(f.stat().st_size for f in cached)
    events = [json.loads(line) for line in audit.read_text().splitlines()]
    fetched = [e for e in events if "session" in e]
    assert all(hashes[e["session"]] == e["version"] and e["version"] in digests for e in fetched)
    if mode != "on":
        assert not fetched and not any(code in session.read_text() for code in codes.values())
        assert baggage or not size
    unknown = sum(any(role in line.lower() and "UNKNOWN" in line.upper() for line in answer.splitlines())
                  for role in roles)
    return dict(model=model, session_bytes=session.stat().st_size, tool_bytes=sum(len(t.encode()) for t in results),
                invocation_misses=sum("unknown invocation in cached topology" in text for text in results),
                tool_errors=sum(bool(m.get("isError")) for m in messages if m["role"] == "toolResult"),
                requests=len(replies), peak_tokens=max(m["usage"]["totalTokens"] for m in replies),
                cache_bytes=size, files=len({e["session"] for e in fetched}), verified_codes=verified, unknown=unknown,
                downloaded_bytes=sum(e["size"] for e in fetched if not e["cached"]),
                statuses=[e["status"] for e in events if "status" in e],
                blocked=sum(bool(e.get("blocked")) for e in events),
                blocked_operations=Counter(e["operation"] for e in events if e.get("blocked")),
                skill_read=any("bard fetch NODE/ALIAS" in t for t in results),
                guided=True, saw_status=any("upstream_status" in t for t in results),
                compactions=sum(r["type"] == "compaction" for r in rows))


def trial(mode, number, carrier, live):
    # Never leave the answer key, an upstream file, or a previous trial in the
    # consumer workspace. Only the in-memory archive retains published bytes.
    inputs = [(lab/source(i)).read_bytes() for i in range(len(roles))]
    codes = {role: json.loads(data.splitlines()[313 + 77*i])["data"]["content"].split()[-1]
             for i, (role, data) in enumerate(zip(roles, inputs))}
    hashes = {f"alice/s{i}": hashlib.sha256(data).hexdigest() for i, data in enumerate(inputs)}
    digest = hashlib.sha256(b"".join(inputs)).hexdigest()
    for i in range(len(roles)):
        if mode != "unpublished":
            published = command("alice", "upload", f"alice/s{i}")
            assert published["meta"]["size"] == 1048576
        (lab/source(i)).unlink()
    # Let the source switch from live snapshots to its archive before delegation.
    if live:
        time.sleep(2)
    if mode == "paired":
        pair = json.loads(carrier)
        assert pair["true"]["traceparent"].split("-")[1] == pair["false"]["traceparent"].split("-")[1]
        assert pair["true"]["traceparent"] != pair["false"]["traceparent"]
        assert json.loads(Path("bob.cfg").read_text())["loadUpstream"] is True
        for flag in (["true", "false"] if int(number) % 2 else ["false", "true"]):
            branch = pair[flag]
            assert branch["baggage"] == "bard.load_upstream=" + flag
            verify("on" if flag == "true" else "off", number, branch["traceparent"], live,
                   codes, hashes, inputs, digest, branch["baggage"])
    else:
        verify(mode, number, carrier, live, codes, hashes, inputs, digest)


def verify(mode, number, carrier, live, codes, hashes, inputs, digest, baggage=""):
    result = consumer(mode, carrier, live, codes, hashes, baggage)
    invocation = "/".join(carrier.split("-")[1:3])
    # Exercise the first lookup immediately after OTLP delivery. A topology
    # poll here would hide the registration race that a fast agent encounters.
    if not live and baggage:
        started = time.monotonic()
        early = command("bob", "upstream", env=dict(os.environ, BARD_INVOCATION=invocation, BARD_BAGGAGE=baggage))
        result.update(first_status=early["upstream_status"], first_ms=round(1000*(time.monotonic()-started)))
        assert result["first_status"] == ("available" if mode == "on" else "disabled"), result
        assert sum(m["readable"] for m in early.get("sessions", {}).values()) == (5 if mode == "on" else 0)
    for _ in range(100):
        graph = command("bob", "topology")
        call = graph.get("calls", {}).get(invocation, {})
        if len(call.get("prior", [])) == 5:
            break
        time.sleep(.2)
    assert sorted(call.get("prior", [])) == [f"alice/s{i}" for i in range(5)], call
    if baggage:
        assert bool(call.get("upstream_disabled")) == (mode == "off")
        result.update(baggage=baggage, invocation=invocation, prior=sorted(call["prior"]))
    # Recheck with just the invocation ID and no incoming baggage.
    env = dict(os.environ, BARD_INVOCATION=invocation)
    view = command("bob", "upstream", env=env)
    status = view["upstream_status"]
    expected = {"on": "available", "off": "disabled", "unpublished": "no_readable_sessions"}
    assert status == expected[mode], status
    assert sum(m["readable"] for m in view.get("sessions", {}).values()) == (5 if mode == "on" else 0)
    if mode == "unpublished":
        assert not command("alice", "local")
        command("alice", "upload", "alice/s0", refuse="publication disabled")
        command("alice", "finalize", "alice/s0", "--snapshot-only", refuse="publication disabled")
        command("bob", "fetch", "alice/s0", env=env, refuse="access denied")
    elif mode == "off":
        command("bob", "fetch", "alice/s0", env=env, refuse="loading disabled")
        command("bob", "fetch", "alice/s0", "--version", hashes["alice/s0"], env=env, refuse="loading disabled")
    else:
        item = command("bob", "fetch", "alice/s0", env=env)
        assert Path(item["path"]).read_bytes() == inputs[0]
    print(json.dumps(dict(mode=mode, round=int(number), status=status, fixture=digest, **result)), flush=True)
    if live:
        assert not result["invocation_misses"], "first query missed a new invocation"
        assert status in result["statuses"], "model did not check the active upstream"
        if mode == "on":
            assert result["downloaded_bytes"] == 5 * 1048576
            assert result["files"] == result["verified_codes"] == len(roles), "incomplete read"
        else:
            assert result["unknown"] == len(roles), "missing fallback"


if __name__ == "__main__":
    if sys.argv[1] == "generate":
        generate()
    elif sys.argv[1] == "configure":
        configure(sys.argv[2])
    else:
        trial(*sys.argv[2:5], sys.argv[5] == "1")
