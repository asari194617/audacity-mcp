import pytest

from audacity_desktop_mcp.backend import Application, AudacityError

SPLIT = ["Edit", "Clip", "Split"]


def test_status_reports_install_running_window_and_access(controller, backend):
    status = controller.status(request_access=True)
    assert status.installed_version == "4.0.2"
    assert status.running_processes == [42]
    assert status.accessibility_granted is True
    assert status.focused_window == "Demo"
    assert backend.access_requests == [True]


def test_status_returns_install_without_running_or_access(controller, backend):
    backend.granted = False
    backend.apps = []
    status = controller.status()
    assert status.installed_version == "4.0.2"
    assert status.running_processes == []
    assert status.accessibility_granted is False
    assert status.focused_window is None


def test_status_without_version_or_window(controller, backend):
    backend.apps = [Application(42, None)]
    backend.window = None
    assert controller.status().installed_version == "4.0.2"
    assert controller.status().focused_window is None


def test_lists_named_items_through_native_menu_wrappers(controller):
    entries = controller.menu([]).items
    assert [(item.title, item.has_submenu) for item in entries] == [("Edit", True)]
    entries = controller.menu(["Edit"]).items
    assert [(item.title, item.enabled, item.has_submenu) for item in entries] == [
        ("Undo", False, False),
        ("Clip", True, True),
    ]
    assert controller.menu(["Edit", "Clip"]).items[0].path == SPLIT


def test_invoke_dispatches_only_the_exact_command(controller, backend):
    result = controller.invoke(SPLIT, expected_window="Demo")
    assert result.dispatched
    assert result.focused_window_before == "Demo"
    assert backend.presses == [(backend.command, 42)]


@pytest.mark.parametrize(
    ("path", "error"),
    [
        ([], "command path"),
        (["Edit"], "command path"),
        (["Edit", "Unknown"], "not found"),
        (["Edit", "Undo"], "disabled"),
        (["Edit", "Clip"], "submenu"),
        (["Audacity", "Services"], "not found"),
        (["Edit", " "], "nonblank"),
        (["Edit"] * 9, "eight"),
        (["Edit", "A" * 241], "240"),
    ],
)
def test_invalid_or_unavailable_menu_actions_do_not_dispatch(controller, backend, path, error):
    with pytest.raises(AudacityError, match=error):
        controller.invoke(path)
    assert not backend.presses


def test_invoke_refuses_an_unknown_enabled_state(controller, backend):
    backend.command.enabled = None
    with pytest.raises(AudacityError, match="enabled state"):
        controller.invoke(SPLIT)
    assert not backend.presses


def test_invoke_refuses_ambiguous_titles(controller, backend):
    backend.edit.children[0].children *= 2
    with pytest.raises(AudacityError, match="ambiguous"):
        controller.invoke(SPLIT)
    assert not backend.presses


def test_focused_window_guard_checks_the_current_window(controller, backend):
    backend.window.title = "Different project"
    with pytest.raises(AudacityError, match="focused Audacity window changed"):
        controller.invoke(SPLIT, expected_window="Demo")
    assert not backend.presses


@pytest.mark.parametrize(
    ("apps", "trusted", "error"),
    [
        ([], True, "Open Audacity 4"),
        ([Application(42, "4.0.2"), Application(43, "4.0.2")], True, "Close extra"),
        ([Application(42, "4.0.2")], False, "Grant Accessibility"),
    ],
)
def test_requires_one_running_app_and_access(controller, backend, apps, trusted, error):
    backend.apps = apps
    backend.granted = trusted
    with pytest.raises(AudacityError, match=error):
        controller.menu([])


def test_missing_menu_bar_is_reported(controller, backend):
    backend.bar = None
    with pytest.raises(AudacityError, match="menu bar"):
        controller.menu([])
