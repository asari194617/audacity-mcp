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


def manifest(cli, jobs, environment, *, expected_exit=0):
    run = subprocess.run(
        [cli, "projects", "-"],
        input=json.dumps({"workers": 2, "jobs": jobs}),
        capture_output=True,
        text=True,
        timeout=90,
        env=environment,
    )
    reply = json.loads(run.stdout)
    assert run.returncode == expected_exit, (run.returncode, run.stderr, reply)
    if expected_exit == 0:
        assert not any("error" in job for job in reply["jobs"]), reply
    return reply["jobs"]


def mcp_call(cli, environment, arguments):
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
                "name": "audacity_process_projects", "arguments": arguments,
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


def assert_silence(output, reference):
    with wave.open(str(output), "rb") as actual, wave.open(str(reference), "rb") as audible:
        assert actual.getparams() == audible.getparams(), (actual.getparams(), audible.getparams())
        frames = actual.readframes(actual.getnframes())
        assert len(frames) == actual.getnframes() * actual.getnchannels() * actual.getsampwidth()
        assert not any(frames), output


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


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
    for result, (_, _, _, expected) in zip(manifest(cli, jobs, environment), variants):
        assert math.isclose(peak(result["exported_wav"]) / reference_peak, expected, abs_tol=0.002), result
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

    missing = folder / "realtime-unavailable.aup3"
    add_realtime_effects(legacy, missing, master=(unavailable, True, True))
    missing_wav = folder / "unavailable.wav"
    missing_save = folder / "unavailable.aup4"
    results = mcp_call(cli, environment, {"jobs": [
        {"input": str(missing), "output_wav": str(missing_wav)},
        {"input": jobs[-1]["input"], "output_project": str(missing_save)},
    ]})
    assert "unavailable realtime effect on master" in results[0]["error"], results
    assert "unavailable realtime effect on master" in results[1]["error"], results
    assert not missing_wav.exists() and not missing_save.exists()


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
            results = manifest(cli, jobs, environment, expected_exit=1)
        else:
            results = mcp_call(cli, environment, {"workers": 2, "jobs": jobs})

        assert len(results) == len(cases), results
        saved = []
        for result, job, (name, edit, expected_error) in zip(results, jobs, cases):
            assert result["input"] == str(source), result
            if expected_error is not None:
                assert expected_error in result.get("error", ""), (name, result)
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


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--worker", type=Path, help="Use a separate development worker")
    parser.add_argument("--cli", type=Path, required=True)
    parser.add_argument("--legacy", type=Path, required=True)
    parser.add_argument("--modern", type=Path, required=True)
    args = parser.parse_args()
    legacy, upstream_modern = args.legacy.resolve(), args.modern.resolve()
    with tempfile.TemporaryDirectory(prefix="audacity-distribution-test-") as distribution:
        environment = {
            key: value for key, value in os.environ.items()
            if key != "AUDACITY_PROJECT_WORKER" and not key.startswith(("DYLD_", "QT_", "QML"))
        }
        cli = args.cli.resolve()
        if args.worker:
            environment["AUDACITY_PROJECT_WORKER"] = str(args.worker.resolve())
        else:
            root = Path(distribution)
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
        exercise(str(cli), environment, legacy, upstream_modern)
        if not args.worker:
            assert not list(temporary.glob("audacity-runtime-*")), "embedded runtime was not cleaned up"


def exercise(cli, environment, legacy, upstream_modern):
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
        check_edit_boundaries(cli, environment, legacy, loaded[0]["tracks"], folder)
        check_live_wal(cli, environment, legacy, originals[0]["exported_wav"], folder)
        check_realtime_effects(cli, environment, legacy, originals[0]["exported_wav"], folder)
        print("Headless CLI and MCP opened, edited, saved, exported and reopened Audacity 3 and 4 projects.")
        print("Mixed CLI and MCP batches isolated rejected edits and preserved exact gain and pan limits.")
        print("Parallel snapshots included committed WAL changes and preserved the source database.")
        print("Realtime track and master effects rendered to WAV and survived project save and reopen.")


if __name__ == "__main__":
    main()
