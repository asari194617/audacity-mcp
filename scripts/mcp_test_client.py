"""Minimal JSON-RPC client shared by the macOS integration scripts."""

from contextlib import contextmanager
import json
import os
from pathlib import Path
import select
import subprocess
import time


class MCPClient:
    def __init__(self, process, timeout):
        self.process = process
        self.timeout = timeout
        self.request_id = 0
        self.pending = b""

    def send(self, method, params=None, *, notification=False, error_code=None, on_progress=None):
        message = {"jsonrpc": "2.0", "method": method}
        if params is not None:
            message["params"] = params
        if not notification:
            self.request_id += 1
            message["id"] = self.request_id

        self.process.stdin.write(json.dumps(message).encode() + b"\n")
        self.process.stdin.flush()
        if notification:
            return None

        deadline = time.monotonic() + self.timeout
        while True:
            reply = self.read_response(message, deadline)
            assert reply.get("jsonrpc") == "2.0", (message, reply)
            if reply.get("method") != "notifications/progress":
                break
            assert on_progress is not None, (message, reply)
            on_progress(reply["params"])
        assert reply.get("id") == self.request_id, (message, reply)
        if error_code is not None:
            assert reply.get("error", {}).get("code") == error_code, (message, reply)
            return reply["error"]
        assert "result" in reply and "error" not in reply, (message, reply)
        return reply["result"]

    def read_response(self, message, deadline):
        while b"\n" not in self.pending:
            pipe = self.process.stdout
            ready, _, _ = select.select([pipe], [], [], max(0, deadline - time.monotonic()))
            assert ready and time.monotonic() < deadline, ("Timed out waiting for MCP response", message)
            chunk = os.read(pipe.fileno(), 65536)
            assert chunk, ("MCP server closed stdout", self.process.poll(), message, self.pending)
            self.pending += chunk
        line, _, self.pending = self.pending.partition(b"\n")
        try:
            return json.loads(line)
        except ValueError as error:
            raise AssertionError(("Invalid MCP response", message, line)) from error

    def call(self, name, arguments=None, *, error_code=None, progress_token=None, on_progress=None):
        params = {"name": name, "arguments": arguments or {}}
        if progress_token is not None:
            params["_meta"] = {"progressToken": progress_token}
        return self.send("tools/call", params, error_code=error_code, on_progress=on_progress)


def mcp_command(cli, *flags):
    path = Path(cli)
    if path.name == "audacity-cli":
        return [path.with_name("audacity-mcp"), *flags]
    return [cli, "serve", *flags]


@contextmanager
def mcp_client(cli, environment, *serve_flags, name, timeout=10):
    # Inherit stderr so server diagnostics are visible even if its protocol fails.
    with subprocess.Popen(
        mcp_command(cli, *serve_flags),
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        env=environment,
    ) as process:
        try:
            client = MCPClient(process, timeout)
            result = client.send("initialize", {
                "protocolVersion": "2025-11-25", "capabilities": {},
                "clientInfo": {"name": name, "version": "1"},
            })
            assert result.get("protocolVersion") == "2025-11-25", result
            assert "tools" in result.get("capabilities", {}), result
            client.send("notifications/initialized", notification=True)
            yield client
        finally:
            process.stdin.close()
            try:
                process.wait(timeout=10)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()
                raise
        assert process.returncode == 0, ("MCP server exit status", process.returncode)
