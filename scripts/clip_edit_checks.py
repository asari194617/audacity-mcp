"""Exercise clip editing and group persistence on disposable real projects."""

import hashlib
from contextlib import closing
import math
from pathlib import Path
import sqlite3
import struct
import wave

from project_fixtures import add_clip_tracks


def edit(track, index, operation, **parameters):
    return {"track": track, "clip_edit": {"index": index, "operation": operation, **parameters}}


def assert_bounds(job, track, bounds):
    clips = job["tracks"][track]["clip_intervals"]
    assert len(clips) == len(bounds), (job, bounds)
    for index, (clip, (start, end)) in enumerate(zip(clips, bounds)):
        tolerance = 1 / job["sample_rate"]
        assert clip["index"] == index and clip["clip_id"], clip
        assert math.isclose(clip["start_seconds"], start, abs_tol=tolerance), clip
        assert math.isclose(clip["end_seconds"], end, abs_tol=tolerance), clip
    return clips


def check_clip_names(cli, environment, audio, folder, manifest, mcp_call):
    source = folder / "clip-names-source.aup4"
    created = manifest(cli, [{
        "create_sample_rate": 48000, "output_project": str(source),
        "imports": [
            {"input": str(audio), "name": "Intro"},
            {"input": str(audio), "name": "Outro", "track": 0, "start_seconds": 2},
        ],
    }], environment)[0]
    assert created["saved_project"] == str(source), created
    source_hash = hashlib.sha256(source.read_bytes()).digest()

    def inspect(path, field="include_clip_details"):
        return manifest(cli, [{"input": str(path), field: True}], environment)[0]["tracks"][0]

    first = inspect(source)
    reopened = mcp_call(cli, environment, {"inputs": [str(source)], "include_clip_details": True},
                        tool="audacity_inspect_projects")[0]["tracks"][0]
    for track in (first, reopened):
        clips = track["clip_intervals"]
        assert track["name"] == "Intro" and [clip["name"] for clip in clips] == ["Intro", "Outro"], track
        assert [clip["index"] for clip in clips] == [0, 1], clips
    assert all("name" not in clip for clip in inspect(source, "include_clip_intervals")["clip_intervals"])

    output = folder / "clip-names-edited.aup4"
    new_name = "エンディング 🎙"
    edited = mcp_call(cli, environment, {"jobs": [{
        "input": str(source), "output_project": str(output), "include_clip_details": True,
        "edits": [edit(0, 0, "move", start_seconds=4), edit(0, 0, "rename", name=new_name)],
    }]})[0]
    assert edited["saved_project"] == str(output), edited
    for track in (edited["tracks"][0], inspect(output)):
        clips = track["clip_intervals"]
        assert track["name"] == "Intro" and [clip["name"] for clip in clips] == [new_name, "Intro"], track
        assert [clip["start_seconds"] for clip in clips] == [2, 4], clips

    cleared = folder / "clip-names-cleared.aup4"
    mcp_call(cli, environment, {"jobs": [{"input": str(output), "output_project": str(cleared),
                                        "edits": [edit(0, 0, "rename", name="")]}]})
    assert [clip["name"] for clip in inspect(cleared)["clip_intervals"]] == ["", "Intro"]

    rejected = folder / "clip-names-rejected.aup4"
    failed = mcp_call(cli, environment, {"jobs": [{
        "input": str(source), "output_project": str(rejected),
        "edits": [edit(0, 0, "rename", name="Changed"), edit(0, 2, "rename", name="Missing")],
    }]}, is_error=True)[0]
    assert failed["error_code"] == "clip_not_found" and failed["edit_index"] == 1, failed
    assert not rejected.exists() and hashlib.sha256(source.read_bytes()).digest() == source_hash

    # Escaping these names doubles their byte size in the worker response.
    long_name = "\\" * 1024
    crowded = folder / "clip-names-large.aup4"
    manifest(cli, [{
        "input": str(source), "output_project": str(crowded),
        "imports": [{"input": str(audio), "name": long_name, "track": 0, "start_seconds": 4 + 2 * index}
                    for index in range(24)],
    }], environment)
    track = inspect(crowded)
    clips = track["clip_intervals"]
    assert track["clip_count"] == 26 and track["clip_intervals_truncated"] and 2 < len(clips) < 26, track
    assert [clip["name"] for clip in clips] == ["Intro", "Outro"] + [long_name] * (len(clips) - 2), clips


def check_clip_edits(cli, environment, legacy, folder, manifest, mcp_call):
    source = folder / "clip-edits-source.aup3"
    add_clip_tracks(legacy, source, [(0.75, 0), (0.5,), ()])
    source_hash = hashlib.sha256(source.read_bytes()).digest()
    inspected = mcp_call(cli, environment, {"inputs": [str(source)], "include_clip_details": True},
                         tool="audacity_inspect_projects")[0]
    original = assert_bounds(inspected, 0, [(0, 0.25), (0.75, 1)])
    assert original[0]["sequence_start_seconds"] == 0 and original[0]["sequence_end_seconds"] == 0.25, original
    assert original[0]["clip_id"] != original[1]["clip_id"], original

    def save(input_path, output_name, edits):
        result = manifest(cli, [{"input": str(input_path), "output_project": str(folder / output_name),
                                "edits": edits, "include_clip_details": True}], environment)[0]
        return result

    def reopen(path):
        return manifest(cli, [{"input": path, "include_clip_details": True}], environment)[0]

    moved = save(source, "clip-edits-moved.aup4", [
        edit(0, 0, "trim", start_seconds=0.05, end_seconds=0.2),
        edit(0, 0, "move", start_seconds=1.25, destination_track=2),
        edit(2, 0, "duplicate", start_seconds=1.75),
    ])
    assert_bounds(moved, 0, [(0.75, 1)])
    assert_bounds(moved, 2, [(1.25, 1.4), (1.75, 1.9)])
    reopened = reopen(moved["saved_project"])
    clips = assert_bounds(reopened, 2, [(1.25, 1.4), (1.75, 1.9)])
    for clip in clips:
        assert math.isclose(clip["start_seconds"] - clip["sequence_start_seconds"], 0.05, abs_tol=1 / reopened["sample_rate"]), clip
        assert math.isclose(clip["sequence_end_seconds"] - clip["end_seconds"], 0.05, abs_tol=1 / reopened["sample_rate"]), clip
    restored = save(moved["saved_project"], "clip-edits-restored.aup4", [
        edit(2, 0, "trim", start_seconds=1.2, end_seconds=1.45),
    ])
    assert_bounds(restored, 2, [(1.2, 1.45), (1.75, 1.9)])
    joined = save(restored["saved_project"], "clip-edits-joined.aup4", [edit(2, 0, "join", last_index=1)])
    assert_bounds(reopen(joined["saved_project"]), 2, [(1.2, 1.9)])
    deleted = save(joined["saved_project"], "clip-edits-deleted.aup4", [edit(2, 0, "delete")])
    assert_bounds(reopen(deleted["saved_project"]), 2, [])

    replaced = save(source, "clip-edits-replaced.aup4", [
        edit(1, 0, "move", start_seconds=0.1, destination_track=0, overlap="replace"),
    ])
    clips = assert_bounds(reopen(replaced["saved_project"]), 0, [(0, 0.1), (0.1, 0.35), (0.75, 1)])
    assert math.isclose(clips[0]["sequence_end_seconds"], 0.25), clips
    group = save(source, "clip-edits-group.aup4", [
        edit(0, 0, "group", members=[{"track": 1, "index": 0}]),
        edit(0, 0, "trim", start_seconds=0.05, end_seconds=0.2),
        edit(0, 0, "move", start_seconds=2),
        edit(0, 1, "duplicate", start_seconds=3),
    ])
    reopened_group = reopen(group["saved_project"])
    left = assert_bounds(reopened_group, 0, [(0.75, 1), (2, 2.15), (3, 3.15)])
    right = assert_bounds(reopened_group, 1, [(2.5, 2.65), (3.5, 3.65)])
    assert left[1]["group_id"] == right[0]["group_id"], reopened_group
    assert left[2]["group_id"] == right[1]["group_id"] != left[1]["group_id"], reopened_group
    ungrouped = save(group["saved_project"], "clip-edits-ungrouped.aup4", [
        edit(1, 0, "ungroup"), edit(0, 1, "delete"), edit(1, 1, "delete"),
    ])
    result = reopen(ungrouped["saved_project"])
    assert_bounds(result, 0, [(0.75, 1)])
    assert "group_id" not in assert_bounds(result, 1, [(2.5, 2.65)])[0], result

    stereo_source = folder / "clip-edits-stereo.aup3"
    # Legacy tracks serialize each channel separately. Aligned left/right
    # channels with the same boundaries become one stereo track on load.
    add_clip_tracks(legacy, stereo_source, [(0,), (0,), (0.5,)])
    with closing(sqlite3.connect(stereo_source)) as database:
        (doc,) = database.execute("SELECT doc FROM project").fetchone()
        link = struct.pack("<BHi", 4, 8, 0)
        assert doc.count(link) == 3
        doc = doc.replace(link, struct.pack("<BHi", 4, 8, 3), 1)
        database.execute("UPDATE project SET doc = ?", (doc,))
        database.commit()
    stereo = reopen(str(stereo_source))
    assert [track["channels"] for track in stereo["tracks"]] == [2, 1], stereo
    stereo_out = folder / "clip-edits-stereo.aup4"
    stereo_wav = folder / "clip-edits-stereo.wav"
    stereo_result = manifest(cli, [{
        "input": str(stereo_source), "output_project": str(stereo_out), "output_wav": str(stereo_wav),
        "include_clip_details": True,
        "edits": [edit(0, 0, "move", start_seconds=0.75), edit(0, 0, "duplicate", start_seconds=1.25)],
    }], environment)[0]
    assert_bounds(stereo_result, 0, [(0.75, 1), (1.25, 1.5)])
    assert_bounds(reopen(str(stereo_out)), 0, [(0.75, 1), (1.25, 1.5)])
    with wave.open(str(stereo_wav), "rb") as stream:
        assert stream.getnchannels() == 2 and stream.getnframes() == int(1.5 * stream.getframerate())
    mismatch = mcp_call(cli, environment, {"jobs": [{"input": str(stereo_source),
        "output_project": str(folder / "clip-edits-channel-mismatch.aup4"),
        "edits": [edit(0, 0, "move", start_seconds=1, destination_track=1)],
    }]}, is_error=True)[0]
    assert mismatch["error_code"] == "invalid_clip_edit" and mismatch["published"] == {}, mismatch

    bad_edits = [
        (edit(0, 9, "delete"), "clip_not_found"),
        (edit(0, 0, "move", start_seconds=0.75), "clip_overlap"),
        (edit(0, 0, "trim", end_seconds=0.4), "invalid_clip_edit"),
        (edit(0, 0, "move", start_seconds=1, destination_track=9), "track_not_found"),
        (edit(0, 0, "group", members=[{"track": 0, "index": 0}]), "invalid_clip_edit"),
    ]
    requests = [{"input": str(source), "output_project": str(folder / f"clip-edits-bad-{index}.aup4"),
                 "edits": [operation]} for index, (operation, _) in enumerate(bad_edits)]
    for job, (_, code) in zip(mcp_call(cli, environment, {"jobs": requests}, is_error=True), bad_edits):
        assert job["error_code"] == code and job["edit_index"] == 0 and job["published"] == {}, job
        assert not Path(job["requested"]["project"]).exists(), job
    dry_output = folder / "clip-edit-dry.aup4"
    dry_run = mcp_call(cli, environment, {"dry_run": True, "jobs": [{
        "input": str(source), "output_project": str(dry_output),
        "edits": [edit(0, 0, "move", start_seconds=0.2)], "include_clip_details": True,
    }]})[0]
    assert_bounds(dry_run, 0, [(0.2, 0.45), (0.75, 1)])
    assert not dry_output.exists() and dry_run["published"] == {}, dry_run
    assert hashlib.sha256(source.read_bytes()).digest() == source_hash
