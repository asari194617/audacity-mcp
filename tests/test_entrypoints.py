import json
import sys

import pytest
from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client

from audacity_desktop_mcp import cli
from audacity_desktop_mcp.server import create_server


@pytest.mark.anyio
async def test_mcp_tools_are_read_only_by_default(controller):
    server = create_server(controller)
    tools = {tool.name: tool for tool in await server.list_tools()}
    assert set(tools) == {"audacity_status", "audacity_list_menu"}
    assert tools["audacity_status"].annotations.readOnlyHint
    _, status = await server.call_tool("audacity_status", {})
    assert status["installed_version"] == "4.0.2"
    _, menu = await server.call_tool("audacity_list_menu", {"path": ["Edit"]})
    assert menu["items"][1]["title"] == "Clip"


@pytest.mark.anyio
async def test_mcp_write_tool_is_explicit_and_dispatches(controller, backend):
    server = create_server(controller, enable_writes=True)
    tools = {tool.name: tool for tool in await server.list_tools()}
    assert tools["audacity_invoke_menu"].annotations.destructiveHint
    _, response = await server.call_tool(
        "audacity_invoke_menu",
        {"path": ["Edit", "Clip", "Split"], "expected_window": "Demo"},
    )
    assert response["dispatched"] is True
    assert backend.presses == [(backend.command, 42)]


@pytest.mark.anyio
@pytest.mark.parametrize("tool", ["audacity_status", "audacity_list_menu", "audacity_invoke_menu"])
async def test_mcp_translates_backend_failures(controller, backend, monkeypatch, tool):
    from mcp.server.fastmcp.exceptions import ToolError

    from audacity_desktop_mcp.backend import AudacityError

    def unavailable(**_kwargs):
        raise AudacityError("Example AX error")

    monkeypatch.setattr(backend, "trusted", unavailable)
    args = {"path": ["Edit", "Undo"]} if tool == "audacity_invoke_menu" else {}
    with pytest.raises(ToolError, match="Example AX error"):
        await create_server(controller, enable_writes=True).call_tool(tool, args)


@pytest.mark.macos
@pytest.mark.skipif(sys.platform != "darwin", reason="requires macOS")
@pytest.mark.anyio
async def test_real_stdio_server_handshake():
    params = StdioServerParameters(
        command=sys.executable,
        args=["-c", "from audacity_desktop_mcp.cli import main; main(['serve'])"],
    )
    async with stdio_client(params) as (read, write), ClientSession(read, write) as session:
        info = await session.initialize()
        assert info.serverInfo.name == "Audacity Desktop MCP"
        tools = await session.list_tools()
        assert {tool.name for tool in tools.tools} == {"audacity_status", "audacity_list_menu"}
        status = await session.call_tool("audacity_status")
        assert not status.isError
        assert isinstance(status.structuredContent["accessibility_granted"], bool)


def test_cli_status_menu_invoke_and_error(backend, monkeypatch, capsys):
    monkeypatch.setattr(cli, "load_backend", lambda: backend)
    assert cli.main(["status", "--request-access"]) == 0
    assert json.loads(capsys.readouterr().out)["focused_window"] == "Demo"
    assert backend.access_requests == [True]
    assert cli.main(["menu", "Edit"]) == 0
    assert json.loads(capsys.readouterr().out)["items"][0]["title"] == "Undo"
    assert cli.main(["invoke", "--expect-window", "Demo", "Edit", "Clip", "Split"]) == 0
    assert json.loads(capsys.readouterr().out)["dispatched"] is True
    assert cli.main(["invoke", "Edit", "Undo"]) == 1
    assert "disabled" in capsys.readouterr().err


def test_cli_serve_passes_write_flag(backend, monkeypatch):
    monkeypatch.setattr(cli, "load_backend", lambda: backend)
    calls = []

    class Server:
        def run(self, *, transport):
            calls.append(transport)

    def build(controller, *, enable_writes):
        assert controller.backend is backend
        calls.append(enable_writes)
        return Server()

    monkeypatch.setattr(cli, "create_server", build)
    assert cli.main(["serve", "--enable-writes"]) == 0
    assert calls == [True, "stdio"]
