"""Stamp temporary SDK sources and plan publication of immutable versions."""
import argparse
import json
import os
import re
import subprocess
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import urlopen


NUMBER = r"(?:0|[1-9][0-9]*)"
TAG = re.compile(rf"v({NUMBER}\.{NUMBER}\.{NUMBER})(?:-(alpha|beta|rc|dev)\.({NUMBER}))?")


def versions(tag):
    match = TAG.fullmatch(tag)
    if not match:
        raise ValueError("Use vX.Y.Z or vX.Y.Z-{alpha,beta,rc,dev}.N for both registries")
    base, kind, serial = match.groups()
    suffix = {"alpha": "a", "beta": "b", "rc": "rc", "dev": ".dev"}
    python = base + suffix[kind] + serial if kind else base
    return tag[1:], python, "next" if kind else "latest"


def release_notes(tag):
    """Show the exact package targets even if a registry is still publishing."""
    if not TAG.fullmatch(tag):
        return "This Bard tag has no corresponding SDK version."
    npm, python, _ = versions(tag)
    repo = "https://github.com/jobop/bard"
    return f"""## SDKs

[Integration guide]({repo}/tree/{tag}/sdk) · [Examples]({repo}/tree/{tag}/samples/sdk) · [Publication status]({repo}/actions/workflows/sdk.yml?query=branch%3A{tag})

Use the matching Bard executable and start `bard daemon --no-install`.
Each registry publishes independently. Check availability before installing.

| SDK | Registry | Pinned install |
| --- | --- | --- |
| Python | [PyPI {python}](https://pypi.org/project/bard-session-sdk/{python}/) | `python3 -m pip install bard-session-sdk=={python}` |
| TypeScript | [npm {npm}](https://www.npmjs.com/package/@jobop/bard-sdk/v/{npm}) | `npm install --save-exact @jobop/bard-sdk@{npm}` |"""


def stage(root, tag):
    npm, python, _ = versions(tag)
    package = root / "ts/package.json"
    project = root / "py/pyproject.toml"
    data = json.loads(package.read_text())
    if data["name"] != "@jobop/bard-sdk":
        raise ValueError("Unexpected npm package")
    toml, count = re.subn(r'(?m)^version = "[^"]+"$', f'version = "{python}"', project.read_text())
    if count != 1 or 'name = "bard-session-sdk"' not in toml:
        raise ValueError("Unexpected Python package metadata")
    data["version"] = npm
    package.write_text(json.dumps(data) + "\n")
    project.write_text(toml)
    for path in (package, project, root / "ts/README.md", root / "py/README.md"):
        text = path.read_text()
        for kind in ("tree", "blob"):
            prefix = f"https://github.com/jobop/bard/{kind}/"
            text = text.replace(prefix + "main/", prefix + tag + "/")
        if path.name == "README.md":
            text = text.replace("jobop/bard/releases)", f"jobop/bard/releases/tag/{tag})")
            text = text.replace("pip install bard-session-sdk\n", f"pip install bard-session-sdk=={python}\n")
            text = text.replace("save-exact @jobop/bard-sdk\n", f"save-exact @jobop/bard-sdk@{npm}\n")
        path.write_text(text)


def metadata(url):
    try:
        with urlopen(url, timeout=25) as response:
            if response.status != 200:
                raise ValueError(f"Unexpected registry response: {response.status}")
            data = json.load(response)
            if not isinstance(data, dict):
                raise ValueError("Invalid registry metadata")
            return data
    except HTTPError as error:
        if error.code == 404:
            return None
        raise


def plan(tag, target):
    npm, python, channel = versions(tag)
    outputs = {"version": npm, "channel": channel}
    if target in ("npm", "both"):
        package = metadata("https://registry.npmjs.org/@jobop%2fbard-sdk")
        if package is None:
            outputs.update(npm="true", npm_auth="token")
        elif npm in package["versions"]:
            print(f"Already published, skipping @jobop/bard-sdk@{npm}")
        elif set(package["versions"]) == {"0.0.0-stage"}:
            print("npm has a staging placeholder. Check the public package without re-uploading.")
            outputs.update(npm="true", npm_auth="pending")
        else:
            outputs.update(npm="true", npm_auth="oidc")
    if target in ("pypi", "both"):
        if metadata(f"https://pypi.org/pypi/bard-session-sdk/{python}/json") is None:
            outputs["pypi"] = "true"
        else:
            print(f"Already published, skipping bard-session-sdk=={python}")
    return outputs


def retry_tag(run_id, repo, api):
    """Only accept verified artifacts from an original tag push in this repository."""
    if not re.fullmatch(r"[1-9][0-9]*", run_id):
        raise ValueError("Expected a numeric SDK run ID")
    path = f"repos/{repo}/actions/runs/{run_id}"
    run = api(path)
    tag = run["head_branch"]
    versions(tag)
    if (run["event"] != "push" or run["path"] != ".github/workflows/sdk.yml"
            or run["head_repository"]["full_name"] != repo or run["status"] != "completed"):
        raise ValueError("Expected a completed SDK tag push from this repository")
    if api(f"repos/{repo}/commits/refs/tags/{tag}")["sha"] != run["head_sha"]:
        raise ValueError("Tag no longer matches the SDK build")
    jobs = api(path + "/jobs")["jobs"]
    if not any(job["name"] == "SDK transports and packages" and job["conclusion"] == "success"
               for job in jobs):
        raise ValueError("SDK verification did not pass")
    return tag


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tag", nargs="?")
    parser.add_argument("--npm-run")
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--stage", type=Path)
    mode.add_argument("--publish", choices=("npm", "pypi", "both"))
    mode.add_argument("--notes", action="store_true")
    args = parser.parse_args()
    if args.npm_run is not None:
        if (args.tag or args.publish != "npm" or os.environ["GITHUB_REF"] != "refs/heads/main"
                or os.environ["GITHUB_EVENT_NAME"] != "workflow_dispatch"):
            parser.error("Retry a previous SDK run only from main with publish=npm")
        args.tag = retry_tag(args.npm_run, os.environ["GITHUB_REPOSITORY"],
                             lambda path: json.loads(subprocess.check_output(["gh", "api", path])))
        print(f"Reusing verified npm package from {args.tag}, run {args.npm_run}")
    if not args.tag:
        parser.error("Expected a version tag")
    if args.stage:
        stage(args.stage, args.tag)
    elif args.notes:
        print(release_notes(args.tag))
    else:
        outputs = plan(args.tag, args.publish)
        with open(os.environ["GITHUB_OUTPUT"], "a") as output:
            for key, value in outputs.items():
                print(f"{key}={value}", file=output)
