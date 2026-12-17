"""Exercise both S3 paths against an isolated loopback bucket, without cloud keys."""

import os
from pathlib import Path
import subprocess
import sys
import tempfile

import boto3
from moto.server import ThreadedMotoServer


def main():
    root = Path(__file__).resolve().parents[1]
    os.environ.update(
        AWS_ACCESS_KEY_ID="bard-local-test",
        AWS_SECRET_ACCESS_KEY="bard-local-test-secret",
        AWS_DEFAULT_REGION="us-east-1",
        AWS_EC2_METADATA_DISABLED="true",
        NO_PROXY="localhost,127.0.0.1",
    )
    for key in ("AWS_SESSION_TOKEN", "AWS_PROFILE", "AWS_DEFAULT_PROFILE"):
        os.environ.pop(key, None)
    server = ThreadedMotoServer(ip_address="127.0.0.1", port=0, verbose=False)
    server.start()
    try:
        host, port = server.get_host_and_port()
        os.environ["BARD_TEST_S3"] = f"{host}:{port}"
        client = boto3.client("s3", endpoint_url=f"http://{host}:{port}")
        client.create_bucket(Bucket="bard-test")
        # The HTTP deployment starts with its own empty directory.
        client.create_bucket(Bucket="bard-test-http")
        if "--installed" in sys.argv:
            subprocess.run([sys.executable, "-B", root / "scripts/sdk-direct-test.py",
                            root / "bard", "--s3", "--installed"], check=True)
        else:
            with tempfile.TemporaryDirectory() as tmp:
                binary = Path(tmp) / "bard"
                subprocess.run(["go", "build", "-o", binary, "./cmd/bard"], cwd=root, check=True)
                subprocess.run([sys.executable, "-B", "scripts/sdk-direct-test.py", binary, "--s3"], cwd=root, check=True)
        if "--sdk-only" in sys.argv:
            return
        subprocess.run(["go", "test", "./internal/archive", "-run", "^Test(SDKReplay|PreviousConfirmedBody)$/s3", "-count=1", "-v"], cwd=root, check=True)
        subprocess.run(["go", "test", "./internal/daemon", "-run", "^TestAppendStore$/s3", "-count=1", "-v"], cwd=root, check=True)
        for case in (
            ["scripts/archive-test.sh", "--direct-s3"],
            ["scripts/automatic-test.sh", "--direct-s3"],
            ["scripts/namespace-test.sh"],
            ["scripts/archive-test.sh"],
        ):
            print("Running", *case, flush=True)
            subprocess.run(["bash", *case], cwd=root, check=True)
    finally:
        server.stop()


if __name__ == "__main__":
    main()
