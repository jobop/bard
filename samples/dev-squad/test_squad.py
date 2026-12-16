"""Offline regression checks. Never allocate sandboxes or call a provider."""

import json
import os
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from plan import HARNESSES, NODES, TURNS
from report import audit, evidence, tool_results
from scenario import Trial


class SquadTest(unittest.TestCase):
    def test_pending_question_is_scoped_to_session_and_time(self):
        import sqlite3

        from pending import pending

        with tempfile.TemporaryDirectory() as tmp:
            file = Path(tmp) / "native.db"
            db = sqlite3.connect(file)
            db.execute("create table part(session_id text,time_created int,data text)")
            data = dict(
                tool="question",
                state=dict(
                    status="running", input=dict(questions=[dict(question="Continue?")])
                ),
            )
            db.execute(
                "insert into part values(?,?,?)", ("native", 100, json.dumps(data))
            )
            db.commit()
            db.close()
            self.assertEqual(pending(file, 99, "native")["outcome"], "pending_question")
            self.assertIsNone(pending(file, 101, "native"))
            self.assertIsNone(pending(file, 99, "other"))

    def test_relative_read_requires_matching_working_directory(self):
        text = "source-user-message"
        cmd = {
            "name": "bash",
            "arguments": "cd /home/user/app && cat bard.sock.cache/file",
        }
        packet = [
            dict(role="user", content="request"),
            dict(role="assistant", tool_calls=[dict(id="id", function=cmd)]),
            dict(role="tool", tool_call_id="id", content=text),
        ]
        source = dict(native="test", prompt=text, answer="")
        fetch = dict(path="/home/user/app/bard.sock.cache/file")
        self.assertTrue(evidence([packet], "request", source, fetch))
        cmd["arguments"] = "cd /home/user/app/bard.sock.cache && cat file"
        self.assertTrue(evidence([packet], "request", source, fetch))
        cmd["arguments"] = "cd /different && cat bard.sock.cache/file"
        self.assertFalse(evidence([packet], "request", source, fetch))

    def test_request_limit_stops_provider_without_an_extra_user_turn(self):
        from unittest.mock import Mock

        f = Mock(output=Path("."), model="demo", instances={"n1": "resident"})
        with patch.dict(
            os.environ, BARD_SQUAD_MAX_REQUESTS="1", SILICONFLOW_API_KEY="demo"
        ):
            trial = Trial(f)
            trial.http.close()
            trial.relay = Mock()
            with self.assertRaisesRegex(RuntimeError, "configured limit"):
                trial.finish(
                    1,
                    "trace/span",
                    None,
                    [[]],
                    dict(instance="resident", type="model", id="pending"),
                )
            trial.relay.assert_not_called()
            f.rpc.assert_called_once_with(
                "n1", "reply", id="pending", response={"status": 400}
            )

    def test_interrupted_tool_is_not_a_final_answer(self):
        from report import outcome

        error = dict(type="tool_use", part=dict(state=dict(status="error")))
        step = dict(type="step_finish", part=dict(reason="tool-calls"))
        raw = json.dumps(error) + "\n" + json.dumps(step)
        self.assertEqual(outcome(dict(raw=raw), "opencode"), "tool_error")
        end = dict(type="step_finish", part=dict(reason="stop"))
        self.assertEqual(
            outcome(dict(raw=raw + "\n" + json.dumps(end)), "opencode"), "returned"
        )

    def test_plan(self):
        self.assertEqual(
            [HARNESSES[NODES.index(n)] for n, _ in TURNS],
            ["pi", "opencode", "dsh", "opencode", "dsh", "pi", "opencode", "dsh"],
        )
        self.assertEqual(
            [prompt for _, prompt in TURNS],
            [
                "你设计一个游戏，内容随意",
                "你开发这个游戏",
                "你对齐产品需求，并且测试一下开发的这个游戏是否符合需求，只做评价，不做修改",
                "测试给了些建议你看看",
                "开发改好了，你做下最终评价，不做修改",
                "游戏做好了，并且测试给了一些评价，你来整体把关下",
                "请复述产品的验收结论，不做修改。",
                "请复述产品的验收结论，不做修改。",
            ],
        )

    def test_relay_preserves_harness_messages(self):
        class Client:
            def post(self, path, **kwargs):
                self.payload = kwargs["json"]

                class Response:
                    status_code = 200
                    headers = {"content-type": "text/event-stream"}
                    content = b"data: [DONE]"

                return Response()

        with patch.dict(
            "os.environ",
            SILICONFLOW_API_KEY="controller-key",
            E2B_API_KEY="sandbox-key",
        ):
            trial = Trial(type("F", (), dict(output=Path("."), model="real-model"))())
            trial.http.close()
            trial.http = Client()
            messages = [{"role": "user", "content": TURNS[1][1]}]
            trial.relay(dict(messages=messages))
            self.assertEqual(trial.http.payload["messages"], messages)
            with self.assertRaises(ValueError):
                trial.relay(dict(messages=["controller-key"]))

    def test_ignore_replayed_reads_and_unrelated_files(self):
        prompt = TURNS[3][1]
        user = {"role": "user", "content": prompt}
        read = {
            "role": "assistant",
            "tool_calls": [
                {"id": "r", "function": {"name": "read", "arguments": "/cache/one"}}
            ],
        }
        result = {"role": "tool", "tool_call_id": "r", "content": "source-user-message"}
        history = [read, result, user]
        source = dict(answer="no", native="some-native", prompt="source-user-message")
        fetch = dict(path="/cache/one", session="n1/one")
        self.assertFalse(evidence([history], prompt, source, fetch))
        read2 = dict(read, tool_calls=[dict(read["tool_calls"][0], id="new")])
        result2 = dict(result, tool_call_id="new")
        packet = history + [read2, result2]
        self.assertTrue(
            evidence([history, [read, result, read2, result2]], prompt, source, fetch)
        )
        self.assertFalse(evidence([history, [read, result]], prompt, source, fetch))
        self.assertTrue(evidence([packet], prompt, source, fetch))
        self.assertFalse(
            evidence([packet], prompt, source, dict(fetch, path="/cache/two"))
        )
        self.assertEqual(len(list(tool_results([packet, packet], prompt))), 1)

    def test_eight_rounds_and_stale_digest(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp)
            rows = []
            latest = {}
            for i, (node, prompt) in enumerate(TURNS, 1):
                key = "trace/" + str(i) if i <= 6 else f"new{i}/1"
                alias = node + "/native"
                prev = {sid: v for sid, v in latest.items() if sid != alias}
                ops = [
                    dict(op="upstream", exit=0, recall=[dict(session=s) for s in prev])
                ]
                ops.extend(
                    dict(
                        op="fetch",
                        exit=0,
                        session=s,
                        digest="old",
                        version=v,
                        path="/cache/s",
                    )
                    for s, v in prev.items()
                )
                graph = dict(
                    calls={key: dict(callee=alias, caller="script", prior=list(prev))}
                )
                if i > 6:
                    old = rows[i - 4]["key"]
                    graph["calls"][key].update(
                        resume=old, parent_calls=[old], sources=["n1/native"], prior=[]
                    )
                    graph["sessions"] = {"n1/native": {"version": "6"}}
                item = dict(before={}, after={}, ops=ops, answer="ok", native=node)
                for suffix, data in [
                    ("graph", graph),
                    ("result", item),
                    ("requests", []),
                ]:
                    (out / f"{i}-{suffix}.json").write_text(json.dumps(data))
                latest[alias] = str(i)
                rows.append(
                    dict(
                        prompt=prompt,
                        index=i,
                        node=node,
                        session=alias,
                        key=key,
                        version=str(i),
                        harness=node,
                    )
                )
            (out / "history.json").write_text(json.dumps(rows))
            record = audit(out)
            self.assertTrue(record["complete"])
            self.assertEqual(
                [t["candidates"] for t in record["turns"]],
                [[], [1], [1, 2], [1, 3], [1, 4], [4, 5], [5, 6], [6, 7]],
            )
            self.assertTrue(
                all(t["matched"] and not t["confirmed"] for t in record["turns"])
            )
            self.assertFalse(
                any(x["current"] for t in record["turns"] for x in t["fetched"])
            )
            self.assertFalse(any(row["acceptance_read"] for row in record["turns"]))
            rows[-1]["key"] = "new7/2"
            (out / "history.json").write_text(json.dumps(rows))
            with self.assertRaises(ValueError):
                audit(out)

    def test_observer_unavailable_preserves_cli_output(self):
        with tempfile.TemporaryDirectory() as tmp:
            binary = Path(tmp) / "demo"
            binary.write_text("#!/bin/sh\necho '{\"recall\":[]}'\n")
            binary.chmod(0o700)
            observer = Path(__file__).resolve().parents[1] / "observe-cli.cjs"
            import os

            env = dict(os.environ, SAMPLE_BARD=str(binary), SAMPLE_OBSERVE_HTTP="1")
            result = subprocess.check_output(
                ["node", observer, "upstream"], env=env, timeout=5
            )
            self.assertEqual(json.loads(result), {"recall": []})


if __name__ == "__main__":
    unittest.main()
