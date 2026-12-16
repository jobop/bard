"""Read only new, unanswered OpenCode questions for this CLI invocation."""

import json
import sqlite3
import sys
from pathlib import Path


def pending(path, start, session):
    db = sqlite3.connect(path.resolve().as_uri() + "?mode=ro", uri=True, timeout=0.3)
    try:
        row = db.execute(
            """
            SELECT session_id, json_extract(data, '$.state.input.questions[0].question')
            FROM part
            WHERE time_created >= ? AND (? = '' OR session_id = ?)
            AND json_extract(data, '$.tool') = 'question'
            AND json_extract(data, '$.state.status') = 'running'
            ORDER BY time_created DESC LIMIT 1
        """,
            (start, session, session),
        ).fetchone()
        if row and row[1]:
            return {"native": row[0], "answer": row[1], "outcome": "pending_question"}
    finally:
        db.close()


if __name__ == "__main__":
    print(json.dumps(pending(Path(sys.argv[1]), int(sys.argv[2]), sys.argv[3])))
