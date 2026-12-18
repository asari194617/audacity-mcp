"""Verify the Audacity 4.0.2 checkout or its extracted recursive source archive."""

import argparse
import hashlib
from pathlib import Path
import stat
import subprocess
import sys


REVISION = "7472497768314bcd4c641ef6dc91e366d92b2fcc"
SUBMODULES = {
    "muse": "dc29e8c4dde7bb7de379f74f19a71034e889099f",
    "muse_deps": "bf433c8f4f6f9d9897aa78d9fddcb2bbd02e42dc",
}
TREE_SHA256 = "808c30d7f75b1137414e934d0cec9ba9b87259ff6f9c049bdf95de48e8c31aaf"


def tree_digest(root, paths):
    # Stable across tar implementations, ownership and modification times.
    digest = hashlib.sha256()
    for path in sorted(paths):
        mode = path.lstat().st_mode
        if stat.S_ISDIR(mode):
            continue
        if not stat.S_ISREG(mode):
            raise ValueError(f"Unexpected file type in Audacity source: {path}")
        name = path.relative_to(root).as_posix()
        # Audacity's SetupDevEnvironment.cmake copies this file into the
        # source tree on configure. Accept just that copy on repeat builds.
        if name == "uncrustify.cfg":
            original = root / "muse/tools/codestyle/uncrustify_muse.cfg"
            if path.read_bytes() == original.read_bytes():
                continue
        digest.update(name.encode() + b"\0")
        digest.update(b"x" if mode & stat.S_IXUSR else b"-")
        digest.update(hashlib.sha256(path.read_bytes()).digest())
    return digest.hexdigest()


def verify(root, *, packaging=False):
    root = root.resolve(strict=True)
    file_list = None
    if (root / ".git").exists():
        def git(*args):
            return subprocess.check_output(["git", "-C", root, *args], text=True).rstrip()

        top = Path(git("rev-parse", "--show-toplevel")).resolve()
        if top != root or git("rev-parse", "--verify", "HEAD^{commit}") != REVISION:
            raise ValueError(f"Expected Audacity 4.0.2 at {REVISION}.")
        if not packaging:
            return
        status = git("submodule", "status", "--recursive").splitlines()
        expected = [f" {rev} {name}" for name, rev in SUBMODULES.items()]
        if [line.partition(" (")[0] for line in status] != expected:
            raise ValueError("Initialize the pinned Audacity submodules before packaging.")
        file_list = git("ls-files", "--cached", "--recurse-submodules", "-z")
        paths = (root / name for name in file_list.split("\0") if name)
    elif packaging:
        raise ValueError("Packaging requires the pinned Audacity Git checkout.")
    else:
        # Never ask Git to identify an extracted directory via an ancestor.
        paths = root.rglob("*")

    actual = tree_digest(root, paths)
    if actual != TREE_SHA256:
        raise ValueError(f"Audacity source SHA-256 mismatch for {REVISION}: {actual}")
    return file_list


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("--packaging", action="store_true",
                        help="verify a Git checkout and emit the pinned NUL-separated file list")
    args = parser.parse_args()
    try:
        files = verify(args.source, packaging=args.packaging)
        if args.packaging:
            sys.stdout.buffer.write(files.encode())
    except (ValueError, OSError, subprocess.CalledProcessError) as error:
        parser.error(str(error))
