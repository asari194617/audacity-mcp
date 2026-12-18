"""Check native stem alignment, track isolation, publication and cancellation."""

from contextlib import closing
import hashlib
import json
import math
from pathlib import Path
import shutil
import sqlite3
import struct
import subprocess
import time
import wave

from e2e_support import cli_call
from mcp_test_client import mcp_client
from project_fixtures import add_clip_tracks, add_realtime_effects


def solo_last_track(source):
    # Append the "solo" field to tone.aup3's legacy binary XML dictionary.
    with closing(sqlite3.connect(source)) as database:
        dictionary, doc = database.execute("SELECT dict, doc FROM project").fetchone()
        solo = "solo".encode("utf-32le")
        dictionary += struct.pack("<BHH", 15, 17, len(solo)) + solo
        offset = doc.rindex(struct.pack("<BH", 1, 4)) + 3
        doc = doc[:offset] + struct.pack("<BHi", 4, 17, 1) + doc[offset:]
        database.execute("UPDATE project SET dict = ?, doc = ?", (dictionary, doc))
        database.commit()


def samples(path, channels, frames):
    with wave.open(str(path), "rb") as stream:
        assert (stream.getnchannels(), stream.getframerate(), stream.getsampwidth()) == (channels, 44100, 2), path
        assert stream.getnframes() == frames, (path, stream.getnframes())
        data = stream.readframes(frames)
        return struct.unpack(f"<{channels * frames}h", data)


def check_stems(cli, environment, legacy, reference, folder):
    source = folder / "stem-source.aup3"
    saved = folder / "stem-project.aup4"
    mixed = folder / "stem-mix.wav"
    add_clip_tracks(legacy, source, [(0,), (0.5,), (0.75,)])
    solo_last_track(source)
    prepare = {"input": str(source), "output_project": str(saved), "edits": [
        {"track": 0, "pan": -1}, {"track": 1, "gain_db": -6, "pan": 1, "mute": True},
    ]}
    cli_call(cli, "projects", "-", stdin=json.dumps({"jobs": [prepare]}), environment=environment)
    original = hashlib.sha256(saved.read_bytes()).digest()
    inspect = {"input": str(saved), "output_wav": str(mixed)}
    result = cli_call(cli, "projects", "-", stdin=json.dumps({"jobs": [inspect]}), environment=environment)
    tracks = result["jobs"][0]["tracks"]
    assert tracks[1]["mute"] and len({track["name"] for track in tracks}) == 1, tracks

    # Only the final track enters the saved mix. Each stem must ignore solo and
    # mute, retain the clip's exact sample offset and keep the unselected end.
    tone = samples(reference, 1, 11025)

    def check_audio(path, start, left, right):
        actual = samples(path, 2, 44100)
        expected = [0] * len(actual)
        for i, value in enumerate(tone, start):
            expected[2 * i:2 * i + 2] = [value * left, value * right]
        # Allow for independent PCM dithering, including in silent regions.
        assert max(abs(a - b) for a, b in zip(actual, expected)) < 32, path

    check_audio(mixed, 33075, 1, 1)
    paths = [folder / f"stem-{track}.wav" for track in range(3)]
    paths[0].write_bytes(b"existing output")
    stems = [{"track": i, "output_wav": str(paths[i])} for i in (1, 0)]
    batch = {"input": str(saved), "stems": stems}
    result = cli_call(cli, "stems", "-", stdin=json.dumps(batch), environment=environment, status=1)
    assert result["status"] == "partial", result
    assert (result["sample_rate"], result["frames"], result["channels"]) == (44100, 44100, 2), result
    first, second = result["jobs"]
    assert first["track"] == 1 and first["published"] == {"wav": str(paths[1])}, result
    assert second["track"] == 0 and second["error_code"] == "output_exists" and second["published"] == {}, result
    assert paths[0].read_bytes() == b"existing output"
    check_audio(paths[1], 22050, 0, 10 ** (-6 / 20))

    # Retry only the unpublished stem, retaining the duration and layout.
    updates = []
    scoped = folder / "stem-scoped.aup4"
    shutil.copyfile(saved, scoped)
    reduced = dict(environment, AUDACITY_MCP_REDUCED_DETAIL="1")
    batch = {"input": str(scoped), "stems": [{"track": 0, "output_wav": str(paths[2])}]}
    with mcp_client(cli, reduced, "--enable-file-output", "--read-root", str(folder), "--output-root", str(folder),
                    name="stem-retry", timeout=90) as client:
        reply = client.call("audacity_export_stems", batch, progress_token="stems", on_progress=updates.append)
        assert not reply.get("isError") and reply["structuredContent"]["status"] == "succeeded", reply
        assert reply["structuredContent"]["jobs"][0]["wav_exported"] and str(folder) not in json.dumps(reply), reply
        assert updates[0]["progress"] == 0 and updates[-1]["progress"] == 1, updates
    check_audio(paths[2], 0, 1, 0)
    assert hashlib.sha256(saved.read_bytes()).digest() == original

    effect = "Effect_Audacity_Audacity_Bass and Treble_Built-in Effect: Bass and Treble"
    chain = effect, True, True, [("Bass", "0"), ("Treble", "0"), ("Gain", "-6"), ("Link Sliders", "0")]
    processed = folder / "stem-effects.aup3"
    add_realtime_effects(legacy, processed, track=chain, master=chain)
    output = folder / "stem-effects.wav"
    batch = {"input": str(processed), "stems": [{"track": 0, "output_wav": str(output)}]}
    cli_call(cli, "stems", "-", stdin=json.dumps(batch), environment=environment)
    assert math.isclose(max(samples(output, 1, 11025)) / max(tone), 10 ** (-12 / 20), abs_tol=0.002)

    # A mixer using truncation would emit 11031 frames for this endpoint
    # because (11032 / 44100) * 44100 is just below the integer 11032.
    offset = folder / "stem-offset.aup3"
    add_clip_tracks(legacy, offset, [(7 / 44100,)])
    output = folder / "stem-offset.wav"
    batch = {"input": str(offset), "stems": [{"track": 0, "output_wav": str(output)}]}
    cli_call(cli, "stems", "-", stdin=json.dumps(batch), environment=environment)
    actual = samples(output, 1, 11032)
    assert max(abs(a - b) for a, b in zip(actual[7:], tone)) < 32

    check_cancel(cli, environment, legacy, folder)


def check_cancel(cli, environment, legacy, folder):
    source = folder / "stem-cancel.aup3"
    add_clip_tracks(legacy, source, [(0,)] * 12)
    outputs = [folder / f"cancel-{i}.wav" for i in range(12)]
    batch = {"input": str(source), "workers": 1, "stems": [
        {"track": i, "output_wav": str(path)} for i, path in enumerate(outputs)
    ]}
    manifest = folder / "stem-cancel.json"
    manifest.write_text(json.dumps(batch))
    with subprocess.Popen([cli, "stems", manifest], env=environment, stdout=subprocess.PIPE, text=True) as process:
        deadline = time.monotonic() + 90
        while not outputs[0].exists() and process.poll() is None and time.monotonic() < deadline:
            time.sleep(0.002)
        process.terminate()
        try:
            stdout, _ = process.communicate(timeout=30)
        except subprocess.TimeoutExpired:
            process.kill()
            raise
        result = json.loads(stdout)
        assert process.returncode == 1 and result["status"] == "partial", result
    assert outputs[0].exists() and not outputs[-1].exists(), result
    assert len(result["jobs"]) == len(outputs)
    for job, path in zip(result["jobs"], outputs):
        if path.exists():
            assert job["status"] == "succeeded" and job["published"] == {"wav": str(path)}, job
        else:
            assert job["status"] == "canceled" and job["published"] == {}, job
    assert not list(folder.glob(".audacity-project-*"))
