"""Runtime adapter for a host-owned paginated source and change callback."""
import json
from pathlib import Path

from team import wait


class Source:
    revision = 1
    changed = None

    def get(self, alias):
        return self.revision, {"alias": alias, "revision": self.revision}

    def list(self, cursor):
        if cursor is None:
            return {"aliases": ["record"], "next": "page2"}
        if cursor == "page2":
            return {"aliases": ["other"], "next": None}
        return {"aliases": [], "next": cursor}

    def watch(self, on_change):
        self.changed = on_change

        def unsubscribe():
            self.changed = None
        return unsubscribe


def install(consumer, client):
    source = Source()
    root = client.open("record")
    first = client.publish_page(source)
    second = client.publish_page(source, first["next"])
    assert first["publications"][0]["session"] == "host/record"
    assert second["next"] is None and second["publications"][0]["session"] == "host/other"
    try:
        client.publish_page(source, "stuck")
    except ValueError:
        pass
    else:
        raise AssertionError("non-advancing cursor accepted")
    unsubscribe = client.watch(source)
    source.revision += 1
    source.changed("record")
    unsubscribe()
    assert source.changed is None
    job = client.dispatch("record", root)
    check = consumer.open("check-record", job["headers"])
    view = wait(lambda: consumer.upstream(check).get("sessions"))
    assert "host/record" in view and "host/other" not in view
    body = wait(lambda: consumer.fetch(check, "host/record"))
    assert json.loads(Path(body["path"]).read_bytes()) == {"alias": "record", "revision": 2}
    print("Python runtime module, host pagination, change subscription and scoped read passed")
