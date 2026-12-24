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
DESCRIBE_BATCH_TOOL = "audacity_describe_batch"
PROCESS_PROJECT_TOOL = "audacity_process_projects"
PROJECT_TOOL = "audacity_inspect_projects"
CAPABILITIES_TOOL = "audacity_capabilities"
PROBE_TOOL = "audacity_probe_wav"
ANALYZE_TOOL = "audacity_analyze_audio"
SILENCE_TOOL = "audacity_detect_silence"
READ_TOOLS = {
    CAPABILITIES_TOOL, PROBE_TOOL, PROJECT_TOOL, ANALYZE_TOOL, SILENCE_TOOL, DESCRIBE_BATCH_TOOL,
    "audacity_list_effects", "audacity_list_project_realtime_effects", "audacity_waveform", "audacity_spectrogram",
    "audacity_list_plugins", "audacity_audio_unit_info",
    "audacity_transport_status", "audacity_list_audio_inputs", "audacity_recording_status",
}
BATCH_TOOLS = {WAV_TOOL, PROCESS_PROJECT_TOOL, "audacity_export_stems"}
FILE_OUTPUT_TOOLS = BATCH_TOOLS | {
    "audacity_apply_audio_unit", "audacity_project_history", "audacity_transport", "audacity_record_audio",
}
REMOVED_DESKTOP_TOOLS = {"audacity_status", "audacity_list_menu", "audacity_invoke_menu"}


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


def check_tools(client, expected_writes=frozenset()):
    response = client.send("tools/list")
    tools = {tool["name"]: tool for tool in response["tools"]}
    assert READ_TOOLS <= tools.keys(), response
    assert FILE_OUTPUT_TOOLS & tools.keys() == expected_writes, response
    assert not REMOVED_DESKTOP_TOOLS & tools.keys(), response
    for name in {WAV_TOOL, PROCESS_PROJECT_TOOL} & tools.keys():
        assert DESCRIBE_BATCH_TOOL in tools[name]["description"], tools[name]
        assert '"jobs":[' in tools[name]["description"], tools[name]
    for name in {PROJECT_TOOL} | (BATCH_TOOLS & tools.keys()):
        jobs = tools[name]["outputSchema"]["properties"]["jobs"]
        assert {"requested", "published"} <= jobs["items"]["properties"].keys(), tools[name]


def check_job(job, *, index, request, error_code=None):
    assert job["index"] == index and job["id"] == request["id"], job
    assert job["requested"]["wav"] == request["output"], job
    if error_code:
        assert job["status"] == "failed" and job["error_code"] == error_code, job
        assert job["published"] == {}, job
    else:
        assert job["status"] == "succeeded" and job["published"]["wav"] == request["output"], job


def check_missing_worker(client, project):
    reply = client.call(CAPABILITIES_TOOL)
    assert not reply.get("isError"), reply
    capabilities = reply["structuredContent"]
    inspect = capabilities["projects"]["inspect"]
    assert inspect["available"] is False and inspect["reason"] == "worker_missing", reply
    assert inspect["setup_hint"], reply
    process = capabilities["wav"]["process"]
    assert process["available"] is False and process["reason"] == "writes_disabled", reply
    assert str(project.parent) not in json.dumps(capabilities), reply

    catalog = client.call("audacity_list_project_realtime_effects")
    assert not catalog.get("isError"), catalog
    assert catalog["structuredContent"] == {
        "available": False, "effects": [], "reason": "worker_missing",
        "setup_hint": inspect["setup_hint"],
    }, catalog

    result = client.call(PROJECT_TOOL, {"inputs": [str(project)]})
    assert result.get("isError"), result
    failed = result["structuredContent"]
    assert failed["status"] == "failed" and failed["error_code"] == "worker_unavailable", result
    [job] = failed["jobs"]
    assert job["index"] == 0 and job["input"] == str(project), result
    assert job["status"] == "failed" and job["error_code"] == "worker_unavailable", result
    assert job["published"] == {}, result


def discover_batch(client, tool, field=None):
    arguments = {"tool": tool}
    if field is not None:
        arguments["field"] = field
    reply = client.call(DESCRIBE_BATCH_TOOL, arguments)
    assert not reply.get("isError"), reply
    result = reply["structuredContent"]
    assert result["tool"] == tool, result
    if field is not None:
        assert result["field"] == field, result
    return result


def check_discovered_batches(reader, writer, folder):
    # Simulate a client whose nested job types are unavailable. Use only
    # tool result strings and discovered examples to build batch requests.
    generator = discover_batch(reader, WAV_TOOL, "jobs.generator")
    assert generator["file_output_enabled"] is False, generator
    assert {"waveform", "frequency_hz", "noise_color", "amplitude"} <= set(
        json.loads(generator["schema_json"])["properties"]
    ), generator

    discovery = discover_batch(writer, WAV_TOOL)
    assert discovery["file_output_enabled"], discovery
    examples = {example["name"]: json.loads(example["arguments_json"]) for example in discovery["examples"]}
    tone = examples["generate_tone"]
    tone_path = folder / "discovered-tone.wav"
    tone["jobs"][0]["output"] = str(tone_path)
    reply = writer.call(WAV_TOOL, tone)
    [job] = reply["structuredContent"]["jobs"]
    assert not reply.get("isError") and job["status"] == "succeeded", reply
    assert job["frames"] == 48000 and job["published"]["wav"] == str(tone_path), job

    process = examples["process_audio"]
    edited_path = folder / "discovered-edit.wav"
    process["jobs"][0]["input"] = str(tone_path)
    process["jobs"][0]["output"] = str(edited_path)
    reply = writer.call(WAV_TOOL, process)
    [job] = reply["structuredContent"]["jobs"]
    assert job["status"] == "succeeded" and job["published"]["wav"] == str(edited_path), reply
    assert abs(job["normalization"]["achieved_level"] + 1) < 1e-5, job

    project = discover_batch(writer, PROCESS_PROJECT_TOOL)
    example = next(example for example in project["examples"] if example["name"] == "create_and_import")
    request = json.loads(example["arguments_json"])
    request["dry_run"] = True
    request["jobs"][0]["imports"][0]["input"] = str(tone_path)
    output_project = folder / "discovered-project.aup4"
    request["jobs"][0]["output_project"] = str(output_project)
    reply = writer.call(PROCESS_PROJECT_TOOL, request)
    # This workflow deliberately runs without a real project worker. The
    # discovered request reaches worker-readiness validation, and no output
    # is published.
    assert reply.get("isError"), reply
    result = reply["structuredContent"]
    assert result["error_code"] == "worker_unavailable" and result["dry_run"], result
    assert not output_project.exists(), output_project


def check_processing(client, folder, good, bad):
    reply = client.call(CAPABILITIES_TOOL)
    assert not reply.get("isError"), reply
    capabilities = reply["structuredContent"]
    assert capabilities["wav"]["process"]["available"] is True, reply
    assert "desktop" not in capabilities, reply

    effects = client.call("audacity_list_effects")
    assert not effects.get("isError") and {"amplify", "invert"} <= {
        effect["type"] for effect in effects["structuredContent"]["effects"]
    }, effects

    result = client.call(WAV_TOOL, {"workers": 2, "jobs": [good, bad]})
    assert not result.get("isError"), result
    mixed = result["structuredContent"]
    success, failure = mixed["jobs"]
    assert mixed["status"] == "partial", result
    check_job(success, index=0, request=good)
    check_job(failure, index=1, request=bad, error_code="input_not_found")
    assert (success["sample_rate"], success["channels"], success["frames"]) == (RATE, 1, END - START), result
    published = Path(success["published"]["wav"])
    verify_wav(published, [-sample / 65536 for sample in SAMPLES[START:END]])
    original_output = published.read_bytes()
    recovered = Path(bad["output"])
    assert not recovered.exists(), (result, list(folder.iterdir()))

    # Fix the input, and resubmit the unpublished job only.
    write_wav(Path(bad["input"]))
    result = client.call(WAV_TOOL, {"jobs": [bad]})
    assert not result.get("isError"), result
    retried = result["structuredContent"]
    assert retried["status"] == "succeeded", result
    [success] = retried["jobs"]
    check_job(success, index=0, request=bad)
    verify_wav(recovered, [sample / 32768 for sample in SAMPLES])

    # An existing path is a conflict, including a replay of our first job.
    result = client.call(WAV_TOOL, {"jobs": [good]})
    assert result.get("isError"), result
    repeated = result["structuredContent"]
    assert repeated["status"] == "failed", result
    [failure] = repeated["jobs"]
    check_job(failure, index=0, request=good, error_code="output_exists")
    assert published.read_bytes() == original_output, published


def check_normalized_preview(reader, writer, source, output):
    # This ramp crosses zero once. At -40 dBFS, samples -324 through 324
    # (inclusive) fall below the 327.68 threshold in PCM16 units.
    pauses = reader.call(SILENCE_TOOL, {"path": str(source), "min_duration_seconds": 0.02})
    [pause] = pauses["structuredContent"]["intervals"]
    assert (pause["start_frame"], pause["end_frame"]) == (2919, 3082), pause
    request = {
        "input": str(source), "output": str(output),
        "normalization": {"mode": "peak", "target": 0, "peak_ceiling_dbfs": -1},
        "preview": {"start_seconds": 0.25, "end_seconds": 0.75},
    }
    result = writer.call(WAV_TOOL, {"jobs": [request]})
    [job] = result["structuredContent"]["jobs"]
    assert job["status"] == "succeeded" and job["normalization"]["ceiling_limited"], result
    levels = reader.call(ANALYZE_TOOL, {"path": str(output)})["structuredContent"]
    assert levels["frames"] == RATE // 2 and levels["clipped_samples"] == 0, levels
    assert levels["sample_peak_dbfs"] < -1, levels
    assert levels["sample_peak_dbfs"] == job["normalization"]["achieved_level"], result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cli", required=True, type=Path)
    parser.add_argument("--project", required=True, type=Path)
    args = parser.parse_args()
    cli = str(args.cli.resolve())

    with tempfile.TemporaryDirectory(prefix="audacity-mcp-ci-") as directory:
        folder = Path(directory).resolve()
        environment = dict(
            os.environ, AUDACITY_PROJECT_WORKER=str(folder / "not-installed"), AUDACITY_MCP_REDUCED_DETAIL="0",
        )
        source = folder / "source.wav"
        project = folder / "source.aup3"
        write_wav(source)
        shutil.copyfile(args.project, project)
        original_input = source.read_bytes()
        original_project = project.read_bytes()
        good = {
            "id": "trim-and-invert", "input": str(source), "output": str(folder / "edited.wav"),
            "start_seconds": START / RATE, "end_seconds": END / RATE,
            "effects": [{"type": "amplify", "db": 20 * math.log10(0.5)}, {"type": "invert"}],
        }
        bad = {"id": "retry-me", "input": str(folder / "missing.wav"), "output": str(folder / "recovered.wav")}

        with mcp_client(cli, environment, "--enable-writes", name="agent-smoke-discovery") as client:
            check_tools(client, FILE_OUTPUT_TOOLS)

        with mcp_client(cli, environment, name="agent-smoke-read-only") as client:
            check_tools(client)
            error = client.call(WAV_TOOL, {"jobs": [good]}, error_code=-32602)
            assert WAV_TOOL in error["message"], error
            assert not Path(good["output"]).exists(), good
            check_missing_worker(client, project)
            print("Read-only discovery, direct write rejection and missing project worker verified.", flush=True)

            with mcp_client(cli, environment, "--enable-file-output", name="agent-smoke-file-output") as writer:
                check_tools(writer, FILE_OUTPUT_TOOLS)
                check_processing(writer, folder, good, bad)
                with tempfile.TemporaryDirectory(dir=folder) as discovery_dir:
                    check_discovered_batches(client, writer, Path(discovery_dir))
                preview = folder / "preview.wav"
                check_normalized_preview(client, writer, source, preview)
            print("WAV processing, schema discovery, mixed outcomes, targeted retry and output conflict verified.", flush=True)

            result = client.call(PROBE_TOOL, {"path": good["output"]})
            assert not result.get("isError"), result
            probe = result["structuredContent"]
            assert (probe["frames"], probe["sample_rate"], probe["channels"]) == (END - START, RATE, 1), result
            assert probe["encoding"] == "ieee_float" and probe["bit_depth"] == 32, result

        assert source.read_bytes() == original_input and project.read_bytes() == original_project
        expected = {source, project, preview, Path(good["output"]), Path(bad["input"]), Path(bad["output"])}
        assert set(folder.iterdir()) == expected, list(folder.iterdir())


if __name__ == "__main__":
    main()
