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


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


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

        # Ancillary SQLite WAL files can appear during read-only access. The
        # input project bytes must stay identical after the workers shut down.
        assert [digest(path) for path in (legacy, upstream_modern)] == original
        assert digest(modern) == modern_digest
        check_live_wal(cli, environment, legacy, originals[0]["exported_wav"], folder)
        print("Headless CLI and MCP opened, edited, saved, exported and reopened Audacity 3 and 4 projects.")
        print("Parallel snapshots included committed WAL changes and preserved the source database.")


if __name__ == "__main__":
    main()
