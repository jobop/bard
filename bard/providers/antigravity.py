import json


def messages(raw):
    """Read agy headless output without duplicating streamed response deltas."""
    try:
        rows = [json.loads(raw)]
    except json.JSONDecodeError:
        rows = (json.loads(line) for line in raw.splitlines() if line.strip())
    for row in rows:
        if row.get("event") == "result":
            row = row["result"]
        elif "event" in row:
            continue
        if "response" in row and row.get("status", "SUCCESS") == "SUCCESS":
            yield "assistant", row["response"]
