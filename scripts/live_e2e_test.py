"""Offline tests for the paid run guard, request ceiling and acceptance reporting."""

from concurrent.futures import ThreadPoolExecutor
import os
import subprocess
import sys
import unittest
from unittest.mock import patch

import live_e2e as live


class LiveChecks(unittest.TestCase):
    def test_offline_does_not_construct_gateway(self):
        run = subprocess.CompletedProcess([], 0, stdout=b"")
        with patch.object(sys, "argv", ["live_e2e.py", "--offline", "serial"]), \
                patch.dict(os.environ, SILICONFLOW_API_KEY="placeholder"), \
                patch.object(live, "Gateway") as gateway, patch.object(live, "worker", return_value=run) as worker:
            live.main()
            gateway.assert_not_called()
            worker.assert_called_once_with("serial", 0)

    def test_no_key_stops_before_worker(self):
        with patch.object(sys, "argv", ["live_e2e.py", "serial"]), \
                patch.dict(os.environ, SILICONFLOW_API_KEY=""), patch.object(live, "worker") as worker:
            with self.assertRaisesRegex(SystemExit, "Missing repository secret"):
                live.main()
            worker.assert_not_called()

    def test_cap_survives_concurrent_calls(self):
        with live.Gateway("placeholder", 3) as gateway, ThreadPoolExecutor(12) as pool:
            self.assertEqual(sum(pool.map(lambda _: gateway.reserve(), range(32))), 3)
            self.assertEqual(gateway.failure, "request limit")

    def test_result_categories(self):
        run = subprocess.CompletedProcess([], 0, stdout=b"LIVE serial verified design\ncold 1 scenarios, 2 activations passed\n")
        with live.Gateway("placeholder", 5) as gateway:
            self.assertIn("incomplete", live.verdict(run, gateway, 1))
            gateway.reserve()
            self.assertEqual(live.verdict(run, gateway, 1), "passed")
            self.assertIn("incomplete", live.verdict(run, gateway, 4))
            run.returncode = 1
            run.stdout = b"ERR_ASSERTION"
            self.assertTrue(live.verdict(run, gateway, 1).startswith("acceptance:"))
            gateway.failure = "provider HTTP 429"
            self.assertTrue(live.verdict(run, gateway, 1).startswith("infrastructure:"))


if __name__ == "__main__":
    unittest.main()
