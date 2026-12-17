import sys
from importlib import import_module
from types import ModuleType

from .backend import Application, AudacityError

BUNDLE_ID = "org.audacityteam.audacity4"


def load_backend() -> "MacOSBackend":
    if sys.platform != "darwin":
        raise AudacityError("Audacity desktop automation requires macOS.")
    try:
        ax = import_module("ApplicationServices")
        appkit = import_module("AppKit")
    except ImportError as error:
        raise AudacityError("The macOS bindings are missing. Reinstall the package.") from error
    return MacOSBackend(ax, appkit)


class MacOSBackend:
    def __init__(self, ax: ModuleType, appkit: ModuleType):
        self.ax = ax
        self.appkit = appkit
        self.optional_attribute_errors = {
            ax.kAXErrorAttributeUnsupported,
            ax.kAXErrorNoValue,
        }

    def trusted(self, *, prompt: bool = False) -> bool:
        if prompt:
            return bool(
                self.ax.AXIsProcessTrustedWithOptions({self.ax.kAXTrustedCheckOptionPrompt: True})
            )
        return bool(self.ax.AXIsProcessTrusted())

    def installed_version(self) -> str | None:
        workspace = self.appkit.NSWorkspace.sharedWorkspace()
        return self._version(workspace.URLForApplicationWithBundleIdentifier_(BUNDLE_ID))

    def running(self) -> list[Application]:
        apps = self.appkit.NSRunningApplication.runningApplicationsWithBundleIdentifier_(BUNDLE_ID)
        return [
            Application(pid=app.processIdentifier(), version=self._version(app.bundleURL()))
            for app in apps
            if not app.isTerminated()
        ]

    def root(self, pid: int) -> object:
        element = self.ax.AXUIElementCreateApplication(pid)
        self._check(self.ax.AXUIElementSetMessagingTimeout(element, 2.0), "set timeout")
        return element

    def attribute(self, node: object, name: str) -> object | None:
        error, value = self.ax.AXUIElementCopyAttributeValue(node, name, None)
        if error in self.optional_attribute_errors:
            return None
        self._check(error, f"read {name}")
        return value

    def press(self, node: object, *, pid: int) -> None:
        error, node_pid = self.ax.AXUIElementGetPid(node, None)
        self._check(error, "identify the menu item owner")
        if node_pid != pid:
            raise AudacityError("The menu item is outside the selected Audacity process.")
        self._check(
            self.ax.AXUIElementPerformAction(node, self.ax.kAXPressAction), "press menu item"
        )

    def _version(self, url: object | None) -> str | None:
        if url is None:
            return None
        bundle = self.appkit.NSBundle.bundleWithURL_(url)
        value = bundle.objectForInfoDictionaryKey_("CFBundleShortVersionString") if bundle else None
        return str(value) if value else None

    def _check(self, error: int, operation: str) -> None:
        if error != self.ax.kAXErrorSuccess:
            raise AudacityError(f"macOS Accessibility could not {operation} (AX error {error}).")
