"""Run the GitHub-hosted Pi suite. Only the loopback gateway holds the provider key."""

import argparse
from http.client import HTTPSConnection
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import subprocess
import threading

MODEL = "deepseek-ai/DeepSeek-V4.1-Flash"
LIMITS = {"serial": 32, "join": 48, "swarm": 48, "business": 112}


class Gateway(ThreadingHTTPServer):
    def __init__(self, key, limit):
        super().__init__(("127.0.0.1", 0), Chat)
        self.key = key
        self.limit = limit
        self.lock = threading.Lock()
        self.count = 0
        self.failure = None

    def reserve(self):
        with self.lock:
            if self.count >= self.limit:
                self.failure = "request limit"
                return False
            self.count += 1
            return True


class Chat(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass  # Never log prompts, responses or credentials.

    def do_POST(self):
        gateway = self.server
        if self.path != "/v1/chat/completions":
            return self.send_error(404)
        try:
            size = int(self.headers.get("Content-Length", 0))
            if not 0 < size <= 2 << 20:
                raise ValueError()
            data = json.loads(self.rfile.read(size))
            if not isinstance(data, dict) or data.get("model") != MODEL or not data.get("messages"):
                raise ValueError()
        except ValueError:
            gateway.failure = "invalid model request"
            return self.send_error(400)
        if not gateway.reserve():
            return self.send_error(429)
        data.pop("max_completion_tokens", None)
        data.update(max_tokens=4096, n=1, enable_thinking=False)
        client = HTTPSConnection("api.siliconflow.cn", timeout=105)
        try:
            client.request("POST", "/v1/chat/completions", json.dumps(data).encode(),
                           {"Content-Type": "application/json", "Authorization": "Bearer " + gateway.key})
            response = client.getresponse()
            if response.status != 200:
                gateway.failure = f"provider HTTP {response.status}"
                return self.send_error(502)
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream" if data.get("stream") else "application/json")
            self.end_headers()
            while chunk := response.read1(16384):
                self.wfile.write(chunk)
        except Exception:
            gateway.failure = "model connection failed"
            self.close_connection = True
        finally:
            client.close()


def worker(scenario, port):
    root = Path(os.environ["BARD_WORK"]).resolve()
    args = ["--business" if scenario == "business" else scenario]
    # Separate the agent's UID and environment from both the gateway and the Actions runner.
    base = ["sudo", "-n", "-u", "bard-worker", "--", "env", "-i", f"HOME={root}",
            f"PATH={root}:{root}/pi/node_modules/.bin:/usr/bin:/bin", f"BARD_SAMPLE_BINARY={root}/bard",
            f"BARD_TEST_MODEL={MODEL}", f"BARD_TEST_MODEL_URL=http://127.0.0.1:{port}/v1"]
    if port:
        command = ["bash", "samples/run.sh", "--full", *args]
    else:
        command = ["bash", "-ec", """
          pi --version
          (cd plugins && node build.js)
          SAMPLE_PI_BIN=$(command -v pi) node --input-type=module -e "await import('./samples/full/pi.mjs')"
          bash samples/run.sh "$1"
        """, "preflight", "--isolation" if scenario == "business" else scenario]
    # Do not echo arbitrary agent output to the workflow command channel.
    return subprocess.run(base + ["bash", "-c", 'cd "$HOME" && exec "$@"', "worker", *command], cwd=root.parent, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                          timeout=1050)


def verdict(result, gateway, expected):
    if gateway.failure:
        return "infrastructure: " + gateway.failure
    if result.returncode:
        if b"ERR_ASSERTION" in result.stdout or b"AssertionError" in result.stdout:
            return "acceptance: assertion failed"
        return "infrastructure: harness or service failed"
    lines = result.stdout.splitlines()
    verified = sum(line.startswith(b"LIVE ") and b" verified " in line for line in lines)
    if not gateway.count or verified != expected or not any(
            line.startswith(b"cold ") and line.endswith(b"activations passed") for line in lines):
        return "acceptance: incomplete live evidence or recovery"
    return "passed"


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("scenario", choices=LIMITS)
    parser.add_argument("--offline", action="store_true")
    options = parser.parse_args()
    name = options.scenario
    key = os.environ.pop("SILICONFLOW_API_KEY", "")
    if options.offline:
        preflight = worker(name, 0)
        if preflight.returncode:
            raise SystemExit("Offline dependency, topology or recovery check failed")
        print("Offline checks passed. No model requests.")
        return
    if not key.strip():
        raise SystemExit("Missing repository secret SILICONFLOW_API_KEY")
    with Gateway(key, LIMITS[name]) as gateway:
        threading.Thread(target=gateway.serve_forever, daemon=True).start()
        try:
            result = worker(name, gateway.server_port)
        finally:
            gateway.shutdown()
        outcome = verdict(result, gateway, 4 if name == "business" else 1)
        report = f"Pi • {name} • {MODEL} • requests {gateway.count}/{gateway.limit} • {outcome}"
        print(report)
        if summary := os.getenv("GITHUB_STEP_SUMMARY"):
            with open(summary, "a", encoding="utf-8") as output:
                print(report, file=output)
        if outcome != "passed":
            raise SystemExit(1)


if __name__ == "__main__":
    main()
