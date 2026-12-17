"""Exercise the real Audacity project worker through CLI JSON and MCP stdio."""

import argparse
from contextlib import closing
import hashlib
import json
import math
import os
from pathlib import Path
import select
import shutil
import sqlite3
import struct
import subprocess
import tempfile
import wave


def manifest(cli, jobs, environment):
    run = subprocess.run(
        [cli, "projects", "-"],
        input=json.dumps({"workers": 2, "jobs": jobs}),
        capture_output=True,
        text=True,
        timeout=90,
        env=environment,
    )
    reply = json.loads(run.stdout)
    assert run.returncode == 0, (run.stderr, reply)
    assert not any("error" in job for job in reply["jobs"]), reply
    return reply["jobs"]


def mcp_call(cli, environment, arguments, tool="audacity_process_projects"):
    with subprocess.Popen(
        [cli, "serve", "--enable-writes"],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        env=environment,
    ) as process:
        def send(method, params=None, request_id=None):
            data = {"jsonrpc": "2.0", "method": method}
            if params is not None:
                data["params"] = params
            if request_id is not None:
                data["id"] = request_id
            process.stdin.write(json.dumps(data).encode() + b"\n")
            process.stdin.flush()
            if request_id is None:
                return None
            assert select.select([process.stdout], [], [], 90)[0], method
            response = json.loads(process.stdout.readline())
            assert response["id"] == request_id, response
            assert "result" in response, response
            return response["result"]

        try:
            send("initialize", {
                "protocolVersion": "2025-11-25", "capabilities": {},
                "clientInfo": {"name": "project-engine-ci", "version": "1"},
            }, 1)
            send("notifications/initialized")
            result = send("tools/call", {
                "name": tool, "arguments": arguments,
            }, 2)
            assert not result.get("isError"), result
            return result["structuredContent"]["jobs"]
        finally:
            process.stdin.close()
            process.wait(timeout=10)


def peak(path):
    with wave.open(str(path), "rb") as stream:
        assert stream.getsampwidth() == 2
        assert stream.getnframes() > 0
        return max(abs(sample) for (sample,) in struct.iter_unpack("<h", stream.readframes(stream.getnframes())))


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
    split, in_gap, on_edge = mcp_call(cli, environment, {"jobs": [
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
        assert "split position must be inside an audio clip" in job["error"], job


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
        for operation in ("save_project", "export_wav"):
            eligibility = inspection["eligibility"][operation]
            assert not eligibility["supported"], inspection
            assert eligibility["reason"] == f"unavailable_{scope}_realtime_effect", inspection
            assert unavailable in eligibility["message"], inspection
    assert inspections[2]["eligibility"] == {
        "save_project": {"supported": True}, "export_wav": {"supported": True},
    }, inspections[2]

    missing_wav = folder / "unavailable.wav"
    missing_save = folder / "unavailable.aup4"
    missing_track_wav = folder / "unavailable-track.wav"
    results = mcp_call(cli, environment, {"jobs": [
        {"input": str(missing_master), "output_wav": str(missing_wav)},
        {"input": jobs[-1]["input"], "output_project": str(missing_save)},
        {"input": str(missing_track), "output_wav": str(missing_track_wav)},
    ]})
    assert "unavailable realtime effect on master" in results[0]["error"], results
    assert "unavailable realtime effect on master" in results[1]["error"], results
    assert "unavailable realtime effect on track" in results[2]["error"], results
    assert not any(path.exists() for path in (missing_wav, missing_save, missing_track_wav))

    muted = manifest(cli, [{
        "input": str(missing_track), "output_wav": str(folder / "realtime-muted.wav"),
        "edits": [{"track": 0, "mute": True}],
    }], environment)[0]
    assert Path(muted["exported_wav"]).is_file(), muted
    assert muted["eligibility"]["export_wav"] == {"supported": True}, muted
    assert muted["eligibility"]["save_project"]["reason"] == "unavailable_track_realtime_effect", muted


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


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--worker", type=Path, required=True)
    parser.add_argument("--cli", type=Path, required=True)
    parser.add_argument("--legacy", type=Path, required=True)
    parser.add_argument("--modern", type=Path, required=True)
    args = parser.parse_args()
    cli = str(args.cli.resolve())
    environment = dict(os.environ, AUDACITY_PROJECT_WORKER=str(args.worker.resolve()))
    legacy, upstream_modern = args.legacy.resolve(), args.modern.resolve()
    original = [digest(path) for path in (legacy, upstream_modern)]
    upstream = manifest(cli, [{"input": str(upstream_modern)}], environment)
    assert len(upstream[0]["tracks"]) >= 2, upstream

    with tempfile.TemporaryDirectory(prefix="audacity-engine-test-") as directory:
        folder = Path(directory)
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
        edited = mcp_call(cli, environment, {"workers": 2, "jobs": jobs})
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

        # Ancillary SQLite WAL files can appear during read-only access. The
        # input project bytes must stay identical after the workers shut down.
        assert [digest(path) for path in (legacy, upstream_modern)] == original
        assert digest(modern) == modern_digest
        check_live_wal(cli, environment, legacy, originals[0]["exported_wav"], folder)
        check_realtime_effects(cli, environment, legacy, originals[0]["exported_wav"], folder)
        check_clip_intervals(cli, environment, legacy, folder)
        print("Headless CLI and MCP opened, edited, saved, exported and reopened Audacity 3 and 4 projects.")
        print("Parallel snapshots included committed WAL changes and preserved the source database.")
        print("Realtime track and master effects rendered to WAV and survived project save and reopen.")
        print("Inspection returned bounded clip intervals and eligibility consistent with save and export.")


if __name__ == "__main__":
    main()
