"""The sample gives each harness only its own local instructions."""

import tarfile
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import runtime
from plan import HARNESSES


class InstructionTest(unittest.TestCase):
    def test_config_archive_contains_only_the_local_instructions(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            dist = root / "plugins/dist"
            dist.mkdir(parents=True)
            for file in ("opencode.js", "package.json", "dsh.js"):
                (dist / file).touch()
            skill = root / "skills/bard/SKILL.md"
            skill.parent.mkdir(parents=True)
            skill.touch()
            prompts = {
                h: (runtime.HERE / "instructions" / (h + ".md")).read_bytes()
                for h in HARNESSES
            }
            with patch.object(runtime, "ROOT", root):
                for harness in HARNESSES:
                    runtime.package_harness(root, harness)
                    with tarfile.open(root / (harness + "-config.tgz")) as config:
                        files = {m.name: config.extractfile(m).read() for m in config}
                    self.assertEqual(files.pop("instructions.md"), prompts[harness])
                    for name, content in files.items():
                        self.assertFalse(name.startswith(("work/", "instructions/")))
                        for prompt in prompts.values():
                            self.assertNotIn(prompt, content)
