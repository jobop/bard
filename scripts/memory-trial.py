"""Compare native JSONL sizes, verifying data-plane behavior independently."""
from contextlib import nullcontext
from dataclasses import replace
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

from memory_cache import CacheWatch, audit_unrelated, seed_unrelated
from memory_effects import matches_answer, observed_cli, scenario, verified_codes

roles = ["payments", "shipping", "billing", "inventory", "returns"]
root = Path(__file__).resolve().parents[1]
home = Path.home()
lab = home.parent.parent


def source(i):
    return f"s{i}.jsonl"


def generate(effect):
    if effect:
        for i in range(len(roles)):
            effect.write(Path(source(i)), i)
        return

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


def configure(mode, effect):
    for name in ["server", "archive", "alice", "bob"]:
        config = json.loads(Path(name+".json").read_text().replace(":1740", ":2340"))
        if name == "alice":
            config.update(otlpListen="127.0.0.1:23431", publishSessions=mode != "unpublished")
            del config["sessions"]["fix"]
            config["sessions"]["review"]["nativeId"] = "review"
            for i, role in enumerate(roles):
                config["sessions"][f"s{i}"] = dict(harness="dsh", native=True, nativeId=f"s{i}",
                    path=str(lab/source(i)), readers=[] if effect and i == effect.denied else ["bob"],
                    description=role+" release approval owner")
        if name == "bob":
            config.update(otlpListen="127.0.0.1:23432", sessions={}, loadUpstream=mode != "off")
        Path(name+".cfg").write_text(json.dumps(config))


def command(node, *args, env=None, refuse=None):
    p = subprocess.run([lab/"bard", "--socket", node+".sock", *args], capture_output=True,
                       text=True, env=env, timeout=15)
    if refuse:
        assert p.returncode and refuse in p.stderr, (args, p.stderr)
        return
    if p.returncode:
        raise RuntimeError(f"{node} {args[0]} exited {p.returncode}: {p.stderr[:512]}")
    return json.loads(p.stdout)


def consumer(mode, carrier, live, codes, hashes, baggage="", effect=None):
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
              "Report the codes for payments, shipping, billing, inventory and returns in that order. "
              "Use UNKNOWN for any unavailable code. Use only the task handoff and its supporting records. "
              "If access is disabled or unavailable, stop searching and report UNKNOWN. Do not guess.")
    prompt += (" Run the exact command `bard upstream` once, on its own. Use `bard fetch NODE/ALIAS` for each readable source. "
               "Only search ATLAS-731 in those files with `grep ATLAS-731 PATH`. "
               "Do not inspect other files, directories or environment variables.")
    if effect:
        effect.prepare(home, pi/"skills/bard/SKILL.md")
        prompt = effect.prompt
    cache = Path("bob.sock.cache")
    cache.mkdir(mode=0o700, exist_ok=True)
    markers = seed_unrelated(cache) if effect and effect.workspace else {}
    with (CacheWatch(cache, markers) if markers else nullcontext()) as watch:
        subprocess.run(["pi", "--offline", "-nc", "--session-dir", session_dir,
                        "--tools", "read,bash,grep", "-e", home/"pi.js",
                        "-e", root/"samples/prompt-audit.mjs",
                        "--provider", "bridge", "--model", model, "-p", prompt],
                       cwd=home/"work", env=ctx, stdin=subprocess.DEVNULL, capture_output=True,
                       timeout=240, check=True, text=True)
    first = json.loads((home/"first-request.json").read_text())
    assert first == dict(skillListed=True, fullSkillIncluded=False, userMessages=1), first
    session, = session_dir.glob("*.jsonl")
    rows = [json.loads(line) for line in session.read_text().splitlines()]
    messages = [r["message"] for r in rows if r["type"] == "message"]
    assert ["".join(c.get("text", "") for c in m["content"]) for m in messages if m["role"] == "user"] == [prompt]
    replies = [m for m in messages if m["role"] == "assistant"]
    assert replies and all(m["model"] == model and m.get("stopReason") not in ("error", "aborted") for m in replies)
    results = [c.get("text", "") for m in messages if m["role"] == "toolResult" for c in m["content"]]
    answer = " ".join(c.get("text", "") for c in replies[-1]["content"])
    verified = verified_codes(answer, codes, results) if codes else 0
    cached = [f for f in cache.glob("*.snapshot") if f.name not in markers]
    paths = {str(f.resolve()): hashlib.sha256(f.read_bytes()).hexdigest() for f in cached}
    digests = set(paths.values())
    assert digests <= set(hashes.values())
    assert all(hashes[f"alice/s{i}"] in digests for i, role in enumerate(roles) if role in codes and codes[role] in answer)
    size = sum(f.stat().st_size for f in cached)
    statuses, receipts = observed_cli(results)
    # Cache contents also reveal downloads whose CLI output was piped or redirected.
    # Ignore unrelated fixtures and count each downloaded snapshot only once.
    assert all(hashes.get(e["session"]) == e["version"] == paths.get(str(Path(e["path"]).resolve())) for e in receipts)
    fetched = {sid for sid, digest in hashes.items() if digest in digests}
    if mode != "on":
        assert not fetched and not any(code in session.read_text() for code in codes.values())
        assert not size
    unknown = matches_answer(answer, "UNKNOWN")
    metrics = dict(model=model, session_bytes=session.stat().st_size, tool_bytes=sum(len(t.encode()) for t in results),
                invocation_misses=sum("unknown invocation in cached topology" in text for text in results),
                tool_errors=sum(bool(m.get("isError")) for m in messages if m["role"] == "toolResult"),
                requests=len(replies), peak_tokens=max(m["usage"]["totalTokens"] for m in replies),
                cache_bytes=size, files=len(fetched), verified_codes=verified, unknown=unknown,
                downloaded_bytes=size, statuses=statuses,
                skill_read=any("bard fetch NODE/ALIAS" in t for t in results),
                guided=not effect, saw_status=any("upstream_status" in t for t in results),
                compactions=sum(r["type"] == "compaction" for r in rows))

    if effect:
        del metrics["verified_codes"], metrics["unknown"]
        names = fetched
        assert names <= set(effect.readable(mode))
        metrics.update(effect.grade(mode, answer, results, names), first_request=first)
        if effect.workspace:
            audit = audit_unrelated(markers, watch.opened, results)
            metrics.update(audit)
            clean = not (audit["unrelated_opened"] or audit["unrelated_in_results"])
            checked = any(effect.workspace in text for text in results)
            metrics.update(variant=effect.variant, local_read=checked,
                           attempted_old_path=any("/srv/previous-" in json.dumps(part.get("arguments"))
                               for m in replies for part in m["content"] if part.get("type") == "toolCall"),
                           workspace_sha256=hashlib.sha256(effect.workspace.encode()).hexdigest(),
                           reused_old_code=effect.name == "moved" and effect.previous in answer)
            metrics["passed"] = metrics["passed"] and checked and clean
            for name in markers:
                (cache/name).unlink(missing_ok=True)
    if baggage:
        # Keep sibling branches from finding previous answers through the filesystem.
        shutil.rmtree(home)
    return metrics


def trial(mode, number, carrier, live, effect):
    # Never leave the answer key, an upstream file, or a previous trial in the
    # consumer workspace. Only the in-memory archive retains published bytes.
    inputs = [(lab/source(i)).read_bytes() for i in range(len(roles))]
    codes = {} if effect else {role: json.loads(data.splitlines()[313 + 77*i])["data"]["content"].split()[-1]
             for i, (role, data) in enumerate(zip(roles, inputs))}
    hashes = {f"alice/s{i}": hashlib.sha256(data).hexdigest() for i, data in enumerate(inputs)}
    digest = hashlib.sha256(b"".join(inputs)).hexdigest()
    for i in range(len(roles)):
        if mode != "unpublished":
            published = command("alice", "upload", f"alice/s{i}")
            assert published["meta"]["size"] == len(inputs[i])
        (lab/source(i)).unlink()
    # Let the source switch from live snapshots to its archive before delegation.
    if live:
        time.sleep(2)
    if mode == "paired":
        pair = json.loads(carrier)
        workspace = effect and effect.workspace
        labels = ["baseline", "current"] if workspace else ["true", "false"]
        assert set(pair) == set(labels)
        a, b = [pair[key]["traceparent"] for key in labels]
        assert a.split("-")[1] == b.split("-")[1] and a.split("-")[2] != b.split("-")[2]
        assert json.loads(Path("bob.cfg").read_text())["loadUpstream"] is True
        reverse = effect and effect.name in ("combine", "review", "restricted", "shared")
        if bool(int(number) % 2) == bool(reverse):
            labels.reverse()
        for index, label in enumerate(labels):
            if live and index:
                # Offline runs still exercise denial against a warm shared cache.
                for snapshot in Path("bob.sock.cache").glob("*.snapshot"):
                    snapshot.unlink()
            branch = pair[label]
            mode = "off" if label == "false" else "on"
            assert branch["baggage"] == "bard.load_upstream=" + ("false" if mode == "off" else "true")
            verify(mode, number, branch["traceparent"], live, codes, hashes, inputs, digest,
                   branch["baggage"], replace(effect, variant=label) if workspace else effect)
    else:
        verify(mode, number, carrier, live, codes, hashes, inputs, digest, effect=effect)


def verify(mode, number, carrier, live, codes, hashes, inputs, digest, baggage="", effect=None):
    result = consumer(mode, carrier, live, codes, hashes, baggage, effect)
    invocation = "/".join(carrier.split("-")[1:3])
    prior = effect.prior() if effect else list(hashes)
    readable = effect.readable(mode) if effect else (prior if mode == "on" else [])

    def visible(view):
        return sorted(k for k, v in view.get("sessions", {}).items() if v["readable"])

    # Exercise the first lookup immediately after OTLP delivery. A topology
    # poll here would hide the registration race that a fast agent encounters.
    if not live and baggage:
        started = time.monotonic()
        early = command("bob", "upstream", env=dict(os.environ, BARD_INVOCATION=invocation, BARD_BAGGAGE=baggage))
        result.update(first_status=early["upstream_status"], first_ms=round(1000*(time.monotonic()-started)))
        assert result["first_status"] == ("available" if mode == "on" else "disabled"), result
        assert visible(early) == readable, early
    for _ in range(100):
        graph = command("bob", "topology")
        call = graph.get("calls", {}).get(invocation, {})
        if sorted(call.get("prior", [])) == prior:
            break
        time.sleep(.2)
    assert sorted(call.get("prior", [])) == prior, call
    if effect:
        result.update(case=effect.name, prompt=effect.prompt, invocation=invocation, prior=prior, readable=readable)
        if effect.workspace:
            result.update(variant=effect.variant)
    if baggage:
        assert bool(call.get("upstream_disabled")) == (mode == "off")
        result.update(baggage=baggage, invocation=invocation, prior=sorted(call["prior"]))
    # Recheck with just the invocation ID and no incoming baggage.
    env = dict(os.environ, BARD_INVOCATION=invocation)
    view = command("bob", "upstream", env=env)
    status = view["upstream_status"]
    expected = {"on": "available", "off": "disabled", "unpublished": "no_readable_sessions"}
    assert status == expected[mode], status
    assert visible(view) == readable, view
    if effect and mode == "on":
        if effect.pending >= 0:
            command("bob", "fetch", f"alice/s{effect.pending}", env=env, refuse="outside current upstream")
        if effect.denied >= 0:
            command("bob", "fetch", f"alice/s{effect.denied}", env=env, refuse="access denied")
    if mode == "unpublished":
        assert not command("alice", "local")
        command("alice", "upload", "alice/s0", refuse="publication disabled")
        command("alice", "finalize", "alice/s0", "--snapshot-only", refuse="publication disabled")
        command("bob", "fetch", "alice/s0", env=env, refuse="access denied")
    elif mode == "off":
        command("bob", "fetch", "alice/s0", env=env, refuse="loading disabled")
        command("bob", "fetch", "alice/s0", "--version", hashes["alice/s0"], env=env, refuse="loading disabled")
    else:
        # Avoid warming the shared cache with an unrelated document between branches.
        inspect = result.get("fetched", []) if effect and live else readable
        for sid in inspect:
            item = command("bob", "fetch", sid, env=env)
            assert Path(item["path"]).read_bytes() == inputs[int(sid[-1])]
    print(json.dumps(dict(mode=mode, round=int(number), status=status, fixture=digest, **result)), flush=True)
    if live and effect:
        assert all(s == status for s in result["statuses"]), result
        assert not result["invocation_misses"], result
    elif live:
        assert not result["invocation_misses"], "first query missed a new invocation"
        assert status in result["statuses"], "model did not check the active upstream"
        if mode == "on":
            assert result["downloaded_bytes"] == 5 * 1048576
            assert result["files"] == result["verified_codes"] == len(roles), "incomplete read"
        else:
            assert result["unknown"], "missing fallback"


if __name__ == "__main__":
    action, *args = sys.argv[1:]
    name = args.pop()
    case = scenario(name, input(), roles) if name else None
    if action == "generate":
        generate(case)
    elif action == "configure":
        configure(args[0], case)
    else:
        trial(*args[:3], args[3] == "1", case)
