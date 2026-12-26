import json
import unittest

from audit import BASE, inputs, validate_calls, verify
from control import decide
from study import SCENES, TASKS, accepted, rows_for


class ProtocolTest(unittest.TestCase):
    def setUp(self):
        self.rows = json.loads((BASE / "manifest.json").read_bytes())

    def test_manifest(self):
        verify(self.rows)
        self.assertEqual(len(self.rows), 90)
        self.assertEqual(len({r["prompt"] for r in self.rows}), 33)

    def test_no_lookahead(self):
        for task in TASKS:
            for arm in ("summary", "parent", "full", "vector", "hb"):
                pair = [
                    r
                    for r in self.rows
                    if r["task"] == task and r["arm"] == arm and r["scene"] in ("left", "right")
                ]
                self.assertEqual(pair[0]["prompt"] != pair[1]["prompt"], arm == "hb")
                if arm == "hb":
                    for r in pair:
                        self.assertTrue(set(r["picks"]) <= set(r["observed"]))

    def test_oracle(self):
        for task in TASKS:
            for scene, gold in zip(SCENES, "BAHHBA" if task == "timeout" else "ABHHAA"):
                self.assertEqual([a for a in "ABH" if accepted(task, scene, a)], [gold])

    def test_bad_records(self):
        self.rows[0]["observed"].append("1")
        with self.assertRaises(ValueError):
            verify(self.rows)
        with self.assertRaises(ValueError):
            validate_calls(self.rows, {"calls": []})
        with self.assertRaises(ValueError):
            list(rows_for("refund", "left", ["root", "0"], lambda _: "bad"))

    def test_conflict_loses_one_source(self):
        for task in TASKS:
            (row,) = [
                r
                for r in self.rows
                if r["task"] == task and r["arm"] == "hb" and r["scene"] == "conflict"
            ]
            self.assertEqual(row["picks"], ["0"])
            self.assertEqual(row["observed"], ["0", "1", "root"])

    def test_full_visible(self):
        rows = inputs()
        self.assertEqual(len(rows), 108)
        self.assertEqual(len({r["prompt"] for r in rows}), 39)
        for r in rows:
            if r["arm"] == "hb_all":
                self.assertTrue(accepted(r["task"], r["scene"], decide(r["prompt"])))

    def test_unknown_format_stops(self):
        self.assertEqual(decide("Configure\nNo override\nUnrecognized report"), "H")


class TeamTest(unittest.TestCase):
    def test_retry_requires_feedback(self):
        from team import worker

        def respond(prompt):
            return "B" if "A failed" in prompt else "A"

        self.assertEqual(worker("refund", 0, respond), "A PASS")
        self.assertEqual(worker("refund", 1, respond), "A FAIL, B PASS")
        self.assertEqual(worker("refund", 1, lambda _: "A"), "A FAIL, A FAIL")

    def test_reject_invalid_model(self):
        from audit import check_weights

        with self.assertRaises(ValueError):
            check_weights("qwen7", {"model_sha256": "bad"})

    def test_team_replay(self):
        from team import replay

        data = json.loads((BASE / "results/team.json").read_bytes())
        replay(data)
        data["rows"][0]["success"] = not data["rows"][0]["success"]
        with self.assertRaises(ValueError):
            replay(data)
