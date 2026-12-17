"""Check the CLI and MCP against a fresh Audacity GUI process on macOS."""

import argparse
import os
from pathlib import Path
import plistlib
import shutil
import signal
import subprocess
import tempfile
import time

from e2e_support import cli_call, mcp_session


STATUS = "audacity_status"
MENU = "audacity_list_menu"
INVOKE = "audacity_invoke_menu"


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


def find_audacity(executable, project):
    # Match the unique project argument to identify the instance this suite launched.
    processes = subprocess.check_output(
        ["/bin/ps", "-axww", "-o", "pid=,command="], text=True, timeout=5,
    )
    for line in processes.splitlines():
        pid, command = line.strip().split(maxsplit=1)
        if command.startswith(f"{executable} ") and command.endswith(f" {project}"):
            return int(pid)
    return None


def report_startup(launcher, executable, project, folder):
    for name in ("audacity.stdout", "audacity.stderr"):
        print((folder / name).read_text(errors="replace")[-6000:], flush=True)
    pid = find_audacity(executable, project)
    if pid is None or launcher.poll() is not None:
        return
    report = folder / "audacity.sample"
    try:
        subprocess.run(["/usr/bin/sample", str(pid), "2", "-file", str(report)],
                       timeout=8, check=True, capture_output=True)
        print(report.read_text(errors="replace")[:14000], flush=True)
    except (subprocess.SubprocessError, OSError) as error:
        print(f"Could not sample Audacity: {error}", flush=True)


def stop_audacity(launcher, executable, project):
    for sig in (signal.SIGTERM, signal.SIGKILL):
        pid = find_audacity(executable, project)
        if pid is not None:
            try:
                os.kill(pid, sig)
            except ProcessLookupError:
                pass
        try:
            launcher.wait(timeout=5)
            return
        except subprocess.TimeoutExpired:
            pass
    launcher.kill()
    launcher.wait()


def check_desktop(cli, app, fixture, allow_access_denied, microphone_helper):
    contents = app / "Contents"
    with (contents / "Info.plist").open("rb") as stream:
        bundle = plistlib.load(stream)
    assert bundle["CFBundleIdentifier"] == "org.audacityteam.audacity4", bundle["CFBundleIdentifier"]
    executable = contents / "MacOS" / bundle["CFBundleExecutable"]
    with mcp_session(cli, writes=True) as client, tempfile.TemporaryDirectory() as workspace:
        check_idle(cli, client)
        folder = Path(workspace).resolve()
        copied = folder / "audacity-e2e.aup4"
        shutil.copyfile(fixture, copied)
        stdout, stderr = folder / "audacity.stdout", folder / "audacity.stderr"
        stdout.touch()
        stderr.touch()
        command = [
            "/usr/bin/open", "-n", "-F", "-W", "-a", str(app),
            "--stdout", str(stdout), "--stderr", str(stderr), "--args", str(copied),
        ]
        with subprocess.Popen(command, cwd=folder) as launcher:
            helper = None
            try:
                if microphone_helper is not None:
                    helper = subprocess.Popen([str(microphone_helper.resolve())])
                pid = wait_for("Launched Audacity PID", lambda: find_audacity(executable, copied), bool, launcher)
                status = wait_for("Audacity process", lambda: cli_call(cli, "status"),
                                  lambda status: status["running_processes"] == [pid], launcher)
                assert status["installed_version"] == bundle["CFBundleShortVersionString"], status
                mcp_status = client.call(STATUS)
                assert mcp_status["running_processes"] == [pid], mcp_status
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
                status = wait_for("focused fixture window", lambda: client.call(STATUS),
                                  lambda status: copied.stem in (status["focused_window"] or ""), launcher)
                check_menu_actions(cli, client, launcher, status["focused_window"])
            except Exception:
                report_startup(launcher, executable, copied, folder)
                raise
            finally:
                if helper is not None:
                    if helper.poll() is None:
                        helper.terminate()
                    helper.wait(timeout=5)
                stop_audacity(launcher, executable, copied)
    print("Desktop E2E: CLI and MCP passed menu guards, track creation, Undo, and Redo state checks.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cli", required=True, type=Path)
    parser.add_argument("--app", required=True, type=Path)
    parser.add_argument("--project", required=True, type=Path)
    parser.add_argument("--allow-access-denied", action="store_true")
    parser.add_argument("--microphone-dialog-helper", type=Path)
    args = parser.parse_args()
    check_desktop(
        str(args.cli.resolve()), args.app.resolve(), args.project.resolve(), args.allow_access_denied,
        args.microphone_dialog_helper,
    )


if __name__ == "__main__":
    main()
