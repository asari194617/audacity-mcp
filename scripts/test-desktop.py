"""Check the CLI and MCP against a fresh Audacity GUI process on macOS."""

import argparse
import os
from pathlib import Path
import plistlib
import shutil
import subprocess
import tempfile
import time

from e2e_support import cli_call
from mcp_test_client import mcp_client


STATUS = "audacity_status"
MENU = "audacity_list_menu"
INVOKE = "audacity_invoke_menu"

# Keep the hosted app away from virtual audio hardware and the first-run Audio Unit prompt.
# The stock app still opens the project window and exposes its native menus.
CI_AUDIO_PROFILE = """(version 1)
(allow default)
(deny device-microphone)
(deny mach-lookup
    (global-name "com.apple.audio.audiohald")
    (global-name "com.apple.audio.coreaudiod")
    (global-name "com.apple.audio.AudioComponentPrefs")
    (global-name "com.apple.audio.AudioComponentRegistrar"))
"""


def wait_for(description, probe, ready, process):
    deadline = time.monotonic() + 40
    while True:
        assert process.poll() is None, (description, process.returncode)
        try:
            value = probe()
        except AssertionError as error:
            # Qt can invalidate the splash window between reading AXFocusedWindow and AXTitle.
            transient = (
                "could not read the focused Audacity window",
                "the focused Audacity window changed while listing the menu",
                "the Audacity observation is stale",
            )
            if not any(code in str(error) for code in transient):
                raise
            value = str(error)
        else:
            if ready(value):
                return value
        assert time.monotonic() < deadline, (description, value)
        time.sleep(0.25)


def mcp_content(client, name, args=None, *, error=None):
    result = client.call(name, args)
    assert result.get("isError", False) == (error is not None), (name, result)
    if error is not None:
        assert any(error in block.get("text", "") for block in result["content"]), (name, result)
        return result.get("structuredContent")
    return result["structuredContent"]


def assert_rejected(result, error):
    assert result["outcome"] == "rejected" and not result["dispatched"], result
    assert error in result["message"], result


def check_unavailable(cli, client, error):
    path = ["Tracks", "New mono track"]
    cli_call(cli, "menu", status=1, error=error, json_output=False)
    mcp_content(client, MENU, error=error)
    assert_rejected(cli_call(cli, "invoke", *path, status=1, error=error), error)
    assert_rejected(mcp_content(client, INVOKE, {"path": path}, error=error), error)


def check_idle(cli, client):
    status = cli_call(cli, "status")
    assert not status["running_processes"], "Close Audacity before running the desktop suite"
    assert mcp_content(client, STATUS) == status, "CLI and MCP reported different desktop status"
    assert status["focused_window"] is None, status
    check_unavailable(cli, client, "open Audacity 4 in your macOS session first")


def history_item(menu, prefix):
    matches = [item for item in menu["items"] if item["title"].split(" ", 1)[0] == prefix]
    assert len(matches) == 1, menu
    return matches[0]


def track_creation_in_history(menu, command):
    item = history_item(menu, command)
    return item["enabled"] and "new mono track" in item["title"].casefold()


def check_menu_actions(cli, client, process, title):
    def list_menu(*path):
        cli_menu = cli_call(cli, "menu", *path)
        menu = mcp_content(client, MENU, {"path": list(path)})
        for key in ("path", "items", "focused_window"):
            assert cli_menu[key] == menu[key], (key, cli_menu, menu)
        assert menu["desktop"]["observation_id"] and menu["desktop"]["frontmost"], menu
        return menu

    def edit_menu():
        return mcp_content(client, MENU, {"path": ["Edit"]})

    top = list_menu()
    assert top["focused_window"] == title, top
    assert {"Edit", "Tracks"} <= {item["title"] for item in top["items"]}, top
    tracks = list_menu("Tracks")
    creates = [
        item["path"] for item in tracks["items"]
        if item["title"].casefold() == "new mono track" and item["enabled"] and not item["has_submenu"]
    ]
    assert len(creates) == 1, tracks
    create = creates[0]
    edit = wait_for(
        "Undo disabled before editing", edit_menu,
        lambda menu: not history_item(menu, "Undo")["enabled"], process,
    )
    disabled = history_item(edit, "Undo")["path"]
    submenu = next(item["path"] for item in edit["items"] if item["has_submenu"])
    missing = ["Tracks", "Audacity E2E nonexistent command"]

    cli_call(cli, "menu", *missing, status=1, error="menu path not found", json_output=False)
    mcp_content(client, MENU, {"path": missing}, error="menu path not found")
    for path, expected, error in [
        (missing, title, "menu path not found"),
        (submenu, title, "path points to a submenu"),
        (disabled, title, "command is disabled"),
        (create, title + " stale", "focused Audacity window changed"),
    ]:
        assert_rejected(cli_call(cli, "invoke", "--expect-window", expected, *path, status=1, error=error), error)
        result = mcp_content(client, INVOKE, {"path": path, "expected_window": expected}, error=error)
        assert_rejected(result, error)
        assert history_item(edit_menu(), "Undo") == history_item(edit, "Undo"), path

    # Verify each dispatch via Audacity's live Undo and Redo history.
    for create_with_mcp in (False, True):
        if create_with_mcp:
            tracks = list_menu("Tracks")
            request = {"path": create, "observation_id": tracks["desktop"]["observation_id"]}
            result = mcp_content(client, INVOKE, request)
            replay = mcp_content(client, INVOKE, request, error="observation is stale")
            assert_rejected(replay, "observation is stale")
            assert replay["requires_observation"], replay
        else:
            result = cli_call(cli, "invoke", "--expect-window", title, *create)
        assert result["outcome"] == "dispatched" and result["dispatched"] and result["path"] == create, result
        assert result["focused_window_before"] == title, result
        # macOS can expose the enabled state before the updated menu title.
        edit = wait_for(
            "Undo reflects track creation", edit_menu,
            lambda menu: track_creation_in_history(menu, "Undo"), process,
        )
        undo = history_item(edit, "Undo")
        current_title = edit["focused_window"]
        if create_with_mcp:
            result = cli_call(cli, "invoke", "--expect-window", current_title, *undo["path"])
        else:
            result = mcp_content(client, INVOKE, {"path": undo["path"], "observation_id": edit["desktop"]["observation_id"]})
        assert result["outcome"] == "dispatched" and result["dispatched"] and result["path"] == undo["path"], result
        assert result["focused_window_before"] == current_title, result
        wait_for(
            "Undo disabled and Redo reflects track creation", edit_menu,
            lambda menu: not history_item(menu, "Undo")["enabled"]
            and track_creation_in_history(menu, "Redo"), process,
        )
        title = mcp_content(client, STATUS)["focused_window"]


def check_desktop(cli, app, fixture, allow_access_denied, without_system_audio):
    contents = app / "Contents"
    with (contents / "Info.plist").open("rb") as stream:
        bundle = plistlib.load(stream)
    assert bundle["CFBundleIdentifier"] == "org.audacityteam.audacity4", bundle["CFBundleIdentifier"]
    executable = str(contents / "MacOS" / bundle["CFBundleExecutable"])
    environment = dict(os.environ, AUDACITY_MCP_REDUCED_DETAIL="0")
    with mcp_client(cli, environment, "--enable-desktop-writes", name="desktop-e2e") as client, \
            tempfile.TemporaryDirectory() as workspace:
        check_idle(cli, client)
        copied = Path(workspace) / "audacity-e2e.aup4"
        shutil.copyfile(fixture, copied)
        log_path = Path(workspace) / "audacity.log"
        command = [executable, str(copied)]
        if without_system_audio:
            command = ["/usr/bin/sandbox-exec", "-p", CI_AUDIO_PROFILE, *command]
        with log_path.open("wb") as log, subprocess.Popen(
            command, cwd=workspace, stdout=log, stderr=subprocess.STDOUT,
        ) as process:
            try:
                status = wait_for("Audacity process", lambda: cli_call(cli, "status"),
                                  lambda status: status["running_processes"] == [process.pid], process)
                assert status["installed_version"] == bundle["CFBundleShortVersionString"], status
                mcp_status = wait_for("MCP discovery of Audacity", lambda: mcp_content(client, STATUS),
                                      lambda status: status["running_processes"] == [process.pid], process)
                assert mcp_status["accessibility_granted"] == status["accessibility_granted"], mcp_status
                if not status["accessibility_granted"]:
                    check_unavailable(cli, client, "grant Accessibility access")
                    message = "Desktop E2E: Accessibility unavailable. Denial passed; GUI actions were skipped."
                    print(message, flush=True)
                    assert allow_access_denied, message
                    return
                status = wait_for("focused fixture window", lambda: mcp_content(client, STATUS),
                                  lambda status: copied.stem in (status["focused_window"] or "")
                                  and (status.get("desktop") or {}).get("observation_id"), process)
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
    parser.add_argument("--without-system-audio", action="store_true")
    args = parser.parse_args()
    check_desktop(
        str(args.cli.resolve()), args.app.resolve(), args.project.resolve(), args.allow_access_denied,
        args.without_system_audio,
    )


if __name__ == "__main__":
    main()
