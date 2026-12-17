"""Exercise discover, process, verify and retry workflows through MCP stdio."""

import argparse
import json
import math
import os
from pathlib import Path
import shutil
import struct
import tempfile
import wave

from mcp_test_client import mcp_client


RATE = 8000
START, END = 1000, 4000
SAMPLES = [4 * (index - 3000) for index in range(RATE)]
WAV_TOOL = "audacity_process_batch"
PROJECT_TOOL = "audacity_inspect_projects"
CAPABILITIES_TOOL = "audacity_capabilities"
READ_TOOLS = {"audacity_list_effects", PROJECT_TOOL, "audacity_list_menu", "audacity_status"}
WRITE_TOOLS = {WAV_TOOL, "audacity_process_projects", "audacity_invoke_menu"}


def write_wav(path):
    with wave.open(str(path), "wb") as output:
        output.setparams((1, 2, RATE, 0, "NONE", "not compressed"))
        output.writeframes(struct.pack(f"<{len(SAMPLES)}h", *SAMPLES))


def verify_wav(path, expected_samples):
    # The published WAV uses IEEE float, which Python's wave module cannot read.
    raw = path.read_bytes()
    assert struct.unpack_from("<4sI4s", raw) == (b"RIFF", len(raw) - 8, b"WAVE"), path
    chunks = {}
    offset = 12
    while offset < len(raw):
        tag, size = struct.unpack_from("<4sI", raw, offset)
        offset += 8
        chunks[tag] = raw[offset:offset + size]
        offset += size + size % 2
    assert offset == len(raw), (path, offset, len(raw))
    assert struct.unpack_from("<HHIIHH", chunks[b"fmt "]) == (3, 1, RATE, 4 * RATE, 4, 32), path
    data = chunks[b"data"]
    assert len(data) == 4 * len(expected_samples), (path, len(data), len(expected_samples))
    for index, ((actual,), expected) in enumerate(zip(struct.iter_unpack("<f", data), expected_samples)):
        assert abs(actual - expected) < 1e-7, (path, index, actual, expected)


def tools_by_name(client, *, writes):
    response = client.send("tools/list")
    tools = {tool["name"]: tool for tool in response["tools"]}
    assert READ_TOOLS <= tools.keys(), response
    assert WRITE_TOOLS & tools.keys() == (WRITE_TOOLS if writes else set()), response
    return tools


def supports_outcomes(tool):
    schema = tool.get("outputSchema") or {}
    return "published" in schema.get("properties", {}).get("jobs", {}).get("items", {}).get("properties", {})


def check_job(job, *, outcome, index, requested_wav, error_code=None):
    if outcome:
        assert job["index"] == index and job["requested"]["wav"] == requested_wav, job
        if error_code:
            assert job["status"] == "failed" and job["error_code"] == error_code, job
            assert job["published"] == {}, job
        else:
            assert job["status"] == "succeeded" and job["published"]["wav"] == requested_wav, job
    else:
        assert job["output"] == requested_wav and bool(job.get("error")) == bool(error_code), job


def check_missing_worker(client, tools, project):
    if CAPABILITIES_TOOL in tools:
        reply = client.call(CAPABILITIES_TOOL)
        assert not reply.get("isError"), reply
        capabilities = reply["structuredContent"]
        inspect = capabilities["projects"]["inspect"]
        assert inspect["available"] is False and inspect["reason"] == "worker_missing", reply
        assert inspect["setup_hint"], reply
        process = capabilities["wav"]["process"]
        assert process["available"] is False and process["reason"] == "writes_disabled", reply
        assert str(project.parent) not in json.dumps(capabilities), reply
    result = client.call(PROJECT_TOOL, {"inputs": [str(project)]})
    assert result.get("isError"), result
    if supports_outcomes(tools[PROJECT_TOOL]):
        failed = result["structuredContent"]
        assert failed["status"] == "failed" and failed["error_code"] == "worker_unavailable", result
        [job] = failed["jobs"]
        assert job["index"] == 0 and job["input"] == str(project), result
        assert job["status"] == "failed" and job["error_code"] == "worker_unavailable", result
        assert job["published"] == {}, result
    else:
        assert "AUDACITY_PROJECT_WORKER" in str(result["content"]), result


def check_processing(client, tools, folder, good, bad):
    effects = client.call("audacity_list_effects")
    assert not effects.get("isError") and {"amplify", "invert"} <= {
        effect["type"] for effect in effects["structuredContent"]["effects"]
    }, effects
    outcome = supports_outcomes(tools[WAV_TOOL])

    result = client.call(WAV_TOOL, {"workers": 2, "jobs": [good, bad]})
    assert not result.get("isError"), result
    mixed = result["structuredContent"]
    success, failure = mixed["jobs"]
    if outcome:
        assert mixed["status"] == "partial", result
    check_job(success, outcome=outcome, index=0, requested_wav=good["output"])
    check_job(failure, outcome=outcome, index=1, requested_wav=bad["output"], error_code="input_not_found")
    assert (success["sample_rate"], success["channels"], success["frames"]) == (RATE, 1, END - START), result
    published = Path(success["published"]["wav"] if outcome else success["output"])
    verify_wav(published, [-sample / 65536 for sample in SAMPLES[START:END]])
    original_output = published.read_bytes()
    recovered = Path(bad["output"])
    assert not recovered.exists(), (result, list(folder.iterdir()))

    # Fix the input, and resubmit the unpublished job only.
    write_wav(Path(bad["input"]))
    result = client.call(WAV_TOOL, {"jobs": [bad]})
    assert not result.get("isError"), result
    retried = result["structuredContent"]
    if outcome:
        assert retried["status"] == "succeeded", result
    [success] = retried["jobs"]
    check_job(success, outcome=outcome, index=0, requested_wav=bad["output"])
    verify_wav(recovered, [sample / 32768 for sample in SAMPLES])

    # An existing path is a conflict, including a replay of our first job.
    result = client.call(WAV_TOOL, {"jobs": [good]})
    assert bool(result.get("isError")) == outcome, result
    repeated = result["structuredContent"]
    if outcome:
        assert repeated["status"] == "failed", result
    [failure] = repeated["jobs"]
    check_job(failure, outcome=outcome, index=0, requested_wav=good["output"], error_code="output_exists")
    assert published.read_bytes() == original_output, published


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cli", required=True, type=Path)
    parser.add_argument("--project", required=True, type=Path)
    args = parser.parse_args()
    cli = str(args.cli.resolve())

    with tempfile.TemporaryDirectory(prefix="audacity-mcp-ci-") as directory:
        folder = Path(directory).resolve()
        environment = dict(os.environ, AUDACITY_PROJECT_WORKER=str(folder / "not-installed"))
        source = folder / "source.wav"
        project = folder / "source.aup3"
        write_wav(source)
        shutil.copyfile(args.project, project)
        original_input = source.read_bytes()
        original_project = project.read_bytes()
        good = {
            "input": str(source), "output": str(folder / "edited.wav"),
            "start_seconds": START / RATE, "end_seconds": END / RATE,
            "effects": [{"type": "amplify", "db": 20 * math.log10(0.5)}, {"type": "invert"}],
        }
        bad = {"input": str(folder / "missing.wav"), "output": str(folder / "recovered.wav")}

        with mcp_client(cli, environment, name="agent-smoke-read-only") as client:
            tools = tools_by_name(client, writes=False)
            error = client.call(WAV_TOOL, {"jobs": [good]}, error_code=-32602)
            assert WAV_TOOL in error["message"], error
            assert not Path(good["output"]).exists(), good
            check_missing_worker(client, tools, project)

            print("Read-only discovery, direct write rejection and missing project worker verified.", flush=True)
            with mcp_client(cli, environment, "--enable-writes", name="agent-smoke-writes") as writer:
                check_processing(writer, tools_by_name(writer, writes=True), folder, good, bad)
            print("WAV processing, mixed outcomes, targeted retry and output conflict verified.", flush=True)
            if "audacity_probe_wav" in tools:
                result = client.call("audacity_probe_wav", {"path": good["output"]})
                assert not result.get("isError"), result
                probe = result["structuredContent"]
                assert (probe["frames"], probe["sample_rate"], probe["channels"]) == (END - START, RATE, 1), result
                assert probe["encoding"] == "ieee_float" and probe["bit_depth"] == 32, result

        assert source.read_bytes() == original_input and project.read_bytes() == original_project
        expected = {source, project, Path(good["output"]), Path(bad["input"]), Path(bad["output"])}
        assert set(folder.iterdir()) == expected, list(folder.iterdir())


if __name__ == "__main__":
    main()
