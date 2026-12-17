from dataclasses import dataclass, field

import pytest

from audacity_desktop_mcp.backend import Application
from audacity_desktop_mcp.controller import Controller


@dataclass
class Node:
    role: str
    title: str | None = None
    enabled: bool | None = True
    children: list["Node"] = field(default_factory=list)


class FakeBackend:
    def __init__(self):
        self.command = Node("AXMenuItem", "Split")
        self.edit = Node(
            "AXMenuBarItem",
            "Edit",
            children=[
                Node(
                    "AXMenu",
                    children=[
                        Node("AXMenuItem", "Undo", enabled=False),
                        Node("AXMenuItem"),
                        Node(
                            "AXMenuItem",
                            "Clip",
                            children=[Node("AXMenu", children=[self.command])],
                        ),
                    ],
                )
            ],
        )
        self.bar = Node("AXMenuBar", children=[Node("AXMenuBarItem", "Audacity"), self.edit])
        self.window = Node("AXWindow", "Demo")
        self.apps = [Application(42, "4.0.2")]
        self.granted = True
        self.access_requests = []
        self.presses = []
        self.app = Node("AXApplication")

    def trusted(self, *, prompt=False):
        self.access_requests.append(prompt)
        return self.granted

    def installed_version(self):
        return "4.0.2"

    def running(self):
        return self.apps

    def root(self, pid):
        assert pid == 42
        return self.app

    def attribute(self, node, name):
        return {
            "AXMenuBar": self.bar,
            "AXFocusedWindow": self.window,
            "AXTitle": node.title,
            "AXRole": node.role,
            "AXEnabled": node.enabled,
            "AXChildren": node.children,
        }[name]

    def press(self, node, *, pid):
        self.presses.append((node, pid))


@pytest.fixture
def backend():
    return FakeBackend()


@pytest.fixture
def controller(backend):
    return Controller(backend)


@pytest.fixture
def anyio_backend():
    return "asyncio"
