from dataclasses import dataclass
from threading import RLock

from .backend import AudacityError, Backend

MAX_MENU_DEPTH = 8
# The application and system menus can contain commands outside the editor.
EXCLUDED_TOP_MENUS = {"Apple", "Audacity", "Audacity 4"}


@dataclass(frozen=True)
class Status:
    installed_version: str | None
    running_processes: list[int]
    accessibility_granted: bool
    focused_window: str | None


@dataclass(frozen=True)
class MenuItem:
    title: str
    path: list[str]
    enabled: bool | None
    has_submenu: bool


@dataclass(frozen=True)
class MenuResult:
    path: list[str]
    items: list[MenuItem]
    focused_window: str | None


@dataclass(frozen=True)
class ActionResult:
    path: list[str]
    dispatched: bool
    focused_window_before: str | None


class Controller:
    def __init__(self, backend: Backend):
        self.backend = backend
        self.lock = RLock()

    def status(self, *, request_access: bool = False) -> Status:
        with self.lock:
            trusted = self.backend.trusted(prompt=request_access)
            apps = self.backend.running()
            if len(apps) == 1:
                version = apps[0].version or self.backend.installed_version()
                window = self._window(self.backend.root(apps[0].pid)) if trusted else None
            else:
                version = self.backend.installed_version()
                window = None
            return Status(version, [app.pid for app in apps], trusted, window)

    def menu(self, path: list[str]) -> MenuResult:
        self._validate_path(path)
        with self.lock:
            root, _ = self._target()
            parent = self._menu_target(root, path) if path else self._menu_bar(root)
            items = [
                MenuItem(
                    title=title,
                    path=[*path, title],
                    enabled=self._enabled(node),
                    has_submenu=self._has_submenu(node),
                )
                for title, node in self._named_items(parent, top_level=not path)
            ]
            return MenuResult(path, items, self._window(root))

    def invoke(self, path: list[str], *, expected_window: str | None = None) -> ActionResult:
        self._validate_path(path)
        if len(path) < 2:
            raise AudacityError("Specify a command path, including its top-level menu.")
        with self.lock:
            root, pid = self._target()
            command = self._menu_target(root, path)
            if self._has_submenu(command):
                raise AudacityError("That path points to a submenu. Choose a command inside it.")
            if self._enabled(command) is not True:
                raise AudacityError("The command is disabled or its enabled state is unavailable.")
            window = self._window(root)
            if expected_window is not None and expected_window != window:
                raise AudacityError(
                    "The focused Audacity window changed. Inspect it before retrying."
                )
            self.backend.press(command, pid=pid)
            return ActionResult(path, True, window)

    def _target(self) -> tuple[object, int]:
        apps = self.backend.running()
        if not apps:
            raise AudacityError("Open Audacity 4 in your macOS session first.")
        if len(apps) != 1:
            raise AudacityError("Close extra Audacity 4 instances before issuing commands.")
        if not self.backend.trusted():
            raise AudacityError("Grant Accessibility access to the process hosting this command.")
        pid = apps[0].pid
        return self.backend.root(pid), pid

    def _window(self, root: object) -> str | None:
        focused = self.backend.attribute(root, "AXFocusedWindow")
        return self._text(focused, "AXTitle") if focused is not None else None

    def _menu_bar(self, root: object) -> object:
        node = self.backend.attribute(root, "AXMenuBar")
        if node is None:
            raise AudacityError("Audacity did not expose its menu bar. Bring it to the foreground.")
        return node

    def _menu_target(self, root: object, path: list[str]) -> object:
        parent = self._menu_bar(root)
        for index, title in enumerate(path):
            matches = [
                node
                for name, node in self._named_items(parent, top_level=index == 0)
                if name == title
            ]
            if not matches:
                raise AudacityError(
                    f"Menu path not found at {title!r}. List the current menu first."
                )
            if len(matches) > 1:
                raise AudacityError(f"Menu path is ambiguous at {title!r}. No command was sent.")
            parent = matches[0]
        return parent

    def _named_items(self, parent: object, *, top_level: bool) -> list[tuple[str, object]]:
        items = []
        for child in self._children(parent):
            # AppKit wraps submenu items in an AXMenu element.
            nodes = self._children(child) if self._role(child) == "AXMenu" else [child]
            for node in nodes:
                title = self._text(node, "AXTitle")
                if title and (not top_level or title not in EXCLUDED_TOP_MENUS):
                    items.append((title, node))
        return items

    def _children(self, node: object) -> list[object]:
        children = self.backend.attribute(node, "AXChildren")
        return list(children) if children is not None else []

    def _has_submenu(self, node: object) -> bool:
        if self._role(node) in {"AXMenuBarItem", "AXMenu"}:
            return True
        return any(self._role(child) in {"AXMenuItem", "AXMenu"} for child in self._children(node))

    def _role(self, node: object) -> str | None:
        return self._text(node, "AXRole")

    def _text(self, node: object, key: str) -> str | None:
        value = self.backend.attribute(node, key)
        return str(value) if value is not None else None

    def _enabled(self, node: object) -> bool | None:
        value = self.backend.attribute(node, "AXEnabled")
        return bool(value) if value is not None else None

    @staticmethod
    def _validate_path(path: list[str]) -> None:
        if len(path) > MAX_MENU_DEPTH or any(not part.strip() or len(part) > 240 for part in path):
            raise AudacityError("Use up to eight nonblank menu titles of at most 240 characters.")
