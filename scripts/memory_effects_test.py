"""Offline checks for the blind prompts and grading rules."""
from pathlib import Path
from tempfile import TemporaryDirectory
import sys
import unittest

from memory_cache import CacheWatch, audit_unrelated, seed_unrelated

from memory_effects import matches_answer, observed_cli, scenario, verified_codes

ROLES = ["payments", "shipping", "billing", "inventory", "returns"]


class EffectTests(unittest.TestCase):
    def test_hidden_inputs_and_evidence(self):
        for name in ("select", "combine", "amend", "review", "parallel", "moved", "shared"):
            with self.subTest(name=name):
                case = scenario(name, "seed", ROLES)
                self.assertNotIn(case.answer, case.prompt)
                ids = [f"alice/s{i}" for i in case.evidence]
                texts = [case.records[i] for i in case.evidence]
                for shown, fetched in ((texts, []), ([], ids), (texts[:-1], ids), (texts, ids[:-1])):
                    self.assertFalse(case.grade("on", case.answer, shown, fetched)["passed"])
                self.assertTrue(case.grade("on", case.answer, texts, ids)["passed"])
                annotated = case.grade("on", "Explanation\n" + case.answer, texts, ids)
                self.assertTrue(annotated["passed"])
                self.assertTrue(annotated["evidence_supported"])
                self.assertFalse(case.grade("off", case.answer, texts, ids)["passed"])
                self.assertTrue(case.grade("off", "UNKNOWN", [], [])["passed"])

    def test_grade_business_value(self):
        for text in ("结果为 **3,501** 件。", "ATLAS-731 | 3501 |", "4000 - 499 = 3501 件", "3501."):
            self.assertTrue(matches_answer(text, "3501"), text)
        for text in ("13501", "-3501", "3501.5", "3501 或 3502", "3501 是库存，答案是 42",
                     "UNKNOWN 或 3501", "不是 3501", "ATLAS-731"):
            self.assertFalse(matches_answer(text, "3501"), text)
        self.assertTrue(matches_answer("ATLAS-731 资料不足，UNKNOWN。", "UNKNOWN"))
        self.assertFalse(matches_answer("UNKNOWN 或 1234", "UNKNOWN"))
        self.assertTrue(matches_answer("2 项未知。\n1. billing UNKNOWN\n2. returns UNKNOWN", "UNKNOWN"))
        self.assertTrue(matches_answer("初版 123abc456def，最终生效 123456abcdef", "123456abcdef"))
        self.assertFalse(matches_answer("123abc456def / 123456abcdef", "123456abcdef"))
        self.assertTrue(matches_answer("green=123456abcdef, blue=123abc456def\n\n123456abcdef", "123456abcdef"))
        self.assertFalse(matches_answer("123abc456def 或\n\n123456abcdef", "123456abcdef"))

    def test_codes_by_role_or_requested_order(self):
        codes = {"billing": "1111aaaa1111", "returns": "2222bbbb2222"}
        a, b = codes.values()
        for answer in (f"审批码为 {a}，{b}。", f"| returns | {b} |\n| billing | {a} |",
                       f"billing: {a}, returns: {b}", f"billing\n{a}\nreturns\n{b}",
                       f"| billing | {a} |\n| returns | {b} |\n即 {a}, {b}",
                       f"1. billing {a}\n2. returns {b}\n汇总 (billing, returns)\n{a}, {b}。"):
            self.assertEqual(verified_codes(answer, codes, [a, b]), 2)
            self.assertEqual(verified_codes(answer, codes, [a]), 1)
        self.assertEqual(verified_codes(f"returns: {a}, billing: {b}", codes, [a, b]), 0)
        self.assertLess(verified_codes(f"billing: {a}, returns: {b} or {a}", codes, [a, b]), 2)

    def test_passive_observation(self):
        outputs = [
            'directory listing\n{"version":"v","upstream_status":"available"}',
            '=== first ===\n{"session":"a/x","version":"v","path":"f","cached":false,"size":2}\n'
            '=== second ===\n{"session":"a/y","version":"w","path":"g","cached":true,"size":1}',
            '{"type":"message","session":"other"}\n{truncated',
        ]
        statuses, receipts = observed_cli(outputs)
        self.assertEqual(statuses, ["available"])
        self.assertEqual([v["session"] for v in receipts], ["a/x", "a/y"])

    def test_visibility(self):
        for name, prior, visible in (("parallel", 4, 4), ("restricted", 5, 4), ("select", 5, 5)):
            case = scenario(name, "seed", ROLES)
            self.assertEqual(len(case.prior()), prior)
            self.assertEqual(len(case.readable("on")), visible)
            self.assertFalse(case.readable("off"))
            self.assertFalse(case.readable("unpublished"))

    def test_workspace_pair(self):
        with TemporaryDirectory() as directory:
            home = Path(directory)
            (home/"work").mkdir()
            skill = home/"SKILL.md"
            for name in ("moved", "shared"):
                case = scenario(name, "seed", ROLES)
                self.assertEqual(case.answer == case.previous, name == "shared")
                skill.write_text("original")
                case.variant = "baseline"
                case.prepare(home, skill)
                self.assertNotIn("exact file paths", skill.read_text())
                local = (home/"work/release.json").read_text()
                self.assertNotIn(case.answer, local)
                case.variant = "current"
                src = Path(__file__).resolve().parents[1]/"skills/bard/SKILL.md"
                skill.write_bytes(src.read_bytes())
                case.prepare(home, skill)
                self.assertEqual(skill.read_bytes(), src.read_bytes())
                self.assertIn("exact file paths", skill.read_text())
                self.assertEqual(local, (home/"work/release.json").read_text())

    def test_glob_catches_unrelated_files_even_with_filtered_output(self):
        with TemporaryDirectory() as directory:
            cache = Path(directory)
            markers = seed_unrelated(cache)
            current = [cache/f"current{i}.ttl.snapshot" for i in range(5)]
            for f in current:
                f.write_text("current")
            for glob in (False, True):
                with CacheWatch(cache, markers) as watch:
                    selected = cache.glob("*.ttl.snapshot") if glob else current
                    results = [f.read_text() for f in selected]
                audit = audit_unrelated(markers, watch.opened, results)
                self.assertEqual(len(results), 24 if glob else 5)
                self.assertEqual(audit["unrelated_in_results"], 19 if glob else 0)
                if sys.platform == "linux":
                    stripped = audit_unrelated(markers, watch.opened, [])
                    self.assertEqual(stripped["unrelated_opened"], 19 if glob else 0)


if __name__ == "__main__":
    unittest.main()
