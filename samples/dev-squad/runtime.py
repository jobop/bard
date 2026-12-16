"""Package the Linux runtimes once. Each sandbox receives its own harness."""

import hashlib
import tarfile
import tempfile
import time
from pathlib import Path

from image_build import VERSION

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
SOURCES = ("sessions", "home/data/opencode/opencode.db", "home/.dsh/sessions")


def runtimes(folder, run):
    for name, spec, exe in (
        (
            "opencode",
            f"opencode-linux-x64@{VERSION}",
            "opencode-linux-x64/bin/opencode",
        ),
        ("node", "node-linux-x64@24.22.3", "node-linux-x64/bin/node"),
        ("dsh", "@deepseek-ai/dsh@0.3.0-rc.2", None),
    ):
        archive = folder / (name + ".tgz")
        if archive.exists():
            continue
        with tempfile.TemporaryDirectory() as tmp:
            run(
                "npm",
                "install",
                "--no-fund",
                "--no-audit",
                "--ignore-scripts",
                "--no-save",
                "--os=linux",
                "--cpu=x64",
                "--libc=glibc",
                spec,
                cwd=tmp,
            )
            partial = folder / (name + ".partial")
            if exe:
                with tarfile.open(partial, "w:gz") as tar:
                    tar.add(Path(tmp) / "node_modules" / exe, "bin/" + name)
            else:
                run(
                    "tar",
                    "czf",
                    partial,
                    "--exclude=node_modules/@deepseek-ai/libreoffice-kit-*",
                    "--exclude=node_modules/@deepseek-ai/dsh/docs",
                    "--exclude=*.map",
                    "--exclude=*.d.ts",
                    "--exclude=*.md",
                    "--exclude=node_modules/.bin",
                    "--transform=s,^node_modules,dsh/node_modules,",
                    "node_modules",
                    cwd=tmp,
                )
            partial.replace(archive)


def package_harness(folder, harness):
    dist = ROOT / "plugins/dist"
    skill = ROOT / "skills/bard/SKILL.md"
    with tarfile.open(folder / (harness + "-config.tgz"), "w:gz") as tar:
        # Only the local harness receives its own instructions, outside the workspace.
        tar.add(HERE / "instructions" / (harness + ".md"), "instructions.md")
        tar.add(HERE / "worker.mjs", "worker.mjs")
        tar.add(HERE / "harness.mjs", "harness.mjs")
        if harness == "opencode":
            tar.add(HERE / "measure.py", "measure.py")
            tar.add(HERE / "pending.py", "pending.py")
            tar.add(skill, "home/config/opencode/skills/bard/SKILL.md")
            tar.add(dist / "opencode.js", "home/config/opencode/plugins/bard.js")
        elif harness == "dsh":
            tar.add(skill, "home/.dsh/skills/bard/SKILL.md")
            for name in ("package.json", "dsh.js"):
                tar.add(
                    dist / name,
                    "home/.dsh/profiles/headless/node_modules/bard-otel/" + name,
                )
        else:
            tar.add(skill, "home/.pi/agent/skills/bard/SKILL.md")


def upload(box, base, path):
    digest = hashlib.sha256()
    with path.open("rb") as f:
        for number, part in enumerate(iter(lambda: f.read(32 << 20), b"")):
            digest.update(part)
            box.files.write(f"{base}/part-{number:05d}", part, request_timeout=120)
            time.sleep(2)
    box.commands.run(
        f'cd {base} && cat part-* > incoming.tgz && echo "{digest.hexdigest()}  incoming.tgz" | sha256sum -c - && tar xzf incoming.tgz && unlink incoming.tgz && for part in part-*; do unlink "$part"; done',
        timeout=120,
    )
