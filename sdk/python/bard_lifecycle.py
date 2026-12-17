"""Local caller ordering for direct SDKs. I/O never owns the clock lock."""

from collections import OrderedDict
from secrets import token_hex
from threading import Lock
import time


class Lifecycle:
    def __init__(self, server, publisher):
        self.server = server
        self.publisher = publisher
        self.lock = Lock()
        self.roots = OrderedDict()
        self.owners = {}

    def _remember(self, alias, root, events):
        key = (alias, root)
        if key in self.roots:
            return  # Never reset a running clock on redelivery or stale recovery.
        state = {"seq": 0, "dispatch": set(), "fixed": {}}
        trace = root.split("/")[0]
        for e in events:
            if e["kind"] == "dispatch":
                state["dispatch"].add((alias, trace + "/" + e["span"]))
            elif e["kind"] in ("receive", "finish"):
                state["fixed"][e["kind"], e["parent"]] = {
                    k: e.get(k, 0) for k in ("span", "sequence", "recorded_at")
                }
            state["seq"] = max(state["seq"], e.get("sequence", 0))
        # Evict whole activations. An unknown handle requires explicit recovery.
        while len(self.owners) + 1 + len(state["dispatch"]) > 16384:
            old, dropped = self.roots.popitem(last=False)
            del self.owners[old]
            for handle in dropped["dispatch"]:
                del self.owners[handle]
        self.roots[key] = state
        self.owners[key] = key
        for handle in state["dispatch"]:
            self.owners[handle] = key

    def send(self, op, harness, params):
        alias = params["alias"]
        if op == "recover":
            query = dict(session=self.publisher + "/" + alias, harness=harness, anchor=params["invocation"])
            rows = self.server.post("/sdk/recover", query)
            if (
                not rows
                or len(rows) > 16384
                or rows[0]["kind"] != "open"
                or any(
                    e["session"] != query["session"]
                    or e["harness"] != harness
                    or e["trace"] != query["anchor"].split("/")[0]
                    for e in rows
                )
            ):
                raise RuntimeError("unexpected recovery scope")
            with self.lock:
                self._remember(alias, rows[0]["trace"] + "/" + rows[0]["span"], rows)
            return True

        fields = params["headers"].get("traceparent", "").split("-")
        trace, parent = fields[1:3] if len(fields) >= 4 else (token_hex(16), "")
        event = dict(span=token_hex(8), recorded_at=int(time.time()), sequence=0)
        if op != "open":
            handle = (alias, trace + "/" + parent)
            with self.lock:
                key = self.owners.get(handle)
                if key is None or (op == "receive") != (handle != key):
                    raise RuntimeError("unknown caller handle, recover the activation first")
                state = self.roots[key]
                self.roots.move_to_end(key)
                fixed = state["fixed"]
                if op == "dispatch" and ("finish", parent) in fixed:
                    raise RuntimeError("activation already finished")
                if (op, parent) in fixed:
                    event = fixed[op, parent]
                else:
                    if op == "dispatch" and len(self.owners) >= 16384:
                        raise RuntimeError("caller history capacity reached")
                    if op in ("dispatch", "receive"):
                        state["seq"] += 1
                        event["sequence"] = state["seq"]
                    if op == "dispatch":
                        child = (alias, trace + "/" + event["span"])
                        state["dispatch"].add(child)
                        self.owners[child] = key
                    else:
                        # An ambiguous transport failure must retry the same receipt.
                        fixed[op, parent] = event
        result = self.server.post(
            "/sdk/lifecycle", dict(params, op=op, harness=harness, trace=trace, **event)
        )
        if op == "open":
            with self.lock:
                self._remember(alias, result["span"], [])
        return result
