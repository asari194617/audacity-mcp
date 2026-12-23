"""Verify Audacity clip pitch and tempo using the analytical 440 Hz fixture."""

from contextlib import closing
import json
import math
from pathlib import Path
import shutil
import sqlite3
import struct
import wave

from e2e_support import cli_call
from mcp_test_client import mcp_client
from project_fixtures import add_clip_tracks


def make_stereo_tone(source, destination):
    """Create a linked stereo AUP3 track with aligned synthetic tone channels."""
    shutil.copyfile(source, destination)
    with closing(sqlite3.connect(destination)) as database:
        (doc,) = database.execute("SELECT doc FROM project").fetchone()
        # The fixture stores wavetrack=4, channel=7 and linked=8 as field IDs.
        begin = doc.index(struct.pack("<BH", 1, 4))
        end = doc.index(struct.pack("<BH", 2, 4), begin) + 3
        mono = doc[begin:end]
        left_channel = struct.pack("<BHi", 4, 7, 0)
        unlinked = struct.pack("<BHi", 4, 8, 0)
        assert mono.count(left_channel) == mono.count(unlinked) == 1
        left = mono.replace(unlinked, struct.pack("<BHi", 4, 8, 3))
        right = mono.replace(left_channel, struct.pack("<BHi", 4, 7, 1))
        database.execute("UPDATE project SET doc=?", (doc[:begin] + left + right + doc[end:],))
        database.commit()


def check_tone(path, duration, frequency, channels):
    with wave.open(str(path), "rb") as stream:
        assert stream.getnchannels() == channels, path
        assert stream.getsampwidth() == 2, path
        rate = stream.getframerate()
        frames = stream.getnframes()
        assert abs(frames - round(rate * duration)) <= 2, (path, frames, duration)
        samples = [sample for (sample,) in struct.iter_unpack("<h", stream.readframes(frames))]
    if channels == 2:
        # The two fixture channels are identical. Allow the independent PCM
        # exporter dither while checking phase-coherent stretch across channels.
        difference = sum(abs(left - right) for left, right in zip(samples[::2], samples[1::2])) / frames
        assert difference < 5, (path, difference)
    # Analyze the center of the clip to avoid stretch-filter onset/end transients.
    for channel in range(channels):
        center = samples[channel::channels][frames // 4:3 * frames // 4]
        crossings = [i for i, (left, right) in enumerate(zip(center, center[1:])) if left < 0 <= right]
        assert len(crossings) >= 2 and max(abs(sample) for sample in center) >= 100, (path, channel)
        measured = (len(crossings) - 1) * rate / (crossings[-1] - crossings[0])
        assert math.isclose(frequency, measured, rel_tol=0.05), (path, channel, measured, frequency)


def check_clip_pitch(cli, environment, source, folder):
    plans = [
        ("pitch", {"pitch_semitones": 12}, 0.25, 880, 12, 1, 1),
        ("tempo", {"tempo_ratio": 0.5}, 0.5, 440, 0, 2, 1),
        ("speed", {"speed_ratio": 2}, 0.125, 880, 12, 0.5, 2),
    ]
    stereo = folder / "clip-pitch-stereo.aup3"
    make_stereo_tone(source, stereo)
    jobs = []
    for name, settings, *_, channels in plans:
        edit = {"track": 0, "clip_pitch": {"index": 0, **settings}}
        jobs.append({"input": str(stereo if channels == 2 else source), "output_project": str(folder / f"clip-{name}.aup4"),
                     "output_wav": str(folder / f"clip-{name}.wav"), "edits": [edit],
                     "include_clip_intervals": True})
    dry_run = cli_call(cli, "projects", "-", stdin=json.dumps({"dry_run": True, "jobs": jobs}),
                       environment=environment)
    assert all(job["status"] == "succeeded" and job["published"] == {} for job in dry_run["jobs"]), dry_run
    assert not any(Path(job["output_project"]).exists() for job in jobs), jobs

    with mcp_client(cli, environment, "--enable-file-output", name="clip-pitch-test", timeout=90) as client:
        reply = client.call("audacity_process_projects", {"jobs": jobs})
        assert not reply.get("isError", False), reply
        result = reply["structuredContent"]["jobs"]
    for job, returned, (name, _, duration, frequency, pitch, stretch, channels) in zip(jobs, result, plans):
        assert returned["status"] == "succeeded" and returned["tracks"][0]["channels"] == channels, returned
        interval = returned["tracks"][0]["clip_intervals"][0]
        assert math.isclose(interval["end_seconds"] - interval["start_seconds"], duration,
                            abs_tol=1 / returned["sample_rate"]), interval
        assert interval.get("pitch_semitones", 0) == pitch and interval.get("stretch_ratio", 1) == stretch, interval
        check_tone(job["output_wav"], duration, frequency, channels)
        reopened = folder / f"clip-{name}-reopened.wav"
        reopened_job = {"input": job["output_project"], "output_wav": str(reopened), "include_clip_details": True}
        result = cli_call(cli, "projects", "-", stdin=json.dumps({"jobs": [reopened_job]}), environment=environment)
        again = result["jobs"][0]["tracks"][0]["clip_intervals"][0]
        assert again["index"] == 0 and again["clip_id"], again
        # Other inspection fields (such as snapshot-local clip identifiers) may vary.
        for field in ("start_seconds", "end_seconds", "pitch_semitones", "stretch_ratio"):
            assert interval.get(field) == again.get(field), (interval, again)
        check_tone(reopened, duration, frequency, channels)

    crowded = folder / "clip-pitch-crowded.aup3"
    add_clip_tracks(source, crowded, [(0.0, 0.3)])
    for name, settings in [("overlap", {"index": 0, "tempo_ratio": 0.5}),
                           ("missing", {"index": 4, "pitch_semitones": 2})]:
        path = folder / f"clip-pitch-{name}.aup4"
        job = {"input": str(crowded), "output_project": str(path), "edits": [{"track": 0, "clip_pitch": settings}]}
        result = cli_call(cli, "projects", "-", stdin=json.dumps({"jobs": [job]}), environment=environment, status=1)
        failed = result["jobs"][0]
        assert failed["error_code"] == "invalid_clip_pitch" and failed["edit_index"] == 0, failed
        assert failed["published"] == {} and not path.exists(), failed

    shortened = folder / "clip-pitch-shortened.aup4"
    job = {"input": str(crowded), "output_project": str(shortened), "include_clip_intervals": True,
           "edits": [{"track": 0, "clip_pitch": {"index": 0, "tempo_ratio": 2}}]}
    result = cli_call(cli, "projects", "-", stdin=json.dumps({"jobs": [job]}), environment=environment)
    intervals = result["jobs"][0]["tracks"][0]["clip_intervals"]
    assert math.isclose(intervals[0]["end_seconds"], 0.125, abs_tol=1 / 44100), intervals
    assert math.isclose(intervals[1]["start_seconds"], 0.3, abs_tol=1 / 44100), intervals
    assert math.isclose(intervals[1]["end_seconds"], 0.55, abs_tol=1 / 44100), intervals
