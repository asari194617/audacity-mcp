"""Exercise the built executable's CLI, WAV jobs, and MCP protocol over stdio."""

import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import math
from pathlib import Path
import struct
import tempfile
import wave

from e2e_support import cli_call, mcp_session


READ_TOOLS = {
    "audacity_status", "audacity_list_menu", "audacity_list_effects", "audacity_inspect_projects",
}
WRITE_TOOLS = {"audacity_invoke_menu", "audacity_process_batch", "audacity_process_projects"}
BATCH_TOOL = "audacity_process_batch"


def check_cli_errors(cli):
    cases = [
        ([], None, 2, "Usage:"),
        (["unknown"], None, 2, "unknown command"),
        (["serve", "--unknown"], None, 2, "flag provided but not defined"),
        (["invoke", "--expect-window"], None, 2, "requires one title"),
        (["batch", "-"], "{", 1, "invalid manifest"),
        (["batch", "-"], '{"jobs":[],"typo":1}', 1, "unknown field"),
        (["batch", "-"], "{} {}", 1, "one JSON object"),
        (["batch", "-"], " " * ((1 << 20) + 1), 1, "exceeds 1 MiB"),
        (["batch", "-"], '{"jobs":[]}', 1, "provide 1–256 jobs"),
    ]
    for command, stdin, status, error in cases:
        cli_call(cli, *command, stdin=stdin, status=status, error=error)


def check_mcp_protocol(cli):
    effects = cli_call(cli, "effects")
    assert {effect["type"] for effect in effects} >= {"low_pass", "high_pass", "invert"}, effects
    with mcp_session(cli) as client:
        assert {tool["name"] for tool in client.request("tools/list")["tools"]} == READ_TOOLS
        assert client.call("audacity_list_effects")["effects"] == effects
        for tool in WRITE_TOOLS | {"unknown_tool"}:
            error = client.request("tools/call", {"name": tool, "arguments": {}}, rpc_error=-32602)
            assert tool in error["message"], error
        client.request("unknown/method", rpc_error=-32601)
        assert client.request("ping") == {}
    with mcp_session(cli, writes=True) as client:
        assert {tool["name"] for tool in client.request("tools/list")["tools"]} == READ_TOOLS | WRITE_TOOLS
        client.call(BATCH_TOOL, {"jobs": "invalid"}, error="validating")
        client.call(BATCH_TOOL, {"jobs": []}, error="provide 1–256 jobs")
        client.call("audacity_invoke_menu", {"path": ["Edit"]}, error="specify a command path")
        assert client.request("ping") == {}


def tone(path):
    with wave.open(str(path), "wb") as output:
        output.setparams((1, 2, 8000, 0, "NONE", "not compressed"))
        output.writeframes(b"".join(
            struct.pack("<h", int(16000 * math.sin(2 * math.pi * 1000 * frame / 8000)))
            for frame in range(800)
        ))


def check_wav_batch(cli, folder):
    source, corrupt, existing = (folder / name for name in ("tone.wav", "corrupt.wav", "existing.wav"))
    tone(source)
    original = source.read_bytes()
    corrupt.write_bytes(b"invalid WAVE data")
    sentinel = b"existing output"
    existing.write_bytes(sentinel)
    valid = {
        "input": str(source), "start_seconds": 0.025, "end_seconds": 0.075,
        "effects": [{"type": "low_pass", "cutoff_hz": 240}, {"type": "invert"}],
    }
    broken = [
        ({"input": str(folder / "missing.wav")}, "missing.wav"),
        ({"input": str(corrupt)}, "RIFF/WAVE"),
        ({"start_seconds": 0.09, "end_seconds": 0.01}, "trim start must precede end"),
        ({"effects": [{"type": "unknown"}]}, "unknown effect"),
        ({"output": str(existing)}, "output already exists"),
    ]
    with mcp_session(cli, writes=True) as client:
        rendered = []
        for entry_point in ("cli", "mcp"):
            output = folder / f"{entry_point}.wav"
            job = dict(valid, output=str(output))
            jobs = [
                dict(job, output=str(folder / f"{entry_point}-failed-{index}.wav")) | fields
                for index, (fields, _) in enumerate(broken)
            ]
            jobs.insert(1, job)
            manifest = {"workers": 3, "jobs": jobs}
            if entry_point == "cli":
                path = folder / "wav.json"
                path.write_text(json.dumps(manifest))
                result = cli_call(cli, "batch", str(path), status=1)
            else:
                result = client.call(BATCH_TOOL, manifest)
            results = result["jobs"]
            assert [r["output"] for r in results] == [j["output"] for j in jobs], result
            success = results.pop(1)
            assert "error" not in success and success["frames"] == 400, success
            assert success["channels"] == 1 and success["sample_rate"] == 8000, success
            for failed, (_, error) in zip(results, broken):
                assert error in failed["error"], failed
                if failed["output"] != str(existing):
                    assert not Path(failed["output"]).exists(), failed
            rendered.append(output.read_bytes())
            repeated = {"jobs": [job]}
            if entry_point == "cli":
                retry = cli_call(cli, "batch", "-", stdin=json.dumps(repeated), status=1)
            else:
                retry = client.call(BATCH_TOOL, repeated)
            assert "output already exists" in retry["jobs"][0]["error"], retry
            assert output.read_bytes() == rendered[-1]

        assert rendered[0] == rendered[1], "CLI and MCP rendered different WAV data"
        samples = struct.unpack("<400f", rendered[0][-1600:])
        assert 0.001 < max(map(abs, samples[100:])) < 0.1, "low-pass did not attenuate the tone"
        clean = folder / "cli-success.wav"
        result = cli_call(cli, "batch", "-", stdin=json.dumps({"jobs": [dict(valid, output=str(clean))]}))
        assert "error" not in result["jobs"][0] and clean.read_bytes() == rendered[0], result
        duplicate = {"jobs": [job, job]}
        cli_call(cli, "batch", "-", stdin=json.dumps(duplicate), status=1, error="duplicate output")
        client.call(BATCH_TOOL, duplicate, error="duplicate output")
        client.call(BATCH_TOOL, {"jobs": [job], "workers": 17}, error="workers must be between")

        collision = {"jobs": [dict(valid, output=str(folder / "collision.wav"))]}
        with ThreadPoolExecutor(max_workers=2) as pool:
            def run_collision():
                with mcp_session(cli, writes=True) as session:
                    return session.call(BATCH_TOOL, collision)["jobs"][0]

            contenders = [pool.submit(run_collision) for _ in range(2)]
            results = [contender.result() for contender in contenders]
        assert sum("error" in result for result in results) == 1, results
        assert any("exists" in result.get("error", "") for result in results), results
        assert (folder / "collision.wav").read_bytes() == rendered[0]
    assert existing.read_bytes() == sentinel and source.read_bytes() == original


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cli", required=True, type=Path)
    cli = str(parser.parse_args().cli.resolve())
    check_cli_errors(cli)
    check_mcp_protocol(cli)
    with tempfile.TemporaryDirectory(prefix="audacity-cli-mcp-") as directory:
        check_wav_batch(cli, Path(directory))
    print("CLI usage, MCP stdio and write permissions, mixed WAV batches, and output collisions passed.")


if __name__ == "__main__":
    main()
