from dataclasses import dataclass
from typing import Protocol


class AudacityError(RuntimeError):
    """An operation the caller can diagnose or recover from."""


@dataclass(frozen=True)
class Application:
    pid: int
    version: str | None


class Backend(Protocol):
    def trusted(self, *, prompt: bool = False) -> bool: ...

    def installed_version(self) -> str | None: ...

    def running(self) -> list[Application]: ...

    def root(self, pid: int) -> object: ...

    def attribute(self, node: object, name: str) -> object | None: ...

    def press(self, node: object, *, pid: int) -> None: ...
