#!/usr/bin/env python3
"""Check Bard release evidence offline. Supply a local Git repository containing the tags."""
import argparse
from functools import lru_cache
from pathlib import Path
import json
import os
import re
import subprocess
import sys
import tempfile

HERE = Path(__file__).resolve().parent
PINS = {
    4: "9b80fbcb9b5c6f5b9d131c16e0f072b58270c546",
    5: "154a8c3244a674f9d30ddcb04d2dbfbd04a85391",
    6: "34d281ea16e3b34b74a9729d8032dd8b0e99812d",
    10: "998568f1604ce8556f9f86819d65e04c9da4ca16",
    11: "3d6487df9f8c127acd831871522b62ffb72f8187",
    12: "a8311a9e1d86018367cc59104eea5db43ffc9d7d",
}
# Individual implementation signatures and test assertions. These are literal substrings.
CHECKS = {
    4: {
        "internal/server/sdk_direct.go": ["addr := s.cfg.Archives[t]", "discovery.RestoreStream"],
    },
    5: {
        "internal/server/events.go": ["func eventRecord(", "e.RecordedAt = 0"],
        "internal/server/local_write.go": ["func (q localWrite) split(", "local registration backlog full"],
        "internal/server/replica.go": ["c.maxPending = api.MaxObservations + 1"],
        "internal/api/observation.go": ["const MaxObservations = 16384"],
        "internal/server/sdk_direct_test.go": ["TestReportSplitAtomicAndReplay", "send(1, 507, e)"],
        "docs/reference.md": ["healthy `/syncz` and zero pending entries", "increase registry `mysql.generation`", "Avoid mixed protocol versions"],
        "internal/server/sdk_direct.go": ["addr := in.Address", '"ambiguous Store locator", 400', '"untrusted Store for active Session", 409'],
        "internal/server/catalog.go": ["func (s *Registry) acceptsArchive(", "len(s.cfg.Archives) == 0"],
        "sdk/python/bard_direct.py": ['descriptor["address"] = self.store.address'],
        "sdk/typescript/direct.js": ["address: this.s3 ? undefined : this.store.address"],
        "cmd/bard/components.go": ["store.redis requires address and S3 storage without store.mysql"],
        "internal/archive/index_queue.go": ['dir = ".bard-store"', "limit = 1000", "> 1<<30", '202: "accepted"', "receipt_id", "409"],
        "cmd/bard/quick.go": ["startup flags require --auth none"],
        "internal/archive/redis.go": ["'EXAT'"],
    },
    6: {
        "cmd/bard/quick.go": ['"auth", "none"', "127.0.0.1:8080", "127.0.0.1:8081", '"storage", "memory"'],
        "cmd/bard/components_test.go": ["TestAuthenticationDefaults", '{"auth":null}'],
        "internal/api/api.go": ["func (c *Config) DefaultAuth()", 'c.Auth.Mode = "mtls"', "c.Nodes != nil", "RegistryURL"],
        "internal/daemon/control.go": ["ValidateServers", "registry origin without credentials or path"],
        "internal/daemon/storage.go": ['port = "443"', 'port = "80"'],
        "internal/daemon/storage_test.go": ["TestNoAuthGatewayOrigins", "https://gateway/secret"],
        "internal/archive/redis.go": ["'EXPIREAT', KEYS[2]", "'EXPIREAT', KEYS[5], tonumber(ARGV[4])+86400"],
        "internal/archive/redis_worker.go": ["acquireRedisLock", "uploadLease = 15 * time.Second", "uploadLease / 3", "PEXPIRE"],
        "scripts/store/redis_lock.py": ["[200, 409, 409]", '"PTTL"'],
        ".github/workflows/ci.yml": ["redis-5.0.14"],
        "docs/reference.md": ["`tls: false`", "omit `user`", "EVALSHA"],
    },
    10: {
        "cmd/bard/quick.go": ['if mode == "server" && store != ""'],
        "sdk/python/bard_sdk.py": ["def __init__(self, harness, *,"],
    },
    11: {
        "cmd/bard/components.go": ["const allComponents", "./catalog.json", "./sessions"],
        "cmd/bard/main.go": ["--all", "only the HTTP Store accepts auth", "127.0.0.1:8082"],
        "cmd/bard/doctor.go": ["func selfTest()", "daemon.CheckHandoff"],
        "internal/daemon/check.go": ["bytes.Equal(body, data)"],
        "cmd/bard/memory.go": ['defaultSources(home, "visible")', 'base.OTLPListen != "" && base.Publishes()'],
        "cmd/bard/quick.go": ["127.0.0.1:4318"],
        "cmd/bard/quick_test.go": ["TestRemoteSourceDefaults", "--publish-sessions=false", "--pi-dir"],
        "sdk/python/bard_sdk.py": ['harness="x-app"', '"app-" + uuid4().hex', "def session(", "subprocess.run(self.command"],
        "sdk/typescript/index.ts": ["async withSession", "execFile(binary", "require an explicit publisher"],
        "sdk/CHANGELOG.md": ["remove explicit anonymous authentication blocks", "publish visible text"],
    },
    12: {
        "sdk/python/bard_sdk.py": ["strict=False, on_error=None", "yield scope", "time.time_ns() // 1000", "AF_UNIX", "BARD_SOCKET", '["--stream"]'],
        "sdk/typescript/index.ts": ["active?: Delivery", "if (this.config.strict) throw error", "publishSnapshot", "process.platform !== 'win32'", "timeout = 15000"],
        "scripts/sdk-scope-test.py": ["range(100)", "strict mode ran application"],
        "scripts/sdk-simplified-test.mjs": ["assert.equal(ran, 1)"],
        "cmd/bard/sdk.go": ["func sdkRequest(socket string, stream bool)", "/v1/sdk", "for scan.Scan()"],
        "scripts/sdk-bridge-test.py": ["proc is client._bridge", "assert.equal(proc,b.bridge)"],
        "plugins/README.md": ["bard install dsh --profile tui", "covers all managed profiles", "cordis.patch.yml.before-bard"],
        "internal/onboard/manager.go": ["func (t target) expand(", "validProfile.MatchString", 'profile = "headless"', "r.Backups[rel]"],
        "internal/onboard/manager_test.go": ["TestSharedSkillAndProfileBackups"],
        "sdk/CHANGELOG.md": ["Single writers can omit revisions", "npx bard-sdk install"],
    },
}

def require(value, reason):
    if not value:
        raise SystemExit(reason)

def git(*args):
    return subprocess.check_output(["git", "-C", str(opts.repository), *args])

@lru_cache(maxsize=None)
def source(n, path):
    return git("show", f"{PINS[n]}:{path}").decode()

def run_sdk_tests(n):
    # Export individual files into a disposable directory. No checkout, build or network.
    with tempfile.TemporaryDirectory(prefix="sdk-", dir=opts.scratch) as directory:
        root = Path(directory).resolve()
        env = dict(os.environ, TMPDIR=str(root), HOME=str(root))
        paths = git("ls-tree", "-r", "--name-only", PINS[n], "--", "sdk/typescript", "sdk/python").decode().splitlines()
        paths.append("scripts/sdk-simplified-test.mjs")
        if n == 12:
            paths.append("scripts/sdk-scope-test.py")
        for rel in paths:
            path = root / rel
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(git("show", f"{PINS[n]}:{rel}"))
        subprocess.run(["node", "--experimental-strip-types", "scripts/sdk-simplified-test.mjs"], cwd=root, env=env, check=True)
        if n == 12:
            subprocess.run([sys.executable, "-B", "scripts/sdk-scope-test.py"], cwd=root, env=env, check=True)

def main():
    signatures = 0
    for n, commit in PINS.items():
        tag = f"v0.1.{n}"
        require(git("rev-parse", f"refs/tags/{tag}^{{commit}}").decode().strip() == commit, f"Unexpected revision for {tag}")
        for path, needles in CHECKS[n].items():
            content = source(n, path)
            for needle in needles:
                require(needle in content, f"Missing {tag}:{path} -> {needle}")
                signatures += 1
    require("'EXAT'" not in source(6, "internal/archive/redis.go"), "Redis EXAT remains")
    require('if mode == "server" && store != ""' not in source(11, "cmd/bard/quick.go"), "Legacy Server flag remains")
    seen = set()
    for n in (5, 6, 11, 12):
        git("merge-base", "--is-ancestor", PINS[n-1], PINS[n])
        changes = set(git("rev-list", f"{PINS[n-1]}..{PINS[n]}").splitlines())
        require(changes and not seen.intersection(changes), "Overlapping or empty commit range")
        seen.update(changes)
    print(f"Verified {len(PINS)} tag commits, four disjoint ranges, {signatures} source signatures and two removals.", flush=True)
    if opts.cases.exists():
        cases = json.loads(opts.cases.read_text(encoding="utf-8"))
        require(len(cases) == 4, "Expected four release cases")
        for n, case in zip((5, 6, 11, 12), cases):
            key = f"release-0-1-{n}"
            require(case["id"] == key and len(case["records"]) == 3, key)
            for kind in ("summary", "structured"):
                require(0 < len(case[kind].split()) <= 85, f"{key} {kind}")
            for record in case["records"]:
                require(100 <= len(record["body"].split()) <= 160, record["title"])
                paths = re.findall(r'\b[\w./-]+\.(?:go|ts|js|mjs|py|md|sql)\b', record["body"])
                require(paths, f"No referenced files for {record['title']}")
                for path in paths:
                    require(source(n, path), f"Missing {path}")
        print("Checked handoff and record lengths and file references in all twelve records.", flush=True)
    if opts.sdk_tests:
        for n in (11, 12):
            run_sdk_tests(n)

if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("repository", nargs="?", type=Path, default=Path(os.environ.get("BARD_REPO", ".")))
    parser.add_argument("--cases", type=Path, default=HERE / "cases.json")
    parser.add_argument("--sdk-tests", action="store_true", help="Run offline SDK tests with Python and Node.js installed")
    parser.add_argument("--scratch", type=Path, default=Path.cwd())
    opts = parser.parse_args()
    main()
