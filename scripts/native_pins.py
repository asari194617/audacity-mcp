"""Read the source, runtime and desktop build pins."""
import argparse
import json
from pathlib import Path

LOCK = Path(__file__).with_name("native-dependencies.json")
PINS = json.loads(LOCK.read_text())
AUDACITY = PINS["audacity"]
QT = PINS["qt"]


def qt_source_url(version):
    series = version.rsplit(".", 1)[0]
    return f"https://download.qt.io/archive/qt/{series}/{version}/submodules"


def audacity_desktop_url(version):
    return (f"https://github.com/audacity/audacity/releases/download/Audacity-{version}/"
            f"audacity-macOS-{version}-arm64.dmg")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("field", choices=[
        "audacity-version", "qt-version", "qt-source-url", "qt-checksums", "github-outputs",
    ])
    field = parser.parse_args().field
    if field == "audacity-version":
        print(AUDACITY["version"])
    elif field == "qt-version":
        print(QT["version"])
    elif field == "qt-source-url":
        print(qt_source_url(QT["version"]))
    elif field == "qt-checksums":
        for module, checksum in QT["source_sha256"].items():
            print(module, checksum)
    else:
        print(f'audacity_version={AUDACITY["version"]}')
        print(f'audacity_revision={AUDACITY["revision"]}')
        print(f'qt_version={QT["version"]}')
        print(f'desktop_url={audacity_desktop_url(AUDACITY["version"])}')
        print(f'desktop_sha256={AUDACITY["desktop_sha256"]}')
