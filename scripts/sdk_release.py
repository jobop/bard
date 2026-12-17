"""Stamp temporary SDK sources and plan publication of immutable versions."""
import argparse
import json
import os
import re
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


def missing(url):
    try:
        with urlopen(url, timeout=25) as response:
            if response.status != 200:
                raise ValueError(f"Unexpected registry response: {response.status}")
    except HTTPError as error:
        if error.code == 404:
            return True
        raise
    print(f"Already published, skipping {url}")
    return False


def plan(tag, target):
    npm, python, channel = versions(tag)
    outputs = {"version": npm, "channel": channel}
    for registry, url in (
        ("npm", f"https://registry.npmjs.org/@jobop%2fbard-sdk/{npm}"),
        ("pypi", f"https://pypi.org/pypi/bard-session-sdk/{python}/json"),
    ):
        if target in (registry, "both") and missing(url):
            outputs[registry] = "true"
    return outputs


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tag")
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--stage", type=Path)
    mode.add_argument("--publish", choices=("npm", "pypi", "both"))
    mode.add_argument("--notes", action="store_true")
    args = parser.parse_args()
    if args.stage:
        stage(args.stage, args.tag)
    elif args.notes:
        print(release_notes(args.tag))
    else:
        outputs = plan(args.tag, args.publish)
        with open(os.environ["GITHUB_OUTPUT"], "a") as output:
            for key, value in outputs.items():
                print(f"{key}={value}", file=output)
