#!/usr/bin/env python3
"""Record build inputs and startup libraries for the macOS project worker."""

import argparse
from collections import defaultdict
from ctypes import CDLL, c_char_p
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess

import audacity_source


def run(*command, env=None):
    return subprocess.check_output(command, env=env, text=True).strip()


def sha256(path):
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def setting(text, name):
    match = re.search(rf'^set\({name}\s+"?([^"\s)]+)', text, re.MULTILINE)
    if not match:
        raise ValueError(f"missing {name}")
    return match[1]


def worker_inputs(ninja, build):
    inputs = run(ninja, "-C", build, "-t", "inputs", "-E", "audacity-project-worker").splitlines()
    paths = {build / name for name in inputs}
    # Ninja's input list omits headers learned from the compiler dependency log.
    for line in run(ninja, "-C", build, "-t", "deps").splitlines():
        if not line.startswith(" "):
            target, _, state = line.partition(": #deps ")
            selected = state.endswith("(VALID)") and build / target in paths
        elif selected:
            paths.add(build / line.strip())
    return paths


def startup_libraries(worker):
    env = {key: value for key, value in os.environ.items() if not key.startswith(("DYLD_", "QT_"))}
    result = subprocess.run([worker, "--protocol-version"], check=True, capture_output=True,
                            text=True, env={**env, "DYLD_PRINT_LIBRARIES": "1"})
    libraries = {Path(match[1]) for match in re.finditer(
        r"^dyld\[\d+\]:\s+(?:<[^>]+>\s+)?(/.+)$", result.stderr, re.MULTILINE
    )}
    return sorted(libraries - {worker})


def native_package(name, files, loaded, deps, recipes, lock, revision, worker_source):
    directory = deps / name
    spec = recipes / "recipes" / name / "spec.cmake"
    if name == "sqlite":
        spec = worker_source / "sqlite-spec.cmake"
    settings = spec.read_text()
    version = setting(settings, "DEP_VERSION")
    package = {
        "version": version,
        "recipe": f"https://github.com/musescore/muse_deps/tree/{revision}/recipes/{name}",
        "build_inputs": sorted(str(path.relative_to(directory)) for path in files),
        "startup_libraries": {str(path.relative_to(directory)): sha256(path) for path in sorted(loaded)},
    }
    if name == "sqlite":
        package["recipe_override"] = "native/project-worker/sqlite.cmake"
        package["source_url"] = setting(settings, "DEP_SOURCE_URL")
        package["source_sha256"] = setting(settings, "DEP_SOURCE_SHA256")
    prebuilt = directory / ".prebuilt"
    if prebuilt.is_file():
        archive = prebuilt.read_text().strip()
        locks = [entry for entry in lock if entry[:2] == [name, version] and entry[4:5] == [archive]]
        if len(locks) != 1:
            raise ValueError(f"{name} prebuilt archive does not match its locked recipe")
        package["prebuilt"] = dict(zip(("archive", "sha256", "release"), locks[0][4:]))
    else:
        for stamp in (".build_stamp", ".populated"):
            path = directory / stamp
            if path.is_file():
                package["source_resolution_stamp"] = path.read_text().strip()
                break
        else:
            raise ValueError(f"{name} is missing its source build receipt")
    return package


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("audacity_source", "build_dir", "qt_prefix", "output"):
        parser.add_argument(name, type=Path)
    args = parser.parse_args()

    upstream, build, qt = (path.resolve() for path in (args.audacity_source, args.build_dir, args.qt_prefix))
    root = Path(__file__).resolve().parent.parent
    cache = (build / "CMakeCache.txt").read_text()
    ninja = re.search(r"^CMAKE_MAKE_PROGRAM:FILEPATH=(.+)$", cache, re.MULTILINE)[1]
    if f"CMAKE_HOME_DIRECTORY:INTERNAL={upstream}\n" not in cache:
        raise ValueError("CMake build does not match the Audacity source directory")

    worker = build / "project-worker/audacity-project-worker"
    deps = build / "_deps"
    loaded = startup_libraries(worker)
    qt_libraries = [path for path in loaded if path.is_relative_to(qt)]
    sqlite_libraries = [path for path in loaded if path.is_relative_to(deps / "sqlite")]
    if len(sqlite_libraries) != 1 or not qt_libraries:
        raise ValueError("worker did not load the expected Qt and SQLite libraries")

    package_inputs = defaultdict(set)
    runtime_inputs = defaultdict(set)
    for path in worker_inputs(ninja, build):
        if path.is_file() and path.is_relative_to(deps):
            package_inputs[path.relative_to(deps).parts[0]].add(path)
    for path in loaded:
        if path.is_relative_to(deps):
            runtime_inputs[path.relative_to(deps).parts[0]].add(path)
        elif path not in qt_libraries and not str(path).startswith(("/usr/lib/", "/System/Library/")):
            raise ValueError(f"worker loaded a library outside the audited roots: {path}")

    recipes = upstream / "muse_deps"
    if (upstream / ".git").exists():
        revision = run("git", "-C", upstream, "rev-parse", "HEAD")
        submodules = run("git", "-C", upstream, "submodule", "status", "--recursive").splitlines()
        recipes_revision = run("git", "-C", recipes, "rev-parse", "HEAD")
    else:
        # Only attribute the Git pins to a verified archive tree.
        audacity_source.verify(upstream)
        revision = audacity_source.REVISION
        submodules = [f" {rev} {name}" for name, rev in audacity_source.SUBMODULES.items()]
        recipes_revision = audacity_source.SUBMODULES["muse_deps"]
    lock = [entry.split() for entry in (recipes / "prebuilt.lock").read_text().splitlines()]
    packages = {
        name: native_package(name, package_inputs[name], runtime_inputs[name],
                             deps, recipes, lock, recipes_revision, root / "native" / "project-worker")
        for name in sorted(package_inputs.keys() | runtime_inputs.keys())
    }
    sqlite = CDLL(str(sqlite_libraries[0]))
    sqlite.sqlite3_libversion.restype = c_char_p
    sqlite.sqlite3_sourceid.restype = c_char_p
    packages["sqlite"]["loaded_version"] = sqlite.sqlite3_libversion().decode()
    packages["sqlite"]["source_id"] = sqlite.sqlite3_sourceid().decode()
    if packages["sqlite"]["loaded_version"] != packages["sqlite"]["version"]:
        raise ValueError("loaded SQLite version does not match its recipe")
    if not sqlite.sqlite3_compileoption_used(b"MAX_EXPR_DEPTH=1000"):
        raise ValueError("loaded SQLite does not enforce the default expression-depth limit")
    packages["sqlite"]["max_expression_depth"] = 1000

    audacity_settings = (upstream / "version.cmake").read_text()
    version = ".".join(setting(audacity_settings, f"MUSE_APP_VERSION_{part}")
                       for part in ("MAJOR", "MINOR", "PATCH"))
    qt_version = setting((qt / "lib/cmake/Qt6/Qt6ConfigVersionImpl.cmake").read_text(), "PACKAGE_VERSION")
    inventory = {
        "scope": "macOS development worker build inputs and startup libraries",
        "project_revision": run("git", "-C", root, "rev-parse", "HEAD"),
        "worker": {"sha256": sha256(worker), "architecture": run("xcrun", "lipo", "-archs", worker)},
        "audacity": {
            "version": version,
            "revision": revision,
            "submodules": submodules,
        },
        "muse_deps_revision": recipes_revision,
        "native_packages": packages,
        "qt": {
            "version": qt_version,
            "startup_libraries": {str(path.relative_to(qt)): sha256(path) for path in qt_libraries},
        },
        "macos_libraries": [str(path) for path in loaded if str(path).startswith(("/usr/lib/", "/System/Library/"))],
    }
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(json.dumps(inventory, indent=2) + "\n")


if __name__ == "__main__":
    main()
