"""Exercise native creation and ordered audio import through CLI and MCP."""

import hashlib
import json
import math
import struct
import wave

from e2e_support import cli_call


def write_tone(path, rate, channels):
    with wave.open(str(path), "wb") as stream:
        stream.setnchannels(channels)
        stream.setsampwidth(2)
        stream.setframerate(rate)
        samples = [int(8000 * math.sin(2 * math.pi * 440 * i / rate)) for i in range(rate // 4)]
        frames = [sample for sample in samples for _ in range(channels)]
        stream.writeframes(struct.pack(f"<{len(frames)}h", *frames))


def check_project_creation(cli, environment, folder, manifest, mcp_call):
    folder = folder / "project-creation"
    folder.mkdir()
    sources, outputs = folder / "sources", folder / "outputs"
    sources.mkdir()
    outputs.mkdir()
    mono, stereo = sources / "mono.wav", sources / "stereo.wav"
    write_tone(mono, 8000, 1)
    write_tone(stereo, 48000, 2)
    before = [hashlib.sha256(path.read_bytes()).digest() for path in (mono, stereo)]

    empty_path = outputs / "empty.aup4"
    empty = manifest(cli, [{"create_sample_rate": 44100, "output_project": str(empty_path)}], environment)[0]
    reopened_empty = manifest(cli, [{"input": str(empty_path)}], environment)[0]
    for result in (empty, reopened_empty):
        assert result["sample_rate"] == 44100 and result["tracks"] == [], result
        assert result["eligibility"]["save_project"]["supported"], result
        assert result["eligibility"]["export_wav"]["reason"] == "no_audio", result

    project, export = outputs / "created.aup4", outputs / "created.wav"
    job = {
        "create_sample_rate": 48000,
        "imports": [
            {"input": str(mono), "start_seconds": 0.5, "name": "Dialogue"},
            {"input": str(stereo), "start_seconds": 0.125, "name": "Music"},
            {"input": str(mono), "track": 0, "start_seconds": 1.0, "name": "Second line"},
        ],
        "edits": [{"track": 0, "gain_db": -3}],
        "include_clip_intervals": True,
        "output_project": str(project),
        "output_wav": str(export),
    }
    plan = {"dry_run": True, "jobs": [job]}
    dry = cli_call(cli, "projects", "-", stdin=json.dumps(plan), environment=environment, status=0)["jobs"][0]
    assert dry["published"] == {} and not project.exists() and not export.exists(), dry
    assert {check["name"]: check["status"] for check in dry["checks"]}["imports"] == "passed", dry
    flags = ("--read-root", str(sources), "--output-root", str(outputs))
    created = mcp_call(cli, environment, {"jobs": [job]}, serve_flags=flags)[0]
    assert created["saved_project"] == str(project) and created["exported_wav"] == str(export), created
    reopened = manifest(cli, [{"input": str(project), "include_clip_intervals": True}], environment)[0]
    for result in (dry, created, reopened):
        assert result["sample_rate"] == 48000 and len(result["tracks"]) == 2, result
        dialogue, music = result["tracks"]
        assert dialogue["name"] == "Dialogue" and dialogue["channels"] == 1, dialogue
        assert dialogue["clip_count"] == 2 and len(dialogue["clip_intervals"]) == 2, dialogue
        assert dialogue["clip_intervals"] == [
            {"start_seconds": 0.5, "end_seconds": 0.75},
            {"start_seconds": 1.0, "end_seconds": 1.25},
        ], dialogue
        assert music["name"] == "Music" and music["channels"] == 2, music
        assert math.isclose(music["start_seconds"], 0.125) and math.isclose(music["end_seconds"], 0.375), music
        assert math.isclose(dialogue["gain_linear"], 10 ** (-3 / 20), rel_tol=1e-6), dialogue
    with wave.open(str(export), "rb") as stream:
        assert stream.getframerate() == 48000 and stream.getnchannels() == 2
        assert abs(stream.getnframes() - 60000) <= 1, stream.getparams()
        assert any(stream.readframes(stream.getnframes())), export

    bad = sources / "invalid.wav"
    bad.write_bytes(b"not audio")
    partial = outputs / "partial.aup4"
    for second, code in [
        ({"input": str(mono), "track": 0, "start_seconds": 0.125}, "import_overlap"),
        ({"input": str(bad)}, "invalid_import_audio"),
        ({"input": str(stereo), "track": 0, "start_seconds": 1}, "invalid_import_track"),
    ]:
        failed_job = {
            "create_sample_rate": 48000, "output_project": str(partial),
            "imports": [{"input": str(mono)}, second],
        }
        failed = manifest(cli, [failed_job], environment, expected_exit=1)[0]
        assert failed["error_code"] == code and failed["import_index"] == 1, failed
        assert failed["published"] == {} and not partial.exists(), failed
        dry_failure = cli_call(cli, "projects", "-", stdin=json.dumps({"dry_run": True, "jobs": [failed_job]}),
                               environment=environment, status=1)["jobs"][0]
        assert dry_failure["error_code"] == code and dry_failure["import_index"] == 1, dry_failure
        assert dry_failure["published"] == {} and not partial.exists(), dry_failure

    original_project = project.read_bytes()
    occupied = manifest(cli, [job], environment, expected_exit=1)[0]
    assert occupied["error_code"] == "output_exists" and project.read_bytes() == original_project, occupied
    assert before == [hashlib.sha256(path.read_bytes()).digest() for path in (mono, stereo)]

    appended = outputs / "appended.aup4"
    result = manifest(cli, [{"input": str(project), "output_project": str(appended),
                             "imports": [{"input": str(mono), "track": 0, "start_seconds": 2}]}], environment)[0]
    assert result["tracks"][0]["clip_count"] == 3 and project.read_bytes() == original_project, result
