"""Eight user turns. All experiment metadata stays on the controller."""

import base64
import hashlib
import json
import os
import re
import time

import httpx
from plan import (
    ACCEPTANCE,
    RESUME,
    HARNESSES,
    NODES,
    planned_turns,
    save,
    check_call,
    check_trace,
)


class Trial:
    def __init__(self, fleet, delivery=None, *, request_source=False):
        self.turns = planned_turns(request_source)
        self.delivery = delivery
        self.limit = int(os.getenv("BARD_SQUAD_MAX_REQUESTS", "96"))
        if self.limit <= 0:
            raise ValueError("BARD_SQUAD_MAX_REQUESTS must be positive")
        self.fleet = fleet
        self.out = fleet.output
        self.history = []
        self.aliases = {}
        self.versions = {}
        self.keys = []
        self.last = 0
        self.http = httpx.Client(timeout=105, follow_redirects=False)
        self.endpoint = os.getenv(
            "BARD_MODEL_URL", "https://api.siliconflow.cn/v1"
        ).rstrip("/")
        self.token = os.environ["SILICONFLOW_API_KEY"]

    def relay(self, data):
        # Only the model and generation parameters are translated. No
        # experiment description, prior answer or hint enters the messages.
        body = {
            **data,
            "model": self.fleet.model,
            "max_tokens": 8192,
            "enable_thinking": False,
        }
        body.pop("max_completion_tokens", None)
        if body.get("stream"):
            body["stream_options"] = {"include_usage": True}
        content = json.dumps(body, ensure_ascii=False)
        if (
            self.token in content
            or os.environ["E2B_API_KEY"] in content
            or re.search(
                r"BEGIN (?:RSA |EC )?PRIVATE KEY|e2b_[a-zA-Z0-9]{30,}", content
            )
        ):
            raise ValueError("secret in model payload")
        time.sleep(max(0, self.last + 3 - time.monotonic()))
        self.last = time.monotonic()
        r = self.http.post(
            self.endpoint + "/chat/completions",
            json=body,
            headers={"Authorization": "Bearer " + self.token},
        )
        if r.status_code != 200:
            raise RuntimeError("model HTTP " + str(r.status_code))
        return {
            "status": 200,
            "mime": r.headers["content-type"],
            "body": base64.b64encode(r.content).decode(),
        }

    def run(self):
        while len(self.history) < len(self.turns):
            self.turn()
        return self.history

    def turn(self):
        index = len(self.history) + 1
        node, prompt = self.turns[index - 1]
        harness = HARNESSES[NODES.index(node)]
        rpc = self.fleet.rpc
        label = f"t{index}"
        pinned = (
            self.delivery.checkout(index, node)
            if self.delivery and self.delivery.available and 2 <= index <= ACCEPTANCE
            else None
        )
        options = {}
        if index in RESUME:
            # This fixture uses a single linear conversation per worker.
            # Select its checkpoint from before acceptance, independently of
            # the expected round numbers used by the offline checker.
            branch = self.history[:ACCEPTANCE]
            session_id = self.aliases[node]
            anchor = next(r for r in reversed(branch) if r["session"] == session_id)
            options = dict(
                resume=f"t{anchor['index']}", after=f"t{branch[-1]['index']}"
            )
        carrier = rpc("n1", "dispatch", id=label, **options)["traceparent"]
        trace, span = carrier.split("-")[1:3]
        key = trace + "/" + span
        check_trace(index, key, self.keys)
        print(index, harness, prompt, flush=True)
        packets = []
        result = rpc(node, "job", prompt=prompt, traceparent=carrier)
        return self.finish(index, key, pinned, packets, result)

    def finish(self, index, key, pinned, packets, result):
        node, prompt = self.turns[index - 1]
        harness = HARNESSES[NODES.index(node)]
        rpc = self.fleet.rpc
        label = f"t{index}"
        while True:
            if result["instance"] != self.fleet.instances[node]:
                raise RuntimeError("resident process changed")
            if result["type"] == "idle":
                result = rpc(node, "next")
                continue
            if result["type"] == "failure":
                raise RuntimeError(result["error"])
            if result["type"] == "result":
                break
            if result["type"] != "model":
                raise RuntimeError("unexpected worker request")
            if len(packets) >= self.limit:
                rpc(node, "reply", id=result["id"], response={"status": 400})
                raise RuntimeError(
                    f"turn {index} reached the configured limit of {self.limit} requests"
                )
            data = result["data"]
            packets.append(data["messages"])
            save(self.out / f"{index}-requests.json", packets)
            print("  model request", len(packets), flush=True)
            response = self.relay(data)
            result = rpc(node, "reply", id=result["id"], response=response)
        if pinned:
            if any(
                result["before"].get(path) != digest
                for path, digest in self.delivery.files.items()
            ):
                raise RuntimeError("worker did not see the delivered revision")
            result["checkout"] = pinned
        save(self.out / f"{index}-result.json", result)
        if not packets or not any(
            prompt in json.dumps(m, ensure_ascii=False)
            for messages in packets
            for m in messages
            if m["role"] == "user"
        ):
            raise RuntimeError("user turn not observed")
        alias = (
            node
            + "/otel-"
            + hashlib.sha256((harness + "\0" + result["native"]).encode()).hexdigest()[
                :32
            ]
        )
        if self.aliases.setdefault(node, alias) != alias:
            raise RuntimeError("native session was replaced")
        # The controller never supplies a graph. Check the real registry's
        # result and the exact version observed by each downstream fetch.
        previous = self.versions.get(alias)
        stable = None
        for _ in range(15):
            time.sleep(2)
            g = rpc(node, "graph")
            call = g.get("calls", {}).get(key, {})
            meta = g.get("sessions", {}).get(alias, {})
            if (
                call.get("callee") == alias
                and meta.get("readable")
                and meta.get("version") not in (None, previous)
            ):
                if stable == meta["version"]:
                    break
                stable = meta["version"]
            else:
                stable = None
        else:
            save(self.out / f"{index}-graph.json", g)
            raise RuntimeError(
                f"{label}: native publication or matching invocation missing"
            )
        return self.commit(index, node, harness, alias, key, result, packets, g)

    def commit(self, index, node, harness, alias, key, result, packets, g):
        save(self.out / f"{index}-graph.json", g)
        want = check_call(index, key, self.history, g, alias)
        from report import verify_direct

        observed = verify_direct(
            self.fleet.boxes[node],
            packets,
            self.turns[index - 1][1],
            result["ops"],
            want,
        )
        if observed:
            save(self.out / f"{index}-direct.json", observed)
        version = g["sessions"][alias]["version"]
        row = dict(
            index=index,
            node=node,
            harness=harness,
            prompt=self.turns[index - 1][1],
            key=key,
            session=alias,
            version=version,
            expected=sorted(want),
            requests=len(packets),
            changed=result["before"] != result["after"],
            ops=result["ops"],
        )
        if (
            self.delivery
            and index <= ACCEPTANCE
            and (node == "n2" or (index == 1 and self.delivery.include_prototype))
        ):
            row["published"] = self.delivery.publish(
                index, key.split("/")[0], result["after"]
            )
        if result.get("checkout"):
            row["checkout"] = result["checkout"]
        self.fleet.rpc("n1", "receipt", id=f"t{index}")
        self.keys.append(key)
        self.versions[alias] = version
        self.history.append(row)
        save(self.out / "history.json", self.history)
        print(
            "  done",
            index,
            [x.get("op") for x in result["ops"]],
            "workspace changed",
            row["changed"],
            flush=True,
        )
