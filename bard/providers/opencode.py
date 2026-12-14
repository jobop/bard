import json


def messages(raw):
    for message in json.loads(raw)["messages"]:
        for part in message["parts"]:
            if part.get("type") == "text" and not (part.get("synthetic") or part.get("ignored")):
                yield message["info"]["role"], part["text"]
