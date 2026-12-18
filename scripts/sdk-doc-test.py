"""Run the published README examples against the packages installed by sdk-pack.sh."""
import os
from pathlib import Path
import re
import subprocess
import sys
import time


def example(readme, language, target):
    blocks = re.findall(rf"^```{language}\n(.*?)^```$", readme.read_text(), re.M | re.S)
    if len(blocks) != 1:
        raise ValueError(f"Expected one {language} example in {readme}")
    Path(target).write_text(blocks[0])


def check(command, expected):
    output = subprocess.check_output(command, text=True, timeout=40).strip()
    if output != expected:
        raise AssertionError(f"{command} printed {output!r}, expected {expected!r}")
    print(f"{command[-1]} printed {expected}")


if __name__ == "__main__":
    # Run only from the disposable consumer directory created during packaging.
    example(Path(sys.argv[1]), "python", "handoff.py")
    example(Path("node_modules/@jobop/bard-sdk/README.md"), "js", "handoff.mjs")
    os.environ["HOME"] = str(Path.cwd())
    os.environ.pop("BARD_SOCKET", None)
    os.environ.pop("PYTHONPATH", None)
    daemon = subprocess.Popen(["bard", "daemon", "--no-install"])
    try:
        for _ in range(50):
            if daemon.poll() is not None:
                raise RuntimeError("Daemon exited before becoming ready")
            if subprocess.run(["bard", "topology"], capture_output=True, timeout=5).returncode == 0:
                break
            time.sleep(0.2)
        else:
            raise TimeoutError("Daemon not ready")
        harness = Path(__file__).with_name("sdk-harness-test.mjs").read_text()
        subprocess.run(["node", "--input-type=module", "-", "daemon"], input=harness,
                       text=True, check=True, timeout=45)
        check([sys.executable, "handoff.py"], "False")
        check(["node", "handoff.mjs"], "false")
    finally:
        daemon.terminate()
        daemon.wait(timeout=10)
