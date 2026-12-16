"""Regression tests for the paper's retrieval measurements."""

import json
import unittest

from recall import kib, measure, table
from report import tool_results


class RecallTest(unittest.TestCase):
    def test_second_turn_bytes_exclude_replays_and_code(self):
        def call(key, tool, output, **kwargs):
            function = dict(name=tool, arguments=json.dumps(kwargs))
            return [
                dict(role="assistant", tool_calls=[dict(id=key, function=function)]),
                dict(role="tool", tool_call_id=key, content=output),
            ]

        prompt = "测试给了些建议你看看"
        packet = [
            *call("old", "bash", "previous", command="bard upstream"),
            dict(role="user", content=prompt),
            *call("a", "bash", "{}", command="cd /home/user/app && ./bard upstream"),
            *call("b", "bash", "{}", command="bard fetch test"),
            *call("c", "bash", "光脉", command="cd bard.sock.cache && grep x f"),
            *call("d", "read", "故障", filePath="/home/user/app/bard.sock.cache/a"),
            *call("e", "read", "html", file_path="/work/index.html"),
            *call("f", "edit", "code", content="bard fetch test"),
        ]
        metrics = measure(
            tool_results([packet, packet], prompt),
            dict(size=1171991, version="v"),
            "v",
            dict(index=2, snapshot_bytes=155241),
        )
        self.assertEqual(metrics["previous_turn"], 2)
        self.assertEqual(metrics["growth_bytes"], 1016750)
        self.assertEqual(metrics["upstream_result_bytes"], 12)
        self.assertEqual(metrics["discovery_result_bytes"], 4)
        self.assertIn(
            "| 开发 OpenCode | 992.92 KiB | 0.01 KiB | 0.00 KiB |",
            table([dict(metrics, role="开发", agent="opencode")]),
        )

    def test_missing_or_mismatched_version_is_not_zero_growth(self):
        first = measure([], dict(version="v", size=2048), "v", None)
        self.assertIsNone(first["growth_bytes"])
        self.assertEqual(table([first]), [])
        for snapshot in [{}, dict(version="other", size=2048), dict(version="v")]:
            metrics = measure([], snapshot, "v", dict(first, index=1))
            self.assertIsNone(metrics["snapshot_bytes"])
            self.assertEqual(kib(metrics["growth_bytes"]), "—")

    def test_shrinking_snapshot_retains_its_sign(self):
        metrics = measure(
            [], dict(size=512, version="v"), "v", dict(index=3, snapshot_bytes=1024)
        )
        self.assertEqual(kib(metrics["growth_bytes"]), "-0.50 KiB")
