"""Exercise CLI validation and compare headless WAV and project jobs through CLI and MCP."""

import argparse
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing
import json
import math
import os
from pathlib import Path
import select
import signal
import sqlite3
import struct
import subprocess
import tempfile
import time
import wave

from e2e_support import cli_call
from mcp_test_client import mcp_client


BATCH = "audacity_process_batch"


def check_cli_errors(cli):
    for command, error in [
        ([], "Usage:"),
        (["unknown"], "unknown command"),
        (["serve"], "unknown command"),
        (["status"], "unknown command"),
        (["menu"], "unknown command"),
        (["invoke"], "unknown command"),
    ]:
        cli_call(cli, *command, status=2, error=error, json_output=False)

    cli_call(Path(cli).with_name("audacity-mcp"), "--unknown", status=2,
             error="flag provided but not defined", json_output=False)
    cli_call(Path(cli).with_name("audacity-mcp"), "--enable-desktop-writes", status=2,
             error="flag provided but not defined", json_output=False)

    for manifest, message in [
        ("{", "invalid manifest"),
        ('{"jobs":[],"typo":1}', "unknown field"),
        ("{} {}", "one JSON object"),
        (" " * ((1 << 20) + 1), "exceeds 1 MiB"),
        ('{"jobs":[]}', "provide 1–256 jobs"),
    ]:
        result = cli_call(cli, "batch", "-", stdin=manifest, status=2)
        assert result["status"] == "invalid" and result["error_code"] == "invalid_batch", result
        assert message in result["error"] and result["jobs"] == [], result


def check_manifest_cancellation(cli, command, interrupt):
    read_fd, write_fd = os.pipe()
    with os.fdopen(read_fd, "rb") as reader, os.fdopen(write_fd, "wb") as writer:
        with subprocess.Popen(
            [cli, command, "-"], stdin=reader, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
        ) as process:
            try:
                writer.write(b'{"jobs":[')
                writer.flush()
                # Wait for the CLI to consume the prefix before signaling it.
                deadline = time.monotonic() + 10
                while select.select([reader], [], [], 0)[0]:
                    if process.poll() is not None or time.monotonic() >= deadline:
                        raise AssertionError(("CLI did not read the manifest prefix", command, interrupt))
                    time.sleep(0.01)
                process.send_signal(interrupt)
                stdout, stderr = process.communicate(timeout=5)
            finally:
                if process.poll() is None:
                    process.kill()
            assert process.returncode == 1 and not stderr, (command, interrupt, process.returncode, stdout, stderr)
            result = json.loads(stdout)
            assert result["status"] == result["error_code"] == "canceled", result
            assert result["jobs"] == [] and result["error"], result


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
        ({"input": str(folder / "missing.wav")}, "input_not_found"),
        ({"input": str(corrupt)}, "invalid_wav"),
        ({"start_seconds": 0.09, "end_seconds": 0.01}, "invalid_job"),
        ({"effects": [{"type": "unknown"}]}, "invalid_job"),
        ({"output": str(existing)}, "output_exists"),
    ]
    environment = dict(os.environ, AUDACITY_MCP_REDUCED_DETAIL="0")
    with mcp_client(cli, environment, "--enable-file-output", name="wav-e2e") as client:
        assert client.send("unknown/method", error_code=-32601)
        assert client.send("ping") == {}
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
                reply = client.call(BATCH, manifest)
                assert not reply.get("isError"), reply
                result = reply["structuredContent"]
            assert result["status"] == "partial", result
            results = result["jobs"]
            assert [r["requested"]["wav"] for r in results] == [j["output"] for j in jobs], result
            success = results.pop(1)
            assert success["status"] == "succeeded" and success["published"] == {"wav": str(output)}, success
            assert (success["frames"], success["channels"], success["sample_rate"]) == (400, 1, 8000), success
            for failed, (_, code) in zip(results, broken):
                assert failed["status"] == "failed" and failed["error_code"] == code, failed
                assert not failed["published"], failed
                path = Path(failed["requested"]["wav"])
                if path != existing:
                    assert not path.exists(), failed
            rendered.append(output.read_bytes())

        assert rendered[0] == rendered[1], "CLI and MCP rendered different WAV data"
        samples = struct.unpack("<400f", rendered[0][-1600:])
        assert 0.001 < max(map(abs, samples[100:])) < 0.1, "low-pass did not attenuate the tone"
        clean = folder / "cli-success.wav"
        result = cli_call(cli, "batch", "-", stdin=json.dumps({"jobs": [dict(valid, output=str(clean))]}))
        assert result["status"] == "succeeded" and clean.read_bytes() == rendered[0], result
        repeated = cli_call(cli, "batch", "-", stdin=json.dumps({"jobs": [job]}), status=1)
        assert repeated["jobs"][0]["error_code"] == "output_exists" and output.read_bytes() == rendered[-1], repeated

        duplicate = {"jobs": [job, job]}
        result = cli_call(cli, "batch", "-", stdin=json.dumps(duplicate), status=2)
        assert result["error_code"] == "invalid_batch", result
        reply = client.call(BATCH, duplicate)
        assert reply.get("isError") and reply["structuredContent"]["error_code"] == "invalid_batch", reply

        collision = {"jobs": [dict(valid, output=str(folder / "collision.wav"))]}
        with ThreadPoolExecutor(max_workers=2) as pool:
            def run_collision():
                with mcp_client(cli, environment, "--enable-file-output", name="wav-collision") as session:
                    return session.call(BATCH, collision)["structuredContent"]["jobs"][0]

            contenders = [pool.submit(run_collision) for _ in range(2)]
            results = [contender.result() for contender in contenders]
        assert sorted(result["status"] for result in results) == ["failed", "succeeded"], results
        assert any(result.get("error_code") == "output_exists" for result in results), results
        assert (folder / "collision.wav").read_bytes() == rendered[0]
    assert existing.read_bytes() == sentinel and source.read_bytes() == original


def check_project_destinations(cli, folder):
    # Keep a committed WAL from a different version of the same database.
    seed = folder / "seed.aup4"
    with closing(sqlite3.connect(seed)) as db:
        db.executescript("PRAGMA journal_mode=WAL; CREATE TABLE project(value); INSERT INTO project VALUES ('new');")
    fresh = seed.read_bytes()
    with closing(sqlite3.connect(seed)) as db:
        db.executescript("UPDATE project SET value = 'old';")
        old_wal = (folder / "seed.aup4-wal").read_bytes()

    # The worker stages a closed database and simulates a competing writer
    # before returning, without relying on timing or the native runtime.
    worker = folder / "worker"
    worker.write_text("""#!/usr/bin/env python3
import json, shutil, sys
from pathlib import Path

if sys.argv[1] == "--protocol-version":
    print(1)
    sys.exit()
request = json.loads(Path(sys.argv[1]).read_text())
source = Path(request["input"])
source.with_suffix(".started").touch()
shutil.copyfile(source, request["staged_project"])
if source.stem == "late":
    source.with_suffix(".aup4-wal").write_bytes(b"other writer")
Path(sys.argv[2]).write_text('{"sample_rate":48000,"tracks":[]}')
""")
    worker.chmod(0o700)
    environment = dict(os.environ, AUDACITY_PROJECT_WORKER=str(worker), AUDACITY_MCP_REDUCED_DETAIL="0")
    conflicts = {
        "existing": ("", b"existing project"), "wal": ("-wal", old_wal), "shm": ("-shm", b""),
        "journal": ("-journal", b"old journal"), "late": ("-wal", b"other writer"),
    }
    with mcp_client(cli, environment, "--enable-file-output", name="project-outputs") as client:
        for entry_point in ("cli", "mcp"):
            directory = folder / entry_point
            directory.mkdir()
            jobs = []
            for name in [*conflicts, "clean"]:
                source = directory / f"{name}.aup3"
                source.write_bytes(fresh)
                output = source.with_suffix(".aup4")
                jobs.append({"input": str(source), "output_project": str(output)})
                if name in conflicts and name != "late":
                    suffix, contents = conflicts[name]
                    Path(str(output) + suffix).write_bytes(contents)
            manifest = {"jobs": jobs}
            if entry_point == "cli":
                result = cli_call(cli, "projects", "-", stdin=json.dumps(manifest), environment=environment, status=1)
            else:
                reply = client.call("audacity_process_projects", manifest)
                assert not reply.get("isError"), reply
                result = reply["structuredContent"]
            assert result["status"] == "partial" and len(result["jobs"]) == len(jobs), result
            for job, (name, (suffix, contents)) in zip(result["jobs"], conflicts.items()):
                output = directory / f"{name}.aup4"
                assert job["requested"] == {"project": str(output)}, job
                assert job["status"] == "failed" and job["error_code"] == "output_exists", job
                assert job["published"] == {} and "saved_project" not in job, job
                assert output.with_suffix(".started").exists() == (name == "late"), job
                assert Path(str(output) + suffix).read_bytes() == contents, job
                assert output.exists() == (name == "existing"), job
            clean = directory / "clean.aup4"
            saved = result["jobs"][-1]
            assert saved["status"] == "succeeded" and saved["published"] == {"project": str(clean)}, saved
            with closing(sqlite3.connect(clean)) as db:
                assert db.execute("SELECT value FROM project").fetchone() == ("new",)
            assert not list(directory.glob(".audacity-project-*"))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cli", required=True, type=Path)
    cli = str(parser.parse_args().cli.resolve())
    check_cli_errors(cli)
    for command in ("batch", "projects", "stems"):
        for interrupt in (signal.SIGINT, signal.SIGTERM):
            check_manifest_cancellation(cli, command, interrupt)
    with tempfile.TemporaryDirectory(prefix="audacity-cli-mcp-") as directory:
        check_wav_batch(cli, Path(directory).resolve())
        check_project_destinations(cli, Path(directory).resolve())
    print("CLI cancellation, CLI/MCP WAV parity, partial failures, collisions and project sidecar checks passed.")


if __name__ == "__main__":
    main()
