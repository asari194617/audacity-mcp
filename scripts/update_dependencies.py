#!/usr/bin/env python3
"""Find stable releases and prepare reviewable, pinned dependency updates."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
from urllib.request import Request, urlopen

from audacity_source import tree_digest
from native_pins import LOCK, PINS, audacity_desktop_url, qt_source_url

ROOT = LOCK.parent.parent
GO_VERSION = ROOT / ".go-version"
AUDACITY_REPO = "https://github.com/audacity/audacity.git"
AUDACITY_RELEASES = "https://api.github.com/repos/audacity/audacity/releases"
QT_ARCHIVE = "https://download.qt.io/archive/qt"
VERSION = re.compile(r"[0-9]+\.[0-9]+\.[0-9]+")


def fetch(url):
    request = Request(url, headers={"User-Agent": "audacity-mcp-dependency-updater"})
    token = os.environ.get("UPSTREAM_GITHUB_TOKEN")
    if token and url.startswith(AUDACITY_RELEASES + "/"):
        # Authenticate release queries to avoid the shared runner IP's rate
        # limit. Never forward this header to redirects or other distributors.
        request.add_unredirected_header("Authorization", f"Bearer {token}")
    with urlopen(request, timeout=90) as response:
        return response.read().decode("utf-8")


def version_key(version):
    if not VERSION.fullmatch(version):
        raise ValueError(f"Invalid stable version: {version}")
    return tuple(map(int, version.split(".")))


def sha256(value):
    if not re.fullmatch(r"[0-9a-f]{64}", value):
        raise ValueError(f"Invalid SHA-256: {value}")
    return value


def stable_audacity_version(release):
    if release["draft"] or release["prerelease"]:
        raise ValueError("Audacity release is not stable")
    version = release["tag_name"].removeprefix("Audacity-")
    version_key(version)
    if release["tag_name"] != f"Audacity-{version}":
        raise ValueError("Unexpected Audacity tag format")
    return version


def stable_go_versions():
    releases = json.loads(fetch("https://go.dev/dl/?mode=json"))
    return [release["version"].removeprefix("go") for release in releases if release["stable"]]


def latest_qt_version(current):
    # The worker links Qt 6. Check published patch releases across that major.
    major = version_key(current)[0]
    series = re.findall(rf'href="({major}\.[0-9]+)/"', fetch(QT_ARCHIVE + "/"))
    for candidate_series in sorted(series, key=lambda item: tuple(map(int, item.split("."))), reverse=True):
        versions = re.findall(rf'href="({re.escape(candidate_series)}\.[0-9]+)/"',
                              fetch(f"{QT_ARCHIVE}/{candidate_series}/"))
        if versions:
            return max(versions, key=version_key)
    raise ValueError("No stable Qt releases found in the official archive")


def current_version(component):
    if component == "go":
        return GO_VERSION.read_text().strip()
    return PINS[component]["version"]


def candidate_version(component):
    current = current_version(component)
    if component == "go":
        latest = max(stable_go_versions(), key=version_key)
    elif component == "audacity":
        latest = stable_audacity_version(json.loads(fetch(AUDACITY_RELEASES + "/latest")))
    else:
        latest = latest_qt_version(current)
    return latest if version_key(latest) > version_key(current) else None


def git(source, *args):
    return subprocess.check_output(["git", "-C", str(source), *args], text=True)


def audacity_pins(source, release, version):
    # The GitHub release asset digest is authoritative; CI verifies the
    # downloaded DMG against it before mounting the image.
    name = f"audacity-macOS-{version}-arm64.dmg"
    asset = next((asset for asset in release["assets"] if asset["name"] == name), None)
    if asset is None:
        raise ValueError(f"Audacity release is missing {name}")
    if asset["browser_download_url"] != audacity_desktop_url(version):
        raise ValueError("Unexpected Audacity desktop download URL")
    digest = asset["digest"]
    if not digest or not digest.startswith("sha256:"):
        raise ValueError("Audacity release is missing its desktop SHA-256")

    submodules = {}
    for line in git(source, "submodule", "status", "--recursive").splitlines():
        match = re.fullmatch(r" ([0-9a-f]{40}) (.+?)(?: \(.*\))?", line)
        if not match:
            raise ValueError(f"Audacity submodule is not at its pinned revision: {line}")
        revision, path = match.groups()
        submodules[path] = revision
    if not {"muse", "muse_deps"} <= submodules.keys():
        raise ValueError("Audacity release does not contain the expected Muse submodules")
    files = git(source, "ls-files", "--cached", "--recurse-submodules", "-z")
    paths = (source / name for name in files.split("\0") if name)
    return {
        "version": version,
        "revision": git(source, "rev-parse", "HEAD^{commit}").strip(),
        "submodules": submodules,
        "tree_sha256": tree_digest(source, paths),
        "desktop_sha256": sha256(digest.removeprefix("sha256:")),
    }


def replace_in_files(paths, replacements):
    for relative in paths:
        path = ROOT / relative
        text = path.read_text()
        for old, new in replacements:
            text = text.replace(old, new)
        path.write_text(text)


def update_audacity(version):
    release = json.loads(fetch(f"{AUDACITY_RELEASES}/tags/Audacity-{version}"))
    if stable_audacity_version(release) != version:
        raise ValueError("Audacity release does not match the requested version")
    old = PINS["audacity"]
    with tempfile.TemporaryDirectory(prefix="audacity-upstream-") as directory:
        source = Path(directory) / "source"
        subprocess.run(["git", "clone", "--depth", "1", "--branch", release["tag_name"],
                        "--recurse-submodules", "--shallow-submodules", AUDACITY_REPO, str(source)],
                       check=True)
        pins = audacity_pins(source, release, version)
        filters = source / "au3/libraries/au3-math"
        # Keep the separately vendored Biquad implementation and its provenance
        # aligned with the worker release. Any compatibility change goes through CI.
        filter_sources = {name: (filters / name).read_bytes() for name in ("Biquad.cpp", "Biquad.h")}
    PINS["audacity"] = pins
    for name, data in filter_sources.items():
        (ROOT / "internal/filters" / name).write_bytes(data)
    replace_in_files([
        "LICENSES/NativeRuntime.txt", "LICENSES/Distribution.txt", "internal/filters/UPSTREAM.md",
        "README.md", "docs/architecture.md", "docs/headless-projects.md",
        "docs/mcp-setup.md", "internal/projects/worker_probe.go",
    ], [(old["version"], version), (old["revision"], pins["revision"])])


def update_qt(version):
    old = PINS["qt"]
    if version_key(version)[0] != version_key(old["version"])[0]:
        raise ValueError("Qt major upgrades require changing the worker integration")
    checksums = {}
    for module in old["source_sha256"]:
        name = f"{module}-everywhere-src-{version}.tar.xz"
        # Qt publishes a SHA-256 sidecar for each archive. Verify its file
        # name when present; the packaging path checks the downloaded bytes.
        url = f"{qt_source_url(version)}/{name}.sha256"
        checksum = fetch(url).split()
        if len(checksum) != 2 or checksum[1].lstrip("*") != name:
            raise ValueError(f"Unexpected Qt checksum file: {url}")
        checksums[module] = sha256(checksum[0])
    PINS["qt"] = {"version": version, "source_sha256": checksums}
    replace_in_files(["LICENSES/NativeRuntime.txt", "docs/headless-projects.md"], [
        (qt_source_url(old["version"]), qt_source_url(version)),
        (old["version"], version),
    ])


def update_go(version):
    if version not in stable_go_versions():
        raise ValueError(f"Go {version} is not listed as a stable release")
    GO_VERSION.write_text(version + "\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("component", choices=["go", "audacity", "qt"])
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--check", action="store_true", help="Print a newer stable version, if any")
    mode.add_argument("--version", help="Prepare the specified newer stable release")
    args = parser.parse_args()
    if args.check:
        version = candidate_version(args.component)
        if version:
            print(version)
        return
    if version_key(args.version) <= version_key(current_version(args.component)):
        parser.error("version must be newer than the current pin")
    if args.component == "go":
        update_go(args.version)
    else:
        if args.component == "audacity":
            update_audacity(args.version)
        else:
            update_qt(args.version)
        LOCK.write_text(json.dumps(PINS, indent=2) + "\n")


if __name__ == "__main__":
    main()
