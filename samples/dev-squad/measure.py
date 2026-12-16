"""Probe OpenCode startup inside the guest without sending any model prompts."""

import json
import os
import shutil
import subprocess
import tempfile
import time
from pathlib import Path

BASE = Path.cwd()


def used():
    info = {
        k: int(v.split()[0])
        for line in Path("/proc/meminfo").read_text().splitlines()
        for k, v in [line.split(":")]
    }
    return info["MemTotal"] - info["MemAvailable"]


def probe(preloaded, limited):
    with tempfile.TemporaryDirectory() as tmp:
        home = Path(tmp)
        config = home / "config/opencode"
        live = BASE / "home/config/opencode"
        config.mkdir(parents=True)
        for name in ("plugins", "skills"):
            shutil.copytree(live / name, config / name)
        shutil.copy(live / "opencode.json", config)
        if preloaded:
            for file in ["package.json", "package-lock.json"]:
                shutil.copy(live / file, config)
            shutil.copytree(live / "node_modules", config / "node_modules")
        env = dict(
            HOME=tmp,
            PATH=os.environ["PATH"],
            XDG_DATA_HOME=tmp + "/data",
            XDG_CACHE_HOME=tmp + "/cache",
            XDG_CONFIG_HOME=tmp + "/config",
            OPENCODE_DISABLE_DEFAULT_PLUGINS="true",
            OPENCODE_DISABLE_AUTOUPDATE="true",
            OPENCODE_DISABLE_MODELS_FETCH="true",
        )
        if limited:
            env.update(BUN_JSC_useJIT="false", BUN_JSC_forceRAMSize="268435456")
        baseline = peak = used()
        rss = total = 0
        start = time.monotonic()
        with (
            tempfile.TemporaryFile() as log,
            subprocess.Popen(
                [BASE / "bin/opencode", "--print-logs", "debug", "skill"],
                env=env,
                cwd=tmp,
                stdout=subprocess.DEVNULL,
                stderr=log,
                stdin=subprocess.DEVNULL,
            ) as p,
        ):
            while p.poll() is None:
                if time.monotonic() - start > 20:
                    p.kill()
                    raise TimeoutError("startup probe")
                peak = max(peak, used())
                group = 0
                try:
                    children = (
                        Path(f"/proc/{p.pid}/task/{p.pid}/children").read_text().split()
                    )
                    for pid in [str(p.pid), *children]:
                        for line in (
                            Path("/proc", pid, "status").read_text().splitlines()
                        ):
                            if line.startswith("VmHWM:") and pid == str(p.pid):
                                rss = max(rss, int(line.split()[1]))
                            if line.startswith("VmRSS:"):
                                group += int(line.split()[1])
                except OSError:
                    pass
                total = max(total, group)
                time.sleep(0.01)
            log.seek(0)
            stderr = log.read().decode(errors="replace")
        return dict(
            preloaded=preloaded,
            limited=limited,
            ms=round((time.monotonic() - start) * 1000),
            status=p.returncode,
            baseline=round(baseline / 1024, 1),
            guest=round(peak / 1024, 1),
            rss=round(rss / 1024, 1),
            group=round(total / 1024, 1),
            install="service=bun cmd=" in stderr and '"install"' in stderr,
            failed="failed to install dependencies" in stderr,
            bard="bard.js" in stderr,
        )


if __name__ == "__main__":
    for limited in (False, True):
        for preloaded in (False, True):
            print(json.dumps(probe(preloaded, limited)), flush=True)
            time.sleep(1)
