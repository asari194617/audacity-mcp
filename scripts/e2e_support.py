"""Run assertions against the public CLI and MCP stdio entry points."""

from contextlib import contextmanager
import json
import os
import select
import subprocess
import time


def cli_call(cli, *args, stdin=None, environment=None, status=0, error=None):
    command = [cli, *args]
    run = subprocess.run(
        command, input=stdin or "", capture_output=True, text=True,
        timeout=90, env=environment,
    )
    assert run.returncode == status, (command, run.returncode, run.stdout, run.stderr)
    if error is not None:
        assert error in run.stderr and not run.stdout, (command, run.stdout, run.stderr)
        return None
    assert not run.stderr, (command, run.stderr)
    return json.loads(run.stdout)


class MCP:
    def __init__(self, process):
        self.process = process
        self.request_id = 0
        self.pending = b""

    def send(self, message):
        data = json.dumps({"jsonrpc": "2.0", **message}).encode()
        self.process.stdin.write(data + b"\n")
        self.process.stdin.flush()

    def request(self, method, params=None, rpc_error=None):
        self.request_id += 1
        message = {"id": self.request_id, "method": method}
        if params is not None:
            message["params"] = params
        self.send(message)
        deadline = time.monotonic() + 90
        output = self.process.stdout
        while b"\n" not in self.pending:
            ready, _, _ = select.select([output], [], [], max(0, deadline - time.monotonic()))
            assert ready, f"Timed out waiting for MCP {method}"
            data = os.read(output.fileno(), 65536)
            assert data, (f"MCP exited during {method}", self.process.poll())
            self.pending += data
        line, self.pending = self.pending.split(b"\n", 1)
        response = json.loads(line)
        assert response["jsonrpc"] == "2.0" and response["id"] == self.request_id, response
        if rpc_error is not None:
            assert response["error"]["code"] == rpc_error and "result" not in response, response
            return response["error"]
        assert "result" in response and "error" not in response, response
        return response["result"]

    def call(self, name, arguments=None, error=None):
        result = self.request("tools/call", {
            "name": name, "arguments": {} if arguments is None else arguments,
        })
        if error is not None:
            assert result.get("isError") and "structuredContent" not in result, result
            assert any(error in block.get("text", "") for block in result["content"]), result
            return None
        assert not result.get("isError"), (name, result)
        return result["structuredContent"]


@contextmanager
def mcp_session(cli, *, writes=False, environment=None):
    command = [cli, "serve"]
    if writes:
        command.append("--enable-writes")
    with subprocess.Popen(
        command, stdin=subprocess.PIPE, stdout=subprocess.PIPE, env=environment,
    ) as process:
        client = MCP(process)
        try:
            initialized = client.request("initialize", {
                "protocolVersion": "2025-11-25", "capabilities": {},
                "clientInfo": {"name": "audacity-e2e", "version": "1"},
            })
            assert initialized["protocolVersion"] == "2025-11-25", initialized
            assert "tools" in initialized["capabilities"], initialized
            client.send({"method": "notifications/initialized"})
            yield client
        finally:
            process.stdin.close()
            try:
                process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()
                raise
        assert process.returncode == 0, process.returncode
