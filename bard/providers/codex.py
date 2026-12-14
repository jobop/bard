import json


def messages(raw):
    for line in raw.splitlines(keepends=True):
        if not line.endswith(b"\n"):
            break  # Ignore a potentially incomplete append.
        row = json.loads(line)
        if row.get("type") != "response_item":
            continue
        item = row["payload"]
        if item.get("type") == "message":
            for block in item["content"]:
                if block.get("type") in ("input_text", "output_text"):
                    yield item["role"], block["text"]
