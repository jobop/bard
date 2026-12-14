"""Generate a private local demo with synthetic data and fresh credentials."""
import json
from pathlib import Path
import secrets


def create(root, port=7400):
    root = Path(root).absolute()
    root.mkdir(mode=0o700)
    nodes = {node: dict(token=secrets.token_hex(32), topic="demo")
             for node in ("alice", "bob")}
    server = dict(port=port, nodes=nodes, edges=[
        ["alice/fix", "hands_off", "bob/check"],
        ["bob/check", "depends_on", "alice/review"],
    ])

    def write(filename, data):
        path = root / filename
        path.write_text(json.dumps(data, indent=2) + "\n")
        return str(path)

    def daemon(node, sessions):
        write(node + ".json", dict(port=port, node=node, token=nodes[node]["token"],
                                   sessions=sessions))

    codex = root / "example.jsonl"
    with codex.open("w") as stream:
        for role, kind, text in [("user", "input_text", "Check the failing test."),
                                 ("assistant", "output_text", "Try the staging config.")]:
            item = dict(type="message", role=role, content=[dict(type=kind, text=text)])
            stream.write(json.dumps(dict(type="response_item", payload=item)) + "\n")
    opencode = write("export.json", {"messages": [
        {"info": {"role": "user"}, "parts": [{"type": "text", "text": "Verify the fix."},
                                              {"type": "tool", "text": "private"}]}]})
    agy = write("agy.json", dict(status="SUCCESS", response="Review complete."))
    write("server.json", server)
    daemon("alice", {"fix": dict(provider="codex", path=str(codex), readers=["bob"]),
                     "review": dict(provider="antigravity", path=agy, readers=[])})
    daemon("bob", {"check": dict(provider="opencode", path=opencode, readers=["alice"])})


if __name__ == "__main__":
    create(".demo")
