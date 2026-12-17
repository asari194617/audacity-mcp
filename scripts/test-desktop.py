"""Check the CLI and MCP against a fresh Audacity GUI process on macOS."""

import argparse
from pathlib import Path
import plistlib
import shutil
import subprocess
import tempfile
import time

from e2e_support import cli_call, mcp_session


STATUS = "audacity_status"
MENU = "audacity_list_menu"
INVOKE = "audacity_invoke_menu"

# The hosted runner's virtual input can block Audacity's startup in Core Audio.
# Desktop menu tests only need the GUI, so expose no hardware to this process.
NO_AUDIO_DEVICES = """(version 1)
(allow default)
(deny device-microphone)
(deny mach-lookup
    (global-name "com.apple.audio.audiohald")
    (global-name "com.apple.audio.coreaudiod"))
"""


def wait_for(description, probe, ready, process):
    deadline = time.monotonic() + 40
    while True:
        assert process.poll() is None, (description, process.returncode)
        try:
            value = probe()
        except AssertionError as error:
            # AX can fail to answer while Qt is opening a window or rebuilding a menu.
            if "AX error -25204" not in str(error):
                raise
            value = str(error)
        else:
            if ready(value):
                return value
        assert time.monotonic() < deadline, (description, value)
        time.sleep(0.25)


def check_idle(cli, client):
    status = cli_call(cli, "status")
    assert not status["running_processes"], "Close Audacity before running the desktop suite"
    assert client.call(STATUS) == status, "CLI and MCP reported different desktop status"
    assert status["focused_window"] is None, status
    error = "open Audacity 4 in your macOS session first"
    cli_call(cli, "menu", status=1, error=error)
    client.call(MENU, error=error)
    cli_call(cli, "invoke", "Tracks", "New mono track", status=1, error=error)
    client.call(INVOKE, {"path": ["Tracks", "New mono track"]}, error=error)


def history_item(menu, prefix):
    matches = [item for item in menu["items"] if item["title"].split(" ", 1)[0] == prefix]
    assert len(matches) == 1, menu
    return matches[0]


def check_menu_actions(cli, client, process, title):
    def edit_menu():
        return client.call(MENU, {"path": ["Edit"]})

    def undo_enabled(expected):
        return wait_for(
            f"Undo enabled = {expected}", edit_menu,
            lambda menu: history_item(menu, "Undo")["enabled"] is expected, process,
        )

    top = cli_call(cli, "menu")
    assert top == client.call(MENU) and top["focused_window"] == title, top
    assert {"Edit", "Tracks"} <= {item["title"] for item in top["items"]}, top
    tracks = cli_call(cli, "menu", "Tracks")
    assert tracks == client.call(MENU, {"path": ["Tracks"]}), tracks
    creates = [
        item["path"] for item in tracks["items"]
        if item["title"].casefold() == "new mono track" and item["enabled"] and not item["has_submenu"]
    ]
    assert len(creates) == 1, tracks
    create = creates[0]
    edit = undo_enabled(False)
    disabled = history_item(edit, "Undo")["path"]
    submenu = next(item["path"] for item in edit["items"] if item["has_submenu"])
    missing = ["Tracks", "Audacity E2E nonexistent command"]

    cli_call(cli, "menu", *missing, status=1, error="menu path not found")
    client.call(MENU, {"path": missing}, error="menu path not found")
    for path, expected, error in [
        (missing, title, "menu path not found"),
        (submenu, title, "path points to a submenu"),
        (disabled, title, "command is disabled"),
        (create, title + " stale", "focused Audacity window changed"),
    ]:
        cli_call(cli, "invoke", "--expect-window", expected, *path, status=1, error=error)
        client.call(INVOKE, {"path": path, "expected_window": expected}, error=error)
        assert history_item(edit_menu(), "Undo") == history_item(edit, "Undo"), path

    # Verify each dispatch via Audacity's live Undo and Redo history.
    for create_with_mcp in (False, True):
        if create_with_mcp:
            result = client.call(INVOKE, {"path": create, "expected_window": title})
        else:
            result = cli_call(cli, "invoke", "--expect-window", title, *create)
        assert result["dispatched"] and result["path"] == create, result
        assert result["focused_window_before"] == title, result
        edit = undo_enabled(True)
        undo = history_item(edit, "Undo")
        assert "new mono track" in undo["title"].casefold(), undo
        current_title = edit["focused_window"]
        if create_with_mcp:
            result = cli_call(cli, "invoke", "--expect-window", current_title, *undo["path"])
        else:
            result = client.call(INVOKE, {"path": undo["path"], "expected_window": current_title})
        assert result["dispatched"] and result["path"] == undo["path"], result
        assert result["focused_window_before"] == current_title, result
        redo = history_item(undo_enabled(False), "Redo")
        assert redo["enabled"] and "new mono track" in redo["title"].casefold(), redo
        title = client.call(STATUS)["focused_window"]


def check_desktop(cli, app, fixture, allow_access_denied, without_audio_devices, startup_helper):
    contents = app / "Contents"
    with (contents / "Info.plist").open("rb") as stream:
        bundle = plistlib.load(stream)
    assert bundle["CFBundleIdentifier"] == "org.audacityteam.audacity4", bundle["CFBundleIdentifier"]
    executable = str(contents / "MacOS" / bundle["CFBundleExecutable"])
    with mcp_session(cli, writes=True) as client, tempfile.TemporaryDirectory() as workspace:
        check_idle(cli, client)
        copied = Path(workspace) / "audacity-e2e.aup4"
        shutil.copyfile(fixture, copied)
        log_path = Path(workspace) / "audacity.log"
        command = [executable, str(copied)]
        if without_audio_devices:
            command = ["/usr/bin/sandbox-exec", "-p", NO_AUDIO_DEVICES, *command]
        with log_path.open("wb") as log, subprocess.Popen(
            command, cwd=workspace, stdout=log, stderr=subprocess.STDOUT,
        ) as process:
            try:
                status = wait_for("Audacity process", lambda: cli_call(cli, "status"),
                                  lambda status: status["running_processes"] == [process.pid], process)
                assert status["installed_version"] == bundle["CFBundleShortVersionString"], status
                mcp_status = client.call(STATUS)
                assert mcp_status["running_processes"] == [process.pid], mcp_status
                assert mcp_status["accessibility_granted"] == status["accessibility_granted"], mcp_status
                if not status["accessibility_granted"]:
                    error = "grant Accessibility access"
                    cli_call(cli, "menu", status=1, error=error)
                    client.call(MENU, error=error)
                    cli_call(cli, "invoke", "Tracks", "New mono track", status=1, error=error)
                    client.call(INVOKE, {"path": ["Tracks", "New mono track"]}, error=error)
                    message = "Desktop E2E: Accessibility unavailable. Denial passed; GUI actions were skipped."
                    print(message, flush=True)
                    assert allow_access_denied, message
                    return
                skipped_validation = False

                def opening_status():
                    nonlocal skipped_validation
                    current = client.call(STATUS)
                    if (startup_helper is not None and not skipped_validation
                            and current["running_processes"] == [process.pid]
                            and current["focused_window"] == "Audio plugin validation"):
                        result = subprocess.run([str(startup_helper), str(process.pid)], timeout=10)
                        skipped_validation = result.returncode == 0
                    return current

                status = wait_for("focused fixture window", opening_status,
                                  lambda status: copied.stem in (status["focused_window"] or ""), process)
                check_menu_actions(cli, client, process, status["focused_window"])
            except Exception:
                print(log_path.read_text(errors="replace")[-8000:], flush=True)
                if process.poll() is None:
                    report = Path(workspace) / "audacity.sample"
                    try:
                        subprocess.run(["/usr/bin/sample", str(process.pid), "2", "-file", str(report)],
                                       timeout=8, check=True, capture_output=True)
                        print(report.read_text(errors="replace").split("Binary Images:")[0][:10000], flush=True)
                    except (subprocess.SubprocessError, OSError) as error:
                        print(f"Could not sample Audacity: {error}", flush=True)
                raise
            finally:
                if process.poll() is None:
                    process.terminate()
                    try:
                        process.wait(timeout=10)
                    except subprocess.TimeoutExpired:
                        process.kill()
                        process.wait()
    print("Desktop E2E: CLI and MCP passed menu guards, track creation, Undo, and Redo state checks.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cli", required=True, type=Path)
    parser.add_argument("--app", required=True, type=Path)
    parser.add_argument("--project", required=True, type=Path)
    parser.add_argument("--allow-access-denied", action="store_true")
    parser.add_argument("--without-audio-devices", action="store_true")
    parser.add_argument("--skip-plugin-validation-with", type=Path)
    args = parser.parse_args()
    check_desktop(
        str(args.cli.resolve()), args.app.resolve(), args.project.resolve(), args.allow_access_denied,
        args.without_audio_devices, args.skip_plugin_validation_with,
    )


if __name__ == "__main__":
    main()
