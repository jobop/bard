"""Move only game artifacts via an isolated, controller-authenticated Git branch."""

import hashlib
import json
import os
import re
import subprocess
from pathlib import PurePosixPath

from plan import BASE, save

MAX_FILES = 128
MAX_BYTES = 8 << 20
SUFFIXES = set(
    ".html .htm .css .js .mjs .cjs .ts .tsx .jsx .py .go .rs .java .c .cpp .h .json .txt .svg .png .jpg .jpeg .gif .webp .wav .ogg .mp3 .woff .woff2 .ttf .toml .mod .sum .lock .lua .sh".split()
)
SECRET = re.compile(
    rb"(?i)-----BEGIN [^\n]*PRIVATE KEY-----|(?:github_pat_|gh[pousr]_|e2b_|sk-|pk-)[a-z0-9_-]{20,}"
)


def eligible(path):
    parts = PurePosixPath(path).parts
    if (
        not parts
        or path.startswith("/")
        or any(
            p.startswith(".")
            or p in {"node_modules", "__pycache__", "vendor", "target"}
            for p in parts
        )
    ):
        return False
    if not all(
        re.fullmatch(r"[\w][\w .-]{0,127}", p) and not p.endswith((".", " "))
        for p in parts
    ):
        return False
    return "/".join(parts) == path and PurePosixPath(path).suffix.lower() in SUFFIXES


def checked(data, digest):
    if len(data) > MAX_BYTES or hashlib.sha256(data).hexdigest() != digest:
        raise ValueError("oversize artifact or workspace changed during publication")
    if SECRET.search(data) or any(
        os.environ.get(k) and os.environ[k].encode() in data
        for k in ("GH_TOKEN", "GITHUB_TOKEN", "SILICONFLOW_API_KEY", "E2B_API_KEY")
    ):
        raise ValueError("suspected credential in artifact")
    return data


def validate_repo(repo):
    if (
        not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9-]*/[\w-]+", repo)
        or repo.lower() == "jobop/bard"
    ):
        raise ValueError("supply a dedicated private OWNER/REPO")
    meta = json.loads(subprocess.check_output(["gh", "api", "repos/" + repo]))
    if not (
        meta["private"]
        and meta["permissions"]["push"]
        and meta["full_name"].lower() == repo.lower()
    ):
        raise ValueError("private test repo with push access required")
    return "https://github.com/" + repo + ".git"


class Delivery:
    def __init__(self, fleet, repo, include_prototype=False):
        self.include_prototype = include_prototype
        self.remote = (
            validate_repo(repo) if repo else str(fleet.output.resolve() / "local.git")
        )
        self.fleet = fleet
        self.folder = fleet.output / "artifacts.git"
        self.folder.mkdir()
        self.git("init", "--bare", "--quiet")
        if not repo:
            self.git("init", "--bare", "--quiet", self.remote)
        self.tip = None
        self.available = False
        self.tree = None
        self.ref = None
        self.events = []
        self.files = {}

    def git(self, *args, data=None):
        env = {
            k: v
            for k, v in os.environ.items()
            if k not in ("SILICONFLOW_API_KEY", "E2B_API_KEY")
        }
        env.update(GIT_TERMINAL_PROMPT="0", GIT_CONFIG_NOSYSTEM="1")
        proc = subprocess.run(
            [
                "git",
                "-c",
                "credential.helper=",
                "-c",
                "credential.helper=!gh auth git-credential",
                "-c",
                "core.hooksPath=/dev/null",
                "-c",
                "user.name=Bard Squad",
                "-c",
                "user.email=squad@example.invalid",
                *args,
            ],
            env=env,
            cwd=self.folder,
            input=data,
            stdout=subprocess.PIPE,
            timeout=90,
            check=True,
        )
        return proc.stdout.decode().strip()

    def record(self, event):
        self.events.append(event)
        save(self.fleet.output / "delivery.json", self.events)

    def publish(self, index, trace, after):
        if index not in (
            (1, 2, 4) if self.include_prototype else (2, 4)
        ) or not re.fullmatch("[0-9a-f]{32}", trace):
            raise ValueError("invalid delivery")
        ref = "refs/heads/runs/" + trace
        if self.ref and self.ref != ref:
            raise ValueError("trace changed")
        if not self.ref and self.git("ls-remote", self.remote, ref):
            raise ValueError("test branch already exists")
        self.ref = ref
        files = {p: h for p, h in after.items() if eligible(p)}
        if len(files) > MAX_FILES:
            raise ValueError("too many files")
        if not files:
            self.available = False
            self.record(dict(turn=index, action="empty", ref=ref))
            return None
        self.git("read-tree", "--empty")
        total = 0
        for path, digest in sorted(files.items()):
            box = self.fleet.boxes["n1" if index == 1 else "n2"]
            content = checked(
                box.files.read(BASE + "/work/" + path, format="bytes"), digest
            )
            total += len(content)
            if total > MAX_BYTES:
                raise ValueError("artifact too large")
            blob = self.git("hash-object", "-w", "--stdin", data=content)
            self.git("update-index", "--add", "--cacheinfo", "100644", blob, path)
        tree = self.git("write-tree")
        changed = tree != self.tree
        if changed:
            parent = ["-p", self.tip] if self.tip else []
            commit = self.git(
                "commit-tree", tree, *parent, "-m", f"Artifact handoff, turn {index}"
            )
            self.git("update-ref", ref, commit)
            self.git("push", "--quiet", self.remote, ref + ":" + ref)
            self.tip, self.tree, self.files = commit, tree, files
        remote = self.git("ls-remote", self.remote, ref).split()
        if remote != [self.tip, ref]:
            raise RuntimeError("GitHub ref diverged from delivery")
        self.record(
            dict(
                turn=index,
                action="publish",
                commit=self.tip,
                changed=changed,
                files=files,
                ref=ref,
            )
        )
        self.available = True
        return self.tip

    def checkout(self, index, node):
        if {2: "n2", 3: "n3", 4: "n2", 5: "n3", 6: "n1"}.get(
            index
        ) != node or not self.available:
            raise ValueError("unexpected checkout")
        # Fetch only this trace. The guest receives a Git bundle without
        # GitHub credentials or any other experiment's branches.
        pin = "refs/heads/verified"
        self.git("fetch", "--quiet", "--no-tags", self.remote, self.ref)
        if self.git("rev-parse", "FETCH_HEAD") != self.tip:
            raise RuntimeError("remote changed after publication")
        self.git("update-ref", pin, self.tip)
        bundle = self.fleet.output / f"turn-{index}.bundle"
        self.git("bundle", "create", str(bundle), pin)
        if bundle.stat().st_size > 24 << 20:
            raise ValueError("bundle too large")
        b = self.fleet.boxes[node]
        name = f"delivery-{index}"
        b.files.write(f"{BASE}/{name}.bundle", bundle.read_bytes())
        # Keep the old work tree intact, including any product prototype.
        result = b.commands.run(
            f"""set -eu
cd {BASE}
test ! -e {name}.prior
git clone -q -b verified {name}.bundle {name}.new
git -C {name}.new remote remove origin
git -C {name}.new checkout -q --detach {self.tip}
test "$(git -C {name}.new rev-parse HEAD)" = "{self.tip}"
test -z "$(git -C {name}.new status --porcelain)"
mv work {name}.prior
mv {name}.new work
git -C work rev-parse HEAD""",
            timeout=60,
        )
        if result.stdout.strip() != self.tip:
            raise RuntimeError("failed to install pinned commit")
        self.record(dict(turn=index, node=node, action="checkout", commit=self.tip))
        return self.tip
