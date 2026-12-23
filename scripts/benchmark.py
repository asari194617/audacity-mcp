"""Compare installed Python and Go MCP executables on the same Mac."""

import argparse
import json
import select
import statistics
import subprocess
import time

from mcp_test_client import mcp_command


def send(process, **message):
    process.stdin.write(json.dumps({"jsonrpc": "2.0", **message}).encode() + b"\n")
    process.stdin.flush()


def request(process, method, params):
    send(process, id=1, method=method, params=params)
    if not select.select([process.stdout], [], [], 10)[0]:
        raise TimeoutError(method)
    response = process.stdout.readline()
    if not response:
        raise RuntimeError(process.stderr.read().decode())
    return json.loads(response)["result"]


def rss(process):
    result = subprocess.check_output(
        ["/bin/ps", "-o", "rss=", "-p", str(process.pid)]
    )
    return int(result) / 1024


def sample(executable):
    start = time.perf_counter_ns()
    with subprocess.Popen(
        mcp_command(executable),
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
    ) as process:
        try:
            request(process, "initialize", {
                "protocolVersion": "2025-11-25",
                "capabilities": {},
                "clientInfo": {"name": "startup-benchmark", "version": "1"},
            })
            startup = (time.perf_counter_ns() - start) / 1_000_000
            send(process, method="notifications/initialized")
            time.sleep(0.1)
            before = rss(process)
            result = request(process, "tools/call", {"name": "audacity_status", "arguments": {}})
            if result.get("isError"):
                raise RuntimeError(result["content"][0]["text"])
            time.sleep(0.1)
            return startup, before, rss(process)
        finally:
            process.terminate()
            process.communicate(timeout=5)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--python-exe", required=True)
    parser.add_argument("--go-exe", required=True)
    parser.add_argument("--runs", type=int, default=15)
    args = parser.parse_args()
    if args.runs < 2:
        parser.error("--runs must be at least 2")

    commands = {"Python": args.python_exe, "Go": args.go_exe}
    for executable in commands.values():
        sample(executable)
    samples = {name: [] for name in commands}
    for index in range(args.runs):
        order = commands.items() if index % 2 == 0 else reversed(list(commands.items()))
        for name, executable in order:
            samples[name].append(sample(executable))

    for name, values in samples.items():
        startup, before, after = map(statistics.median, zip(*values))
        print(f"{name}: {startup:.1f} ms startup, {before:.1f} MiB idle RSS, "
              f"{after:.1f} MiB RSS after audacity_status ({args.runs} runs)")


if __name__ == "__main__":
    main()
