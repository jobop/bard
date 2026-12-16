"""Cross-trace sample invariants, without invoking a model."""

import unittest
from unittest.mock import Mock

import httpx

from plan import check_trace, check_call, planned_turns, TURNS, SOURCE_REQUEST
from report import acceptance_evidence


class TestRetelling(unittest.TestCase):
    def test_replay_timeout_uses_one_request_id(self):
        from fleet import Fleet

        fleet = Fleet.__new__(Fleet)
        fleet.boxes = {"n1": Mock(traffic_access_token="private")}
        fleet.boxes["n1"].get_host.return_value = "localhost"
        fleet.http = Mock()
        ok = Mock(is_success=True)
        ok.json.return_value = {"ok": True}
        fleet.http.post.side_effect = [httpx.ReadTimeout("lost response"), ok]
        from unittest.mock import patch

        with patch("fleet.time.sleep"):
            self.assertTrue(fleet.rpc("n1", "dispatch", id="t7")["ok"])
        first, retry = fleet.http.post.call_args_list
        self.assertEqual(first.kwargs["json"], retry.kwargs["json"])
        self.assertTrue(first.kwargs["json"]["requestId"])

    def test_original_source_request_is_optional(self):
        self.assertEqual(planned_turns(), TURNS)
        source = planned_turns(True)
        self.assertEqual(source[:6], TURNS[:6])
        self.assertEqual(source[6:], [("n2", SOURCE_REQUEST), ("n3", SOURCE_REQUEST)])

    def test_independent_traces(self):
        for key in ("main/repeated", "dev/other"):
            with self.assertRaises(ValueError):
                check_trace(8, key, ["main/first", "dev/first"])
        check_trace(8, "qa/start", ["main/first", "dev/first"])

    def test_requires_own_previous_invocation_and_final_product_version(self):
        history = [
            dict(session=n, key=f"root/{i}", version=str(i))
            for i, n in enumerate("pdtdtp", 1)
        ]
        call = dict(callee="d", resume="root/4", parent_calls=["root/4"], sources=["p"])
        graph = dict(calls={"dev/1": call}, sessions={"p": {"version": "6"}})
        self.assertEqual(check_call(7, "dev/1", history, graph, "d"), {"t", "p"})
        for field, value in dict(
            resume="root/2", sources=["t"], parent_calls=[]
        ).items():
            bad = dict(graph, calls={"dev/1": dict(call, **{field: value})})
            with self.assertRaises(ValueError):
                check_call(7, "dev/1", history, bad, "d")
        graph["sessions"]["p"]["version"] = "1"
        with self.assertRaises(ValueError):
            check_call(7, "dev/1", history, graph, "d")

    def test_fetch_only_and_wrong_snapshot_are_not_evidence(self):
        text = "产品验收有条件通过，必须先修正暂停恢复后重复计时的问题才能正式发布。"
        source = dict(answer=text)
        path = "/cache/prod.snapshot"
        self.assertFalse(
            acceptance_evidence([("bash", path, "product id")], source, path)
        )
        self.assertFalse(acceptance_evidence([("read", "/wrong", text)], source, path))
        self.assertTrue(acceptance_evidence([("read", path, text)], source, path))

    def test_relative_snapshot_path_needs_correct_directory(self):
        source = {
            "answer": "这次确认此前交付版本没有修复任何缺陷，新提交已通过逻辑测试。"
        }
        path = "/home/user/app/bard.sock.cache/product.snapshot"
        for folder, expected in (
            ("/home/user/app/bard.sock.cache", True),
            ("/tmp", False),
        ):
            action = ("bash", f"cd {folder} && cat product.snapshot", source["answer"])
            self.assertEqual(acceptance_evidence([action], source, path), expected)
