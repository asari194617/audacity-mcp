#!/usr/bin/env python3
"""Relocate, sign and archive the libraries needed by the macOS console worker."""

import argparse
import os
from pathlib import Path
import platform
import shutil
import subprocess
import tarfile
import tempfile

SYSTEM_PREFIXES = ("/usr/lib/", "/System/Library/")
LIBRARY_COMMANDS = {
    "LC_LOAD_DYLIB", "LC_LOAD_WEAK_DYLIB", "LC_REEXPORT_DYLIB",
    "LC_LOAD_UPWARD_DYLIB", "LC_LAZY_LOAD_DYLIB",
}
WORKER = "audacity-project-worker"


def tool(*args):
    return subprocess.check_output(args, text=True).strip()


def load_commands(path, arch):
    dependencies, rpaths = [], []
    command = ""
    for line in tool("otool", "-arch", arch, "-l", path).splitlines():
        field, _, value = line.strip().partition(" ")
        if field == "cmd":
            command = value
        elif field == "name" and command in LIBRARY_COMMANDS:
            dependencies.append(value.rsplit(" (offset ", 1)[0])
        elif field == "path" and command == "LC_RPATH":
            rpaths.append(value.rsplit(" (offset ", 1)[0])
    return dependencies, rpaths


def local_path(text, loader, executable):
    for token, parent in (("@loader_path/", loader.parent),
                          ("@executable_path/", executable.parent)):
        if text.startswith(token):
            return parent / text[len(token):]
    return Path(text)


def locate(reference, loader, executable, rpaths, allowed):
    if reference.startswith("@rpath/"):
        name = reference.removeprefix("@rpath/")
        candidates = (path / name for path in rpaths)
    else:
        candidates = (local_path(reference, loader, executable),)
    for candidate in candidates:
        if candidate.is_file():
            resolved = candidate.resolve()
            if any(resolved.is_relative_to(root) for root in allowed):
                return resolved
            raise ValueError(f"dependency is outside the Audacity and Qt builds: {resolved}")
    raise ValueError(f"{loader.name} cannot resolve {reference}")


def framework(source):
    return next((parent for parent in source.parents if parent.suffix == ".framework"), None)


def archive_name(source):
    parent = framework(source)
    return Path(parent.name, source.name) if parent else Path(source.name)


def closure(worker, qt, arch):
    _, executable_rpaths = load_commands(worker, arch)
    roots = (worker.parent.parent, qt)
    pending = [worker]
    files = {}
    while pending:
        path = pending.pop()
        if path in files:
            continue
        needs, rpaths = load_commands(path, arch)
        search = [local_path(item, path, worker) for item in rpaths]
        search += [local_path(item, worker, worker) for item in executable_rpaths]
        relocated = {}
        for name in needs:
            if not name.startswith(SYSTEM_PREFIXES):
                target = locate(name, path, worker, search, roots)
                relocated[name] = target
                pending.append(target)
        files[path] = (relocated, rpaths)
    names = [archive_name(path) for path in files if path != worker]
    if len(set(names)) != len(names):
        raise ValueError("worker dependencies have colliding file names")
    return files


def relocate(source, destination, destinations, dependencies, rpaths, arch):
    is_worker = source.name == WORKER
    destination.parent.mkdir(parents=True, exist_ok=True)

    slices = tool("lipo", "-archs", source).split()
    if slices == [arch]:
        shutil.copyfile(source, destination)
    else:
        tool("lipo", source, "-thin", arch, "-output", destination)
    destination.chmod(0o755)
    if subprocess.run(["codesign", "-d", destination], capture_output=True).returncode == 0:
        tool("codesign", "--remove-signature", destination)
    args = []
    if not is_worker:
        args.extend(("-id", "@rpath/" + destination.name))
    for original, dependency in dependencies.items():
        relative = os.path.relpath(destinations[dependency], destination.parent)
        args.extend(("-change", original, "@loader_path/" + relative))
    for path in rpaths:
        args.extend(("-delete_rpath", path))
    if args:
        tool("install_name_tool", *args, destination)
    tool("strip", "-S", destination)
    tool("codesign", "--force", "--sign", "-", destination)
    tool("codesign", "--verify", "--strict", destination)


def validate(path, executable, arch):
    needs, rpaths = load_commands(path, arch)
    if rpaths:
        raise ValueError(f"{path.name} still has build-time search paths: {rpaths}")
    for name in needs:
        if name.startswith(SYSTEM_PREFIXES):
            continue
        dependency = local_path(name, path, executable)
        if not name.startswith("@loader_path/") or not dependency.is_file():
            raise ValueError(f"{path.name} has a nonportable dependency: {name}")


def notices(worker, qt, files, qt_licenses, path):
    repository = Path(__file__).resolve().parent.parent
    deps = worker.parent.parent / "_deps"
    modules = sorted(item.name for item in files if item.is_relative_to(qt))
    with path.open("w", encoding="utf-8") as output:
        def add(file):
            output.write(f"\n--- {file.name} ---\n")
            output.write(file.read_text(encoding="utf-8", errors="replace").rstrip() + "\n")

        output.write((repository / "LICENSES/NativeRuntime.txt").read_text())
        output.write("\nBundled Qt libraries: " + ", ".join(modules) + "\n")
        output.write("\nAudacity and native runtime license texts\n")
        add(repository / "LICENSES/Audacity.txt")
        copyright_files = sorted(qt_licenses.glob("*.txt"))
        if not copyright_files:
            raise ValueError("Qt license texts are required")
        for license_file in copyright_files:
            add(license_file)
        output.write("\nAudacity native dependency notices\n")
        for file in sorted(deps.glob("*/licenses/*")):
            if file.is_file():
                output.write(f"\nComponent: {file.parents[1].name}\n")
                add(file)
        output.write("\nQt third-party notices and source details (SPDX)\n")
        for module in ("qtbase", "qtdeclarative"):
            matches = sorted((qt / "sbom").glob(f"{module}-*.spdx.json"))
            if len(matches) != 1:
                raise ValueError(f"expected one Qt SBOM for {module}")
            add(matches[0])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("worker", type=Path)
    parser.add_argument("qt", type=Path)
    parser.add_argument("archive", type=Path)
    parser.add_argument("notices", type=Path)
    parser.add_argument("--qt-licenses", type=Path, required=True)
    args = parser.parse_args()
    worker, qt = args.worker.resolve(), args.qt.resolve()
    arch = platform.machine()
    files = closure(worker, qt, arch)
    with tempfile.TemporaryDirectory(prefix="audacity-package-") as folder:
        root = Path(folder)
        (root / "lib").mkdir()
        executable = root / WORKER
        destinations = {
            source: executable if source == worker else root / "lib" / archive_name(source)
            for source in files
        }
        resources = []
        for source, (dependencies, rpaths) in files.items():
            dest = destinations[source]
            relocate(source, dest, destinations, dependencies, rpaths, arch)
            if framework(source):
                plist = dest.parent / "Resources" / "Info.plist"
                plist.parent.mkdir()
                shutil.copyfile(source.parent / "Resources" / "Info.plist", plist)
                resources.append(plist)
        for path in destinations.values():
            validate(path, executable, arch)
        clean_env = {key: value for key, value in os.environ.items() if not key.startswith(("DYLD_", "QT_"))}
        output = subprocess.check_output([executable, "--protocol-version"], env=clean_env, text=True)
        if output.strip() != "1":
            raise ValueError("relocated worker has an unexpected protocol")
        with tarfile.open(args.archive, "w:gz", compresslevel=6) as archive:
            for path in sorted([*destinations.values(), *resources]):
                archive.add(path, arcname=path.relative_to(root), recursive=False)
    notices(worker, qt, files, args.qt_licenses, args.notices)
    print(f"Packaged {len(files) - 1} libraries for {arch} ({args.archive.stat().st_size:,} bytes)")


if __name__ == "__main__":
    main()
