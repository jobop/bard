"""Online registry and topic-scoped, directed collaboration graph."""
import hashlib
import json
import secrets

from .protocol import name, page
from .wire import Error


class Registry:
    def __init__(self, config):
        self.nodes = config["nodes"]
        self.edges = config.get("edges", [])
        self.online = {}
        tokens = set()
        for node, spec in self.nodes.items():
            name(node)
            name(spec["topic"])
            token = spec["token"]
            if len(token) < 24 or token in tokens or not token.isascii():
                raise Error("use unique random ASCII tokens of at least 24 characters")
            tokens.add(token)
        for src, relation, dst in self.edges:
            if relation not in ("delegates", "depends_on", "hands_off", "forked_from"):
                raise Error("invalid relation")
            for endpoint in (src, dst):
                owner, alias = endpoint.split("/")
                name(alias)
                if owner not in self.nodes:
                    raise Error("unknown owner")
            if not self.same_topic(src.split("/")[0], dst.split("/")[0]):
                raise Error("cross-topic edge")

    def same_topic(self, a, b):
        return self.nodes[a]["topic"] == self.nodes[b]["topic"]

    def authenticate(self, node, token):
        if node not in self.nodes or not secrets.compare_digest(self.nodes[node]["token"], token):
            raise Error("authentication failed")

    def topology(self, node, since):
        sessions = {}
        for owner, (_, catalog) in self.online.items():
            if not self.same_topic(node, owner):
                continue
            for sid, meta in catalog.items():
                sessions[sid] = dict(provider=meta["provider"], version=meta["version"],
                                     count=meta["count"], readable=node == owner or node in meta["readers"])
        edges = [e for e in self.edges if e[0] in sessions and e[2] in sessions]
        view = dict(topic=self.nodes[node]["topic"], sessions=sessions, edges=edges)
        version = hashlib.sha256(json.dumps(view, sort_keys=True).encode()).hexdigest()
        if since == version:
            return dict(version=version, unchanged=True)
        return dict(version=version, **view)

    async def handle(self, node, request):
        op = request["op"]
        if op == "ping":
            return "pong"
        if op == "topology":
            return self.topology(node, request.get("since"))
        if op != "read":
            raise Error("unknown operation")
        sid, version, start, size = page(request)
        owner = sid.split("/")[0]
        peer, entries = self.online.get(owner, (None, {}))
        if sid not in entries or not self.same_topic(node, owner):
            raise Error("unavailable")
        if node != owner and node not in entries[sid]["readers"]:
            raise Error("access denied")
        if version != entries[sid]["version"]:
            raise Error("stale version")
        return await peer.call(dict(op="provide", reader=node, session=sid,
                                    version=version, start=start, size=size))
