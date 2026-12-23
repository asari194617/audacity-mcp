"""Verify clip envelope editing through the public headless CLI and MCP."""

import hashlib
import json
import math
import struct
import wave

from e2e_support import cli_call
from mcp_test_client import mcp_client
from project_fixtures import add_clip_tracks


def envelope_edit(operation, time, *, clip_index=0, **params):
    return {
        "track": 0,
        "envelope_edit": {
            "clip_index": clip_index, "operation": operation,
            "time_seconds": time, **params,
        },
    }


def samples(path, frames):
    with wave.open(str(path), "rb") as stream:
        assert (stream.getnchannels(), stream.getframerate(), stream.getsampwidth()) == (1, 44100, 2)
        assert stream.getnframes() == frames, path
        return struct.unpack(f"<{frames}h", stream.readframes(frames))


def check_envelopes(cli, environment, legacy, reference, folder):
    original = hashlib.sha256(legacy.read_bytes()).digest()
    saved = folder / "envelope.aup4"
    rendered = folder / "envelope.wav"
    reopened_wave = folder / "envelope-reopened.wav"
    edits = [
        {"track": 0, "gain_db": 20 * math.log10(0.5)},
        envelope_edit("set", 0, gain_linear=0.25),
        envelope_edit("set", 0.0625, gain_linear=0.25),
        envelope_edit("set", 0.125, gain_linear=0.75),
        envelope_edit("set", 0.125, gain_linear=0.5),
        envelope_edit("move", 0.125, to_time_seconds=0.1875),
        envelope_edit("set", 0.21875, gain_linear=0.8),
        envelope_edit("remove", 0.21875),
        envelope_edit("set", 0.25, gain_linear=0.5),
    ]
    job = {
        "input": str(legacy), "output_project": str(saved), "output_wav": str(rendered),
        "include_envelopes": True, "edits": edits,
    }
    # Dry run must validate native edits while leaving both paths unused.
    result = cli_call(cli, "projects", "-", stdin=json.dumps({"dry_run": True, "jobs": [job]}),
                      environment=environment)["jobs"][0]
    assert result["status"] == "succeeded" and result["published"] == {}, result
    assert not saved.exists() and not rendered.exists()
    with mcp_client(cli, environment, "--enable-file-output", name="envelope-edit", timeout=90) as client:
        capabilities = client.call("audacity_capabilities", {})
        assert "envelope_edits" in capabilities["structuredContent"]["projects"]["worker"]["features"], capabilities
        reply = client.call("audacity_process_projects", {"jobs": [job]})
        assert not reply.get("isError"), reply
        [result] = reply["structuredContent"]["jobs"]
        assert result["status"] == "succeeded", result

    expected_points = [
        {"time_seconds": 0, "gain_linear": 0.25},
        {"time_seconds": 0.0625, "gain_linear": 0.25},
        {"time_seconds": 0.1875, "gain_linear": 0.5},
        {"time_seconds": 0.25, "gain_linear": 0.5},
    ]

    def check_points(inspection):
        [track] = inspection["tracks"]
        [clip] = track["clip_intervals"]
        assert clip["envelope_points"] == expected_points, clip
        assert not clip.get("envelope_points_truncated"), clip
        assert clip["envelope_interpolation"] == "exponential", clip
        assert clip["envelope_default_gain"] == 1, clip
        assert clip["envelope_duration_seconds"] == 0.25, clip

    check_points(result)
    with mcp_client(cli, environment, name="envelope-inspection", timeout=90) as client:
        reply = client.call("audacity_inspect_projects", {"inputs": [str(saved)], "include_envelopes": True})
        assert not reply.get("isError"), reply
        [reopened] = reply["structuredContent"]["jobs"]
        check_points(reopened)
    result = cli_call(cli, "projects", "-", stdin=json.dumps({"jobs": [{
        "input": str(saved), "output_wav": str(reopened_wave), "include_envelopes": True,
    }]}), environment=environment)["jobs"][0]
    check_points(result)
    tone = samples(reference, 11025)
    expected = []
    for index, value in enumerate(tone):
        time = index / 44100
        fraction = min(1, max(0, (time - 0.0625) / 0.125))
        # Audacity wave envelopes interpolate exponentially between control
        # points. Track gain multiplies their contribution independently.
        gain = 0.25 * 2 ** fraction * 0.5
        expected.append(value * gain)
    for path in (rendered, reopened_wave):
        # Allow small differences caused by independent PCM dithering.
        assert max(abs(a - b) for a, b in zip(samples(path, 11025), expected)) < 32, path

    # A nonzero project offset confirms point times are sequence-local.
    offset = folder / "envelope-offset.aup3"
    shifted = folder / "envelope-shifted.wav"
    add_clip_tracks(legacy, offset, [(0.75,)])
    result = cli_call(cli, "projects", "-", stdin=json.dumps({"jobs": [{
        "input": str(offset), "output_wav": str(shifted), "include_envelopes": True,
        "edits": [envelope_edit("set", 0, gain_linear=0.5)],
    }]}), environment=environment)["jobs"][0]
    clip = result["tracks"][0]["clip_intervals"][0]
    assert clip["start_seconds"] == 0.75 and clip["envelope_points"] == [
        {"time_seconds": 0, "gain_linear": 0.5},
    ], clip
    actual = samples(shifted, 44100)
    assert max(abs(value) for value in actual[:33075]) < 32
    assert max(abs(a - b * 0.5) for a, b in zip(actual[33075:], tone)) < 32

    # Moving and trimming retain sequence-local points. The native stretch
    # operation rescales their times, including the points hidden by trim.
    transformed = folder / "envelope-transformed.aup4"
    result = cli_call(cli, "projects", "-", stdin=json.dumps({"jobs": [{
        "input": str(saved), "output_project": str(transformed), "include_envelopes": True,
        "edits": [
            {"track": 0, "clip_edit": {"index": 0, "operation": "trim", "start_seconds": 0.05}},
            {"track": 0, "clip_edit": {"index": 0, "operation": "move", "start_seconds": 0.5}},
            {"track": 0, "clip_pitch": {"index": 0, "tempo_ratio": 0.5}},
        ],
    }]}), environment=environment)["jobs"][0]
    clip = result["tracks"][0]["clip_intervals"][0]
    assert math.isclose(clip["start_seconds"], 0.5, abs_tol=1 / 44100), clip
    assert math.isclose(clip["sequence_start_seconds"], 0.4, abs_tol=1 / 44100), clip
    assert clip["envelope_duration_seconds"] == 0.5, clip
    assert clip["envelope_points"] == [
        {**point, "time_seconds": point["time_seconds"] * 2} for point in expected_points
    ], clip
    [reopened] = cli_call(cli, "projects", "-", stdin=json.dumps({"jobs": [{
        "input": str(transformed), "include_envelopes": True,
    }]}), environment=environment)["jobs"]
    assert reopened["tracks"][0]["clip_intervals"][0]["envelope_points"] == clip["envelope_points"]

    rejected_jobs = []
    for index, edit in enumerate((
        envelope_edit("set", 1, gain_linear=0.5),
        envelope_edit("remove", 0.03125),
        envelope_edit("move", 0, to_time_seconds=0.0625),
        envelope_edit("set", 0, clip_index=1, gain_linear=0.5),
    )):
        rejected_jobs.append({
            "input": str(saved), "output_project": str(folder / f"rejected-envelope-{index}.aup4"),
            "edits": [edit],
        })
    rejected = cli_call(cli, "projects", "-", stdin=json.dumps({"jobs": rejected_jobs}),
                        environment=environment, status=1)["jobs"]
    for result in rejected:
        assert result["status"] == "failed" and result["error_code"] == "invalid_envelope_point", result
        assert result["edit_index"] == 0 and result["published"] == {}, result
    planned = cli_call(cli, "projects", "-", stdin=json.dumps({
        "dry_run": True, "jobs": rejected_jobs,
    }), environment=environment, status=1)["jobs"]
    for result in planned:
        assert result["error_code"] == "invalid_envelope_point" and result["edit_index"] == 0, result
        assert any(check["name"] == "edits" and check["status"] == "failed"
                   for check in result["checks"]), result
    assert not any(folder.glob("rejected-envelope-*.aup4"))
    assert hashlib.sha256(legacy.read_bytes()).digest() == original
