import sys
from unittest.mock import Mock

import pytest

from audacity_desktop_mcp import macos
from audacity_desktop_mcp.backend import AudacityError


@pytest.fixture
def bindings():
    ax = Mock(
        kAXErrorAttributeUnsupported=-1,
        kAXErrorNoValue=-2,
        kAXErrorSuccess=0,
        kAXTrustedCheckOptionPrompt="prompt",
        kAXPressAction="AXPress",
    )
    appkit = Mock()
    return ax, appkit, macos.MacOSBackend(ax, appkit)


def test_access_check_only_prompts_when_requested(bindings):
    ax, _, backend = bindings
    ax.AXIsProcessTrusted.return_value = False
    ax.AXIsProcessTrustedWithOptions.return_value = True
    assert backend.trusted() is False
    ax.AXIsProcessTrustedWithOptions.assert_not_called()
    assert backend.trusted(prompt=True) is True
    ax.AXIsProcessTrustedWithOptions.assert_called_once_with({"prompt": True})


def test_process_and_install_lookup_are_scoped_to_audacity_4(bindings):
    _, appkit, backend = bindings
    apps = appkit.NSRunningApplication.runningApplicationsWithBundleIdentifier_
    live = Mock()
    live.isTerminated.return_value = False
    live.processIdentifier.return_value = 42
    live.bundleURL.return_value = "running"
    gone = Mock()
    gone.isTerminated.return_value = True
    apps.return_value = [live, gone]
    bundle = appkit.NSBundle.bundleWithURL_
    bundle.return_value.objectForInfoDictionaryKey_.return_value = "4.0.2"
    instance = backend.running()[0]
    assert (instance.pid, instance.version) == (42, "4.0.2")
    apps.assert_called_once_with("org.audacityteam.audacity4")
    workspace = appkit.NSWorkspace.sharedWorkspace.return_value
    workspace.URLForApplicationWithBundleIdentifier_.return_value = None
    assert backend.installed_version() is None
    workspace.URLForApplicationWithBundleIdentifier_.return_value = "installed"
    assert backend.installed_version() == "4.0.2"
    bundle.assert_called_with("installed")
    bundle.return_value = None
    assert backend.installed_version() is None


def test_root_timeout_and_attribute_error_handling(bindings):
    ax, _, backend = bindings
    ax.AXUIElementCreateApplication.return_value = "root"
    ax.AXUIElementSetMessagingTimeout.return_value = 0
    assert backend.root(42) == "root"
    ax.AXUIElementSetMessagingTimeout.assert_called_once_with("root", 2.0)
    get_attribute = ax.AXUIElementCopyAttributeValue
    get_attribute.return_value = (0, "Edit")
    assert backend.attribute("root", "AXTitle") == "Edit"
    get_attribute.return_value = (-2, None)
    assert backend.attribute("root", "AXTitle") is None
    get_attribute.return_value = (-99, None)
    with pytest.raises(AudacityError, match="read AXTitle"):
        backend.attribute("root", "AXTitle")


def test_press_never_dispatches_to_another_process(bindings):
    ax, _, backend = bindings
    ax.AXUIElementGetPid.return_value = (0, 43)
    with pytest.raises(AudacityError, match="outside"):
        backend.press("command", pid=42)
    ax.AXUIElementPerformAction.assert_not_called()
    ax.AXUIElementGetPid.return_value = (0, 42)
    ax.AXUIElementPerformAction.return_value = 0
    backend.press("command", pid=42)
    ax.AXUIElementPerformAction.assert_called_once_with("command", "AXPress")
    ax.AXUIElementPerformAction.return_value = -42
    with pytest.raises(AudacityError, match="press menu item"):
        backend.press("command", pid=42)


def test_load_backend_raises_clear_errors(monkeypatch):
    monkeypatch.setattr(macos.sys, "platform", "linux")
    with pytest.raises(AudacityError, match="requires macOS"):
        macos.load_backend()
    monkeypatch.setattr(macos.sys, "platform", "darwin")

    def missing(_module):
        raise ImportError

    monkeypatch.setattr(macos, "import_module", missing)
    with pytest.raises(AudacityError, match="bindings are missing"):
        macos.load_backend()


@pytest.mark.macos
@pytest.mark.skipif(sys.platform != "darwin", reason="requires macOS")
def test_native_bindings_smoke():
    backend = macos.load_backend()
    assert isinstance(backend.trusted(), bool)
    assert isinstance(backend.running(), list)
    assert isinstance(backend.installed_version(), (str, type(None)))
