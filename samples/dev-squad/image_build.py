"""Build a reusable E2B image with a pinned OpenCode runtime and no Bard code."""

import hashlib
import os
import shutil
import tarfile
import tempfile
from pathlib import Path

from e2b import Template

HERE = Path(__file__).resolve().parent
CONFIG = Path("home/config/opencode")
VERSION = "1.2.27"
RAM = 1024


def dependencies(folder, run):
    with tempfile.TemporaryDirectory() as tmp:
        config = Path(tmp) / CONFIG
        config.mkdir(parents=True)
        for manifest in ("package.json", "package-lock.json"):
            shutil.copyfile(HERE / "image" / manifest, config / manifest)
        run("npm", "ci", "--ignore-scripts", "--no-audit", "--no-fund", cwd=config)
        with tarfile.open(folder / "oc-deps.tgz", "w:gz") as tar:
            tar.add(config, CONFIG.as_posix())


def prepare_image(folder):
    override = os.getenv("E2B_OPENCODE_TEMPLATE")
    if override:
        return override
    lock = (HERE / "image/package-lock.json").read_bytes()
    alias = f"bard-squad-oc-{VERSION.replace('.', '-')}-{RAM}-{hashlib.sha256(lock).hexdigest()[:10]}"
    if Template.exists(alias):
        return alias
    # Stage only the two explicitly allowed archives. No project, session,
    # credentials, sample configuration, skill or Bard plugin enters the image.
    with tempfile.TemporaryDirectory() as tmp:
        image = Template(file_context_path=tmp).from_base_image().set_user("user")
        for name in ["opencode.tgz", "oc-deps.tgz"]:
            shutil.copyfile(folder / name, Path(tmp) / name)
            image = image.copy(name, "/tmp/" + name, user="user")
        image = image.run_cmd(
            "mkdir -p /home/user/app && cd /home/user/app && chmod 700 . && "
            "tar xzf /tmp/opencode.tgz && tar xzf /tmp/oc-deps.tgz && "
            "test -x bin/opencode && test -d home/config/opencode/node_modules/@opencode-ai/plugin && "
            "rm /tmp/opencode.tgz /tmp/oc-deps.tgz"
        )
        print("Building OpenCode image", alias, flush=True)
        Template.build(
            image, name=alias, cpu_count=2, memory_mb=RAM, request_timeout=180
        )
    return alias
