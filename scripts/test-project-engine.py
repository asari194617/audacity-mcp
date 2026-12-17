"""Exercise the real Audacity project worker through CLI JSON and MCP stdio."""

import argparse
from contextlib import closing
import hashlib
import json
import math
import os
from pathlib import Path
import shutil
import sqlite3
import struct
import subprocess
import tempfile
import wave

from e2e_support import cli_call
from mcp_test_client import mcp_client


def manifest(cli, jobs, environment, *, expected_exit=0):
    reply = cli_call(cli, "projects", "-", stdin=json.dumps({"workers": 2, "jobs": jobs}),
                     environment=environment, status=expected_exit)
    if expected_exit == 0:
        assert not any("error" in job for job in reply["jobs"]), reply
    return reply["jobs"]


def mcp_call(
    cli, environment, arguments, *, tool="audacity_process_projects", is_error=False,
    serve_flags=(), expect_export_progress=False,
):
    token = "project-engine-ci-batch"
    total = len(arguments["jobs"] if "jobs" in arguments else arguments["inputs"])
    updates = []

    def report(update):
        assert update["progressToken"] == token and update["total"] == total, update
        assert not updates or update["progress"] > updates[-1]["progress"], (updates, update)
        updates.append(update)

    # Inspection needs no file-output permission.
    permissions = ("--enable-file-output",) if tool == "audacity_process_projects" else ()
    with mcp_client(
        cli, environment, *permissions, *serve_flags, name="project-engine-ci", timeout=90,
    ) as client:
        result = client.call(tool, arguments, progress_token=token, on_progress=report)
        assert result.get("isError", False) == is_error, result
        assert updates and updates[0]["progress"] == 0 and updates[-1]["progress"] == total, (result, updates)
        if expect_export_progress:
            assert any("exporting WAV" in update["message"] for update in updates), updates
        return result["structuredContent"]["jobs"]


def peak(path):
    with wave.open(str(path), "rb") as stream:
        assert stream.getsampwidth() == 2
        assert stream.getnframes() > 0
        return max(abs(sample) for (sample,) in struct.iter_unpack("<h", stream.readframes(stream.getnframes())))


def assert_silence(output, reference):
    with wave.open(str(output), "rb") as actual, wave.open(str(reference), "rb") as audible:
        assert actual.getparams() == audible.getparams(), (actual.getparams(), audible.getparams())
        frames = actual.readframes(actual.getnframes())
        assert len(frames) == actual.getnframes() * actual.getnchannels() * actual.getsampwidth()
        assert not any(frames), output


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def add_clip_tracks(source, destination, clip_starts_by_track):
    """Build tracks by reusing the synthetic tone clip at different offsets."""
    shutil.copyfile(source, destination)
    with closing(sqlite3.connect(destination)) as database:
        (doc,) = database.execute("SELECT doc FROM project").fetchone()
        # Field IDs in tone.aup3: wavetrack=4, waveclip=9, offset=10.
        track_open, track_close = struct.pack("<BH", 1, 4), struct.pack("<BH", 2, 4)
        clip_open, clip_close = struct.pack("<BH", 1, 9), struct.pack("<BH", 2, 9)
        track_begin = doc.index(track_open)
        track_end = doc.index(track_close) + len(track_close)
        clip_begin = doc.index(clip_open, track_begin, track_end)
        clip_end = doc.index(clip_close, clip_begin, track_end) + len(clip_close)
        clip = doc[clip_begin:clip_end]
        offset_field = struct.pack("<BHdi", 10, 10, 0.0, -1)
        assert clip.count(offset_field) == 1
        tracks = []
        for starts in clip_starts_by_track:
            clips = b"".join(clip.replace(offset_field, struct.pack("<BHdi", 10, 10, start, -1)) for start in starts)
            tracks.append(doc[track_begin:clip_begin] + clips + doc[clip_end:track_end])
        database.execute("UPDATE project SET doc = ?", (doc[:track_begin] + b"".join(tracks) + doc[track_end:],))
        database.commit()


def check_clip_intervals(cli, environment, legacy, folder):
    source = folder / "clip-gap.aup3"
    large = folder / "clip-limit.aup3"
    empty = folder / "no-clips.aup3"
    add_clip_tracks(legacy, source, [(0.75, 0)])
    add_clip_tracks(legacy, large, [range(256, -1, -1), (0,)])
    add_clip_tracks(legacy, empty, [()])
    basic = manifest(cli, [{"input": str(source)}], environment)[0]
    assert "clip_intervals" not in basic["tracks"][0], basic

    detailed, capped, no_clips = mcp_call(cli, environment, {
        "inputs": [str(source), str(large), str(empty)], "include_clip_intervals": True,
    }, tool="audacity_inspect_projects")
    track = detailed["tracks"][0]
    intervals = track["clip_intervals"]
    assert track["clip_count"] == 2 and not track.get("clip_intervals_truncated"), track
    assert intervals == [
        {"start_seconds": 0, "end_seconds": 0.25},
        {"start_seconds": 0.75, "end_seconds": 1},
    ], intervals
    first, second = capped["tracks"]
    assert first["clip_count"] == 257 and first["clip_intervals_truncated"], first
    assert len(first["clip_intervals"]) == 256 and first["clip_intervals"][-1]["start_seconds"] == 255, first
    assert second["clip_count"] == 1 and second["clip_intervals_truncated"] and second["clip_intervals"] == [], second
    assert no_clips["tracks"][0]["clip_intervals"] == [], no_clips
    assert no_clips["eligibility"]["export_wav"]["reason"] == "no_audio", no_clips

    interior = (intervals[1]["start_seconds"] + intervals[1]["end_seconds"]) / 2
    gap = (intervals[0]["end_seconds"] + intervals[1]["start_seconds"]) / 2
    positions = (interior, gap, intervals[1]["start_seconds"])
    debug_dir = folder / "debug-clip-errors"
    debug_dir.mkdir(mode=0o700)
    debug_environment = dict(environment, AUDACITY_PROJECT_DEBUG_DIR=str(debug_dir))
    split, in_gap, on_edge = mcp_call(cli, debug_environment, {"jobs": [
        {
            "input": str(source), "output_project": str(folder / f"clip-split-{index}.aup4"),
            "edits": [{"track": track["index"], "split_at_seconds": time}], "include_clip_intervals": True,
        }
        for index, time in enumerate(positions)
    ]})
    assert split["tracks"][0]["clip_count"] == 3, split
    _, left, right = split["tracks"][0]["clip_intervals"]
    assert math.isclose(left["end_seconds"], interior, abs_tol=1 / split["sample_rate"]), split
    assert left["end_seconds"] == right["start_seconds"], split
    for job in (in_gap, on_edge):
        assert job["status"] == "failed" and job["error_code"] == "worker_failed", job
        assert job["error"] == "Audacity project worker failed" and job["published"] == {}, job
    logs = list(debug_dir.glob("audacity-project-worker-*.log"))
    assert len(logs) == 2, logs
    assert all(b"split position must be inside an audio clip" in path.read_bytes() for path in logs), logs


def add_realtime_effects(source, destination, track=None, master=None):
    """Insert effect stacks into the synthetic single-track AUP3 fixture."""
    shutil.copyfile(source, destination)
    with closing(sqlite3.connect(destination)) as database:
        dictionary, doc = database.execute("SELECT dict, doc FROM project").fetchone()
        # ProjectSerializer's legacy binary XML stores its name dictionary
        # ahead of the document. The tone fixture uses UTF-32LE strings.
        assert dictionary.startswith(b"\x00\x04")
        names = {}
        offset = 2
        while offset < len(dictionary):
            kind, index, length = struct.unpack_from("<BHH", dictionary, offset)
            assert kind == 15 and index == len(names)
            offset += 5
            names[dictionary[offset:offset + length].decode("utf-32le")] = index
            offset += length

        def field(kind, name):
            nonlocal dictionary
            if name not in names:
                encoded = name.encode("utf-32le")
                names[name] = len(names)
                dictionary += struct.pack("<BHH", 15, names[name], len(encoded)) + encoded
            return struct.pack("<BH", kind, names[name])

        def element(name, content):
            return field(1, name) + content + field(2, name)

        def attribute(name, value):
            if isinstance(value, bool):
                return field(5, name) + bytes([value])
            encoded = value.encode("utf-32le")
            return field(3, name) + struct.pack("<I", len(encoded)) + encoded

        def effect_stack(effect_id, active, enabled, settings=()):
            parameters = b"".join(
                element("parameter", attribute("name", name) + attribute("value", value))
                for name, value in settings
            )
            attributes = attribute("active", enabled) + attribute("id", effect_id)
            effect = element("effect", attributes + element("parameters", parameters))
            return element("effects", attribute("active", active) + effect)

        for tag, stack in [("wavetrack", track), ("project", master)]:
            if stack is not None:
                closing_tag = field(2, tag)
                assert doc.count(closing_tag) == 1, tag
                doc = doc.replace(closing_tag, effect_stack(*stack) + closing_tag, 1)
        database.execute("UPDATE project SET dict = ?, doc = ?", (dictionary, doc))
        database.commit()


def check_realtime_effects(cli, environment, legacy, reference, folder):
    def builtin(name):
        return f"Effect_Audacity_Audacity_{name}_Built-in Effect: {name}"

    unavailable = "Effect_VST3_Synthetic_Missing_/missing.vst3"
    gain_settings = [("Bass", "0"), ("Treble", "0"), ("Gain", "-6"), ("Link Sliders", "0")]
    active = builtin("Bass and Treble"), True, True, gain_settings
    saved = folder / "realtime-saved.aup4"
    variants = [
        ("track", active, None, 10 ** (-6 / 20)),
        ("master", None, active, 10 ** (-6 / 20)),
        ("both", active, active, 10 ** (-12 / 20)),
        ("bypassed", (unavailable, False, True), (unavailable, True, False), 1),
    ]
    jobs = []
    for name, track, master, _ in variants:
        source = folder / f"realtime-{name}.aup3"
        add_realtime_effects(legacy, source, track, master)
        jobs.append({"input": str(source), "output_wav": str(folder / f"realtime-{name}.wav")})
        if name == "both":
            jobs[-1]["output_project"] = str(saved)

    original = [digest(Path(job["input"])) for job in jobs]
    reference_peak = peak(reference)
    for result, (name, _, _, expected) in zip(manifest(cli, jobs, environment), variants):
        assert math.isclose(peak(result["exported_wav"]) / reference_peak, expected, abs_tol=0.002), result
        assert result["eligibility"]["export_wav"] == {"supported": True}, result
        saving = result["eligibility"]["save_project"]
        if name == "bypassed":
            assert not saving["supported"] and saving["reason"] == "unavailable_master_realtime_effect", result
        else:
            assert saving == {"supported": True}, result
    reopened = manifest(cli, [{"input": str(saved), "output_wav": str(folder / "reopened.wav")}], environment)[0]
    assert math.isclose(peak(reopened["exported_wav"]) / reference_peak, 10 ** (-12 / 20), abs_tol=0.002), reopened
    assert [digest(Path(job["input"])) for job in jobs] == original

    muted = folder / "realtime-muted.aup4"
    silent_wav = folder / "realtime-muted.wav"
    manifest(cli, [{"input": jobs[1]["input"], "output_project": str(muted), "output_wav": str(silent_wav),
                    "edits": [{"track": 0, "mute": True}]}], environment)
    assert_silence(silent_wav, reference)
    restored_wav = folder / "realtime-unmuted.wav"
    manifest(cli, [{"input": str(muted), "output_wav": str(restored_wav),
                    "edits": [{"track": 0, "mute": False}]}], environment)
    assert math.isclose(peak(restored_wav) / reference_peak, 10 ** (-6 / 20), abs_tol=0.002)

    default_jobs = []
    for name in ("Compressor", "Limiter", "Reverb"):
        source = folder / f"{name}.aup3"
        add_realtime_effects(legacy, source, master=(builtin(name), True, True))
        default_jobs.append({"input": str(source), "output_wav": str(folder / f"{name}.wav")})
    for result in manifest(cli, default_jobs, environment):
        ratio = peak(result["exported_wav"]) / reference_peak
        assert ratio > 0 and abs(ratio - 1) > 0.01, (ratio, result)

    missing_master = folder / "realtime-unavailable-master.aup3"
    missing_track = folder / "realtime-unavailable-track.aup3"
    add_realtime_effects(legacy, missing_master, master=(unavailable, True, True))
    add_realtime_effects(legacy, missing_track, track=(unavailable, True, True))
    inspections = mcp_call(cli, environment, {
        "inputs": [str(missing_master), str(missing_track), jobs[0]["input"]],
    }, tool="audacity_inspect_projects")
    for inspection, scope in zip(inspections[:2], ("master", "track")):
        assert unavailable not in json.dumps(inspection), inspection
        for operation in ("save_project", "export_wav"):
            eligibility = inspection["eligibility"][operation]
            assert not eligibility["supported"], inspection
            assert eligibility["reason"] == f"unavailable_{scope}_realtime_effect", inspection
    assert inspections[2]["eligibility"] == {
        "save_project": {"supported": True}, "export_wav": {"supported": True},
    }, inspections[2]

    missing_wav = folder / "unavailable.wav"
    missing_save = folder / "unavailable.aup4"
    missing_track_wav = folder / "unavailable-track.wav"
    debug_dir = folder / "debug-realtime-errors"
    debug_dir.mkdir(mode=0o700)
    debug_environment = dict(environment, AUDACITY_PROJECT_DEBUG_DIR=str(debug_dir))
    results = mcp_call(cli, debug_environment, {"jobs": [
        {"input": str(missing_master), "output_wav": str(missing_wav)},
        {"input": jobs[-1]["input"], "output_project": str(missing_save)},
        {"input": str(missing_track), "output_wav": str(missing_track_wav)},
    ]}, is_error=True)
    assert len(results) == 3, results
    for job in results:
        assert job["status"] == "failed" and job["error_code"] == "worker_failed", job
        assert job["error"] == "Audacity project worker failed" and job["published"] == {}, job
    logs = [path.read_bytes() for path in debug_dir.glob("audacity-project-worker-*.log")]
    assert len(logs) == 3, len(logs)
    assert sum(b"unavailable realtime effect on master" in log for log in logs) == 2
    assert sum(b"unavailable realtime effect on track" in log for log in logs) == 1
    assert not any(path.exists() for path in (missing_wav, missing_save, missing_track_wav))

    reduced = dict(environment, AUDACITY_MCP_REDUCED_DETAIL="1")
    wav = folder / "reduced-export.wav"
    [result] = mcp_call(cli, reduced, {"jobs": [{"input": str(legacy), "output_wav": str(wav)}]})
    assert result["status"] == "succeeded" and result["wav_exported"] and wav.is_file(), result
    assert not {"input", "exported_wav"} & result.keys(), result
    assert str(wav) not in json.dumps(result) and str(legacy) not in json.dumps(result), result

    muted = manifest(cli, [{
        "input": str(missing_track), "output_wav": str(folder / "realtime-muted-unavailable-track.wav"),
        "edits": [{"track": 0, "mute": True}],
    }], environment)[0]
    assert_silence(muted["exported_wav"], reference)
    assert muted["eligibility"]["export_wav"] == {"supported": True}, muted
    assert muted["eligibility"]["save_project"]["reason"] == "unavailable_track_realtime_effect", muted


def check_project_failures(cli, environment, legacy, modern, reference, folder):
    corrupt = folder / "corrupt.aup3"
    corrupt.write_bytes(b"not a project database")
    original = digest(legacy), digest(modern), digest(reference)
    for entry_point in ("cli", "mcp"):
        output = folder / f"{entry_point}-valid.wav"
        broken_output = folder / f"{entry_point}-corrupt.wav"
        jobs = [
            {"input": str(corrupt), "output_wav": str(broken_output)},
            {"input": str(legacy), "output_wav": str(output)},
            {"input": str(modern), "output_wav": str(reference)},
            {"input": str(legacy), "edits": [{"track": 0, "mute": True}]},
        ]
        if entry_point == "cli":
            results = manifest(cli, jobs, environment, expected_exit=1)
        else:
            results = mcp_call(cli, environment, {"workers": 2, "jobs": jobs})
        corrupt_job, good, overwrite, no_output = results
        assert corrupt_job["error_code"] == "worker_failed" and not broken_output.exists(), corrupt_job
        assert good["status"] == "succeeded" and good["published"]["wav"] == str(output) and peak(output) > 0, good
        assert overwrite["error_code"] == "output_exists" and not overwrite["published"], overwrite
        assert no_output["error_code"] == "invalid_job" and not no_output["published"], no_output

    with mcp_client(cli, environment, "--enable-file-output", name="project-engine-invalid") as client:
        for jobs in [
            [{"input": str(legacy), "output_project": str(modern)}, {"input": str(modern)}],
            [{"input": str(legacy), "output_wav": str(reference)}] * 2,
        ]:
            batch = {"jobs": jobs}
            result = cli_call(cli, "projects", "-", stdin=json.dumps(batch), environment=environment, status=2)
            assert result["error_code"] == "invalid_batch" and result["jobs"] == [], result
            reply = client.call("audacity_process_projects", batch)
            assert reply.get("isError") and reply["structuredContent"]["error_code"] == "invalid_batch", reply
    assert (digest(legacy), digest(modern), digest(reference)) == original


def check_edit_boundaries(cli, environment, source, tracks, folder):
    track = tracks[0]
    assert len(tracks) == 1 and track["clip_count"] == 1, tracks
    cases = [
        ("split-at-start", {"track": 0, "split_at_seconds": track["start_seconds"]},
         "split position must be inside an audio clip"),
        ("lower-limits", {"track": 0, "gain_db": -60, "pan": -1}, None),
        ("past-last-track", {"track": len(tracks), "mute": True},
         "edit track index is outside the project's audio tracks"),
        ("split-at-end", {"track": 0, "split_at_seconds": track["end_seconds"]},
         "split position must be inside an audio clip"),
        ("upper-limits", {"track": 0, "gain_db": 36, "pan": 1}, None),
    ]
    original = digest(source)
    for transport in ("cli", "mcp"):
        destination = folder / f"edit-boundaries-{transport}"
        destination.mkdir()
        diagnostics = destination / "worker-diagnostics"
        diagnostics.mkdir(mode=0o700)
        debugging = dict(environment, AUDACITY_PROJECT_DEBUG_DIR=str(diagnostics))
        jobs = [
            {
                "input": str(source),
                "edits": [{"track": 0, "name": name}, edit],
                "output_project": str(destination / f"{name}.aup4"),
                "output_wav": str(destination / f"{name}.wav"),
            }
            for name, edit, _ in cases
        ]
        if transport == "cli":
            results = manifest(cli, jobs, debugging, expected_exit=1)
        else:
            results = mcp_call(cli, debugging, {"workers": 2, "jobs": jobs})

        assert len(results) == len(cases), results
        saved = []
        for result, job, (name, edit, expected_error) in zip(results, jobs, cases):
            assert result["input"] == str(source), result
            if expected_error is not None:
                assert result["status"] == "failed" and result["error_code"] == "worker_failed", (name, result)
                assert result["error"] == "Audacity project worker failed" and result["published"] == {}, result
                assert "saved_project" not in result and "exported_wav" not in result, result
                assert not Path(job["output_project"]).exists(), job
                assert not Path(job["output_wav"]).exists(), job
                continue

            assert "error" not in result, result
            assert result["saved_project"] == job["output_project"], result
            assert result["exported_wav"] == job["output_wav"], result
            assert peak(result["exported_wav"]) > 0, result
            expected_track = {
                **track,
                "name": name,
                "gain_linear": 10 ** (edit["gain_db"] / 20),
                "pan": edit["pan"],
            }
            saved.append((result["saved_project"], expected_track))

        expected = [reason for _, _, reason in cases if reason is not None]
        logs = [log.read_text() for log in diagnostics.glob("audacity-project-worker-*.log")]
        assert len(logs) == len(expected), logs
        for reason in set(expected):
            assert sum(reason in log for log in logs) == expected.count(reason), logs

        reopened = manifest(cli, [{"input": path} for path, _ in saved], environment)
        assert len(reopened) == len(saved), reopened
        for result, (path, expected_track) in zip(reopened, saved):
            assert result["input"] == path and len(result["tracks"]) == 1, result
            actual = result["tracks"][0]
            assert math.isclose(actual["gain_linear"], expected_track["gain_linear"], rel_tol=1e-5), actual
            for key in ("name", "pan", "clip_count", "start_seconds", "end_seconds"):
                assert actual[key] == expected_track[key], (key, actual, expected_track)

        assert not list(destination.glob(".audacity-project-*")), destination
        assert digest(source) == original, source


def check_live_wal(cli, environment, legacy, reference, folder):
    source = folder / "live.aup3"
    shutil.copyfile(legacy, source)
    with closing(sqlite3.connect(source)) as database:
        assert database.execute("PRAGMA journal_mode=WAL").fetchone() == ("wal",)
        database.execute("PRAGMA wal_autocheckpoint=0")
        original = digest(source)
        (samples,) = database.execute("SELECT samples FROM sampleblocks WHERE blockid=1").fetchone()
        boosted = b"".join(struct.pack("<f", sample * 2) for (sample,) in struct.iter_unpack("<f", samples))
        database.execute("UPDATE sampleblocks SET samples=? WHERE blockid=1", (boosted,))
        database.commit()
        database.execute("UPDATE sampleblocks SET samples=zeroblob(length(samples)) WHERE blockid=1")

        jobs = [
            {"input": str(source), "output_wav": str(folder / f"live-{index}.wav")}
            for index in range(2)
        ]
        output = manifest(cli, jobs, environment)
        for job in output:
            assert 1.9 < peak(job["exported_wav"]) / peak(reference) < 2.1, job
        assert digest(source) == original
        database.rollback()


def check_scoped_projects(cli, environment, legacy, folder):
    source_root, output_root = folder / "read-root", folder / "output-root"
    source_root.mkdir()
    output_root.mkdir()
    source = source_root / "closed.aup3"
    shutil.copyfile(legacy, source)
    saved, exported = output_root / "saved.aup4", output_root / "exported.wav"
    jobs = [
        {"input": str(source), "output_project": str(saved), "output_wav": str(exported)},
        {"input": str(legacy), "output_wav": str(output_root / "denied.wav")},
    ]
    allowed, denied = mcp_call(cli, environment, {"jobs": jobs}, serve_flags=(
        "--read-root", str(source_root), "--output-root", str(output_root),
    ))
    assert "error" not in allowed and allowed["saved_project"] == str(saved), allowed
    assert peak(exported) > 0 and len(list(output_root.iterdir())) == 2
    assert "outside configured roots" in denied["error"], denied
    assert digest(source) == digest(legacy) and list(source_root.iterdir()) == [source]


def check_worker_contract(worker, legacy, folder):
    fixtures = Path(__file__).resolve().parents[1] / "testdata/project-worker/contract-v1.json"
    contract = json.loads(fixtures.read_text())
    probe = subprocess.run([worker, "--protocol-version"], capture_output=True, text=True, timeout=30)
    assert probe.returncode == 0 and probe.stdout.strip() == contract["version"], probe

    for index, fixture in enumerate(contract["requests"]):
        case = folder / f"contract-{index}"
        case.mkdir()
        shutil.copyfile(legacy, case / "source.aup3")
        (case / "request.json").write_text(json.dumps(fixture["request"]))
        result = subprocess.run(
            [worker, "request.json", "response.json"], cwd=case, capture_output=True, text=True, timeout=30,
        )
        response = case / "response.json"
        if "error" in fixture:
            assert result.returncode == 1 and fixture["error"] in result.stderr, (fixture["name"], result)
            assert not response.exists() and not (case / "snapshot.aup4").exists(), fixture["name"]
            continue
        assert result.returncode == 0, (fixture["name"], result)
        actual = json.loads(response.read_text())
        expected = fixture["response"]
        assert actual["sample_rate"] == expected["sample_rate"], actual
        assert actual["label_count"] == expected["label_count"], actual
        assert len(actual["tracks"]) == len(expected["tracks"]), actual
        for track, fields in zip(actual["tracks"], expected["tracks"]):
            assert {key: track[key] for key in fields} == fields, (fixture["name"], actual)
        assert not actual.keys() & {"input", "error", "saved_project", "exported_wav"}, actual
        if fixture["request"].get("staged_wave"):
            assert peak(case / fixture["request"]["staged_wave"]) > 0, fixture["name"]

    # Trailing whitespace is legal JSON but counts toward the request size.
    case = folder / "contract-size"
    case.mkdir()
    request = json.dumps(contract["requests"][0]["request"]).encode()
    (case / "request.json").write_bytes(request.ljust(1024 * 1024 + 1))
    result = subprocess.run(
        [worker, "request.json", "response.json"], cwd=case, capture_output=True, text=True, timeout=30,
    )
    assert result.returncode == 1 and "worker request exceeds 1 MiB" in result.stderr, result
    assert not (case / "response.json").exists(), result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--worker", type=Path, help="Use a separate development worker")
    parser.add_argument("--contract-worker", type=Path, help="Run the direct protocol checks on an extracted worker")
    parser.add_argument("--cli", type=Path, required=True)
    parser.add_argument("--legacy", type=Path, required=True)
    parser.add_argument("--modern", type=Path, required=True)
    args = parser.parse_args()
    legacy, upstream_modern = args.legacy.resolve(), args.modern.resolve()
    contract_worker = args.contract_worker or args.worker
    with tempfile.TemporaryDirectory(prefix="audacity-distribution-test-") as distribution:
        environment = {
            key: value for key, value in os.environ.items()
            if key != "AUDACITY_PROJECT_WORKER" and not key.startswith(("DYLD_", "QT_", "QML"))
        }
        environment["AUDACITY_MCP_REDUCED_DETAIL"] = "0"
        cli = args.cli.resolve()
        if args.worker:
            environment["AUDACITY_PROJECT_WORKER"] = str(args.worker.resolve())
        else:
            root = Path(distribution).resolve()
            isolated = root / "bin"
            isolated.mkdir()
            cli = isolated / cli.name
            shutil.copy2(args.cli, cli)
            temporary = root / "tmp"
            temporary.mkdir()
            environment.update(PATH="/usr/bin:/bin", TMPDIR=str(temporary))
            notices = subprocess.check_output([cli, "project-licenses"], env=environment, text=True, timeout=30)
            assert "Qt 6.10.1" in notices and "GNU GENERAL PUBLIC LICENSE" in notices
            assert list(isolated.iterdir()) == [cli]
        exercise(str(cli), environment, legacy, upstream_modern, contract_worker)
        if not args.worker:
            assert not list(temporary.glob("audacity-runtime-*")), "embedded runtime was not cleaned up"


def exercise(cli, environment, legacy, upstream_modern, contract_worker):
    original = [digest(path) for path in (legacy, upstream_modern)]
    upstream = manifest(cli, [{"input": str(upstream_modern)}], environment)
    assert len(upstream[0]["tracks"]) >= 2, upstream

    with tempfile.TemporaryDirectory(prefix="audacity-engine-test-") as directory:
        folder = Path(directory).resolve()
        if contract_worker:
            check_worker_contract(str(contract_worker.resolve()), legacy, folder)
        # Audacity's upstream fixture has silent clips. Generate an audible
        # modern project with the real writer for comparisons of the mix.
        modern = folder / "audacity-4-tone.aup4"
        converted = manifest(cli, [{
            "input": str(legacy), "output_project": str(modern),
            "edits": [{"track": 0, "name": "Converted by CLI", "pan": 0.25}],
        }], environment)
        assert converted[0]["saved_project"] == str(modern)
        inputs = [legacy, modern]
        modern_digest = digest(modern)
        loaded = manifest(cli, [{"input": str(path)} for path in inputs], environment)
        assert loaded[1]["tracks"][0]["name"] == "Converted by CLI", loaded
        assert math.isclose(loaded[1]["tracks"][0]["pan"], 0.25), loaded
        assert all(job["tracks"] and job["sample_rate"] > 0 for job in loaded), loaded

        references = [
            {"input": str(source), "output_wav": str(folder / f"reference-{index}.wav")}
            for index, source in enumerate(inputs)
        ]
        originals = manifest(cli, references, environment)
        jobs = []
        for index, source in enumerate(inputs):
            edits = [
                {"track": track["index"], "name": f"Headless {index}-{track['index']}", "gain_db": -12}
                for track in loaded[index]["tracks"]
            ]
            if index == 0:
                track = loaded[index]["tracks"][0]
                assert track["clip_count"] == 1, track
                edits[0]["split_at_seconds"] = (track["start_seconds"] + track["end_seconds"]) / 2
            jobs.append({
                "input": str(source), "edits": edits,
                "output_project": str(folder / f"edited-{index}.aup4"),
                "output_wav": str(folder / f"edited-{index}.wav"),
            })
        edited = mcp_call(cli, environment, {"workers": 2, "jobs": jobs}, expect_export_progress=True)
        assert len(edited) == 2
        for first, job, returned in zip(originals, jobs, edited):
            assert "error" not in returned, returned
            assert returned["saved_project"] == job["output_project"]
            assert returned["exported_wav"] == job["output_wav"]
            before = peak(first["exported_wav"])
            after = peak(returned["exported_wav"])
            assert 0 < after < before * 0.6, (before, after)
        assert edited[0]["tracks"][0]["clip_count"] == 2
        saved = manifest(cli, [{"input": record["saved_project"]} for record in edited], environment)
        for index, record in enumerate(saved):
            assert record["tracks"][0]["name"] == f"Headless {index}-0", record
            assert math.isclose(record["tracks"][0]["gain_linear"], 10 ** (-12 / 20), rel_tol=1e-5), record
            assert record["tracks"][0]["clip_count"] == edited[index]["tracks"][0]["clip_count"], record
            assert record["label_count"] == loaded[index]["label_count"], record

        split = Path(edited[0]["saved_project"])
        split_digest = digest(split)
        muted_project = folder / "muted.aup4"
        muted = mcp_call(cli, environment, {"jobs": [
            {"input": str(split), "output_project": str(muted_project),
             "output_wav": str(folder / "muted-mono.wav"), "edits": [{"track": 0, "mute": True}]},
            {"input": str(modern), "output_wav": str(folder / "muted-stereo.wav"),
             "edits": [{"track": 0, "mute": True}]},
        ]})
        assert len(muted) == 2, muted
        for result, reference in zip(muted, (edited[0], originals[1])):
            assert "error" not in result, result
            assert_silence(result["exported_wav"], reference["exported_wav"])
        muted_digest = digest(muted_project)
        reexported = mcp_call(cli, environment, {"jobs": [
            {"input": str(muted_project), "output_wav": str(folder / "muted-reexport.wav")},
        ]})[0]
        assert "error" not in reexported, reexported
        assert reexported["tracks"] == [{**saved[0]["tracks"][0], "mute": True}], reexported
        assert_silence(reexported["exported_wav"], edited[0]["exported_wav"])
        assert digest(split) == split_digest
        assert digest(muted_project) == muted_digest

        # Ancillary SQLite WAL files can appear during read-only access. The
        # input project bytes must stay identical after the workers shut down.
        assert [digest(path) for path in (legacy, upstream_modern)] == original
        assert digest(modern) == modern_digest
        check_project_failures(cli, environment, legacy, modern, Path(originals[0]["exported_wav"]), folder)
        check_scoped_projects(cli, environment, legacy, folder)
        check_edit_boundaries(cli, environment, legacy, loaded[0]["tracks"], folder)
        check_live_wal(cli, environment, legacy, originals[0]["exported_wav"], folder)
        check_realtime_effects(cli, environment, legacy, originals[0]["exported_wav"], folder)
        check_clip_intervals(cli, environment, legacy, folder)
        print("Headless CLI and MCP opened, edited, saved, exported and reopened Audacity 3 and 4 projects.")
        print("Mixed CLI and MCP batches isolated rejected edits and preserved exact gain and pan limits.")
        print("Invalid projects and unsafe destinations produced structured failed outcomes without overwriting files.")
        print("Parallel snapshots included committed WAL changes and preserved the source database.")
        print("Realtime track and master effects rendered to WAV and survived project save and reopen.")
        print("Inspection returned bounded clip intervals and eligibility consistent with save and export.")


if __name__ == "__main__":
    main()
