"""Exercise synchronized range edits on the real Audacity project worker."""

import hashlib
import json
import math
from pathlib import Path
import struct
import wave

from e2e_support import cli_call
from project_fixtures import add_clip_tracks


def check_range_edits(cli, environment, legacy, folder, manifest, mcp_call):
    source = folder / "range-edit-source.aup3"
    saved = folder / "range-edit-result.aup4"
    output = folder / "range-edit-result.wav"
    add_clip_tracks(legacy, source, [(0, 0.5), (0, 0.5)])
    before = hashlib.sha256(source.read_bytes()).digest()

    def edit(kind, **parameters):
        return {"track": 0, "range_edit": {
            "type": kind, "additional_tracks": [1], **parameters,
        }}

    job = {
        "input": str(source), "output_project": str(saved), "output_wav": str(output),
        "include_clip_intervals": True,
        "edits": [
            edit("split_delete", start_seconds=0.05, end_seconds=0.1),
            edit("delete", start_seconds=0.25, end_seconds=0.5),
            edit("copy_from_range", start_seconds=0, end_seconds=0.05,
                 at_seconds=0.5, source_track=1),
            edit("insert_silence", at_seconds=0.25, duration_seconds=0.05),
            edit("cut_and_paste", start_seconds=0.55, end_seconds=0.6,
                 at_seconds=0),
            edit("silence", start_seconds=0, end_seconds=0.05),
        ],
    }
    preflight = cli_call(cli, "projects", "-", stdin=json.dumps({
        "dry_run": True, "jobs": [job],
    }), environment=environment)
    assert preflight["status"] == "succeeded", preflight
    assert not saved.exists() and not output.exists()
    edited = mcp_call(cli, environment, {"jobs": [job]})[0]
    reopened = manifest(cli, [{"input": str(saved), "include_clip_intervals": True}], environment)[0]
    expected = [(0, 0.05), (0.05, 0.1), (0.15, 0.3),
                (0.3, 0.35), (0.35, 0.6)]
    for project in (edited, reopened):
        assert len(project["tracks"]) == 2, project
        for track in project["tracks"]:
            intervals = [(clip["start_seconds"], clip["end_seconds"])
                         for clip in track["clip_intervals"]]
            assert len(intervals) == len(expected), project
            for actual, wanted in zip(intervals, expected):
                for bound, target in zip(actual, wanted):
                    assert math.isclose(bound, target, abs_tol=1 / project["sample_rate"]), project
    with wave.open(str(output), "rb") as stream:
        rate = stream.getframerate()
        assert abs(stream.getnframes() - round(0.6 * rate)) <= 1
        prefix = stream.readframes(round(0.05 * rate))
        # Audacity dithers the PCM16 export, including its silent intervals.
        # Shaped dither can reach several LSBs even when source samples are zero.
        assert max(abs(sample) for sample, in struct.iter_unpack("<h", prefix)) <= 16
        remainder = stream.readframes(stream.getnframes())
        assert max(abs(sample) for sample, in struct.iter_unpack("<h", remainder)) > 100
    assert hashlib.sha256(source.read_bytes()).digest() == before

    invalid = manifest(cli, [{
        "input": str(source), "output_project": str(folder / "range-edit-invalid.aup4"),
        "edits": [edit("delete", start_seconds=0, end_seconds=5)],
    }], environment, expected_exit=1)[0]
    assert invalid["error_code"] == "invalid_range_edit" and invalid["edit_index"] == 0, invalid
    assert not Path(invalid["requested"]["project"]).exists(), invalid

    check_range_label_sync(cli, environment, legacy, folder, manifest, mcp_call)


def check_range_label_sync(cli, environment, legacy, folder, manifest, mcp_call):
    audio = folder / "range-label-audio.aup3"
    source = folder / "range-label-source.aup4"
    saved = folder / "range-label-result.aup4"
    starts = (0.25, 0.5, 0.75, 1)
    add_clip_tracks(legacy, audio, [starts, starts, (0.25, 1)])
    labels = {
        "before": (0.125, 0.125),
        "start": (0.25, 0.25),
        "inside": (0.375, 0.375),
        "end": (0.5, 0.5),
        "insertion point": (0.75, 0.75),
        "α": (1, 1),
        "after": (1.125, 1.125),
        "before region": (0.125, 0.25),
        "trim end": (0.125, 0.375),
        "trim start": (0.375, 0.75),
        "contained": (0.25, 0.5),
        "insertion region": (0.75, 1),
    }
    label_input = folder / "range-label-spectral.txt"
    label_input.write_text("0.125\t0.875\tspanning\n\\\t100\t500\n")
    seed = manifest(cli, [{
        "input": str(audio), "output_project": str(source), "include_labels": True,
        "include_clip_intervals": True,
        "label_edits": [
            {"operation": "create_track", "name": name} for name in ("Chapters", "Fixed", "Notes")
        ] + [
            {"operation": "add_label", "track": track,
             "start_seconds": start, "end_seconds": end, "text": text}
            for track in (0, 1, 2)
            for text, (start, end) in labels.items()
        ] + [{"operation": "import_labels", "track": track, "input": str(label_input)}
             for track in (0, 1, 2)],
    }], environment)[0]
    before = hashlib.sha256(source.read_bytes()).digest()

    delete = {"type": "delete", "start_seconds": 0.25, "end_seconds": 0.5}
    insert = {"type": "insert_silence", "at_seconds": 0.5, "duration_seconds": 0.25}
    copy = {"type": "copy_from_range", "start_seconds": 0.25, "end_seconds": 0.5,
            "at_seconds": 0.75, "source_track": 1}
    move = {"type": "cut_and_paste", "start_seconds": 1, "end_seconds": 1.25, "at_seconds": 0.25}

    def timeline_edit(operation, targets=(0, 2)):
        return {"track": 0, "range_edit": {
            **operation, "additional_tracks": [1], "sync_label_tracks": list(targets),
        }}

    job = {"input": str(source), "output_project": str(saved),
           "include_labels": True, "include_clip_intervals": True,
           "edits": [timeline_edit(operation) for operation in (delete, insert, copy, move)]}

    def timestamps(project, track):
        return {label["text"]: (label["start_seconds"], label["end_seconds"])
                for label in project["label_tracks"][track]["labels"]}

    def dry_run(edits, status=0):
        plan = cli_call(cli, "projects", "-", status=status, stdin=json.dumps({
            "dry_run": True, "jobs": [{**job, "edits": edits}],
        }), environment=environment)
        assert not saved.exists(), plan
        return plan["jobs"][0]

    def history(action, previous=None, **options):
        request = {"action": action, "include_project_details": True, "include_labels": True, **options}
        if previous:
            request["state"] = previous["state"]
            request["expected_observation_id"] = previous["state"]["observation_id"]
        result = cli_call(cli, "project-history", "-", stdin=json.dumps(request), environment=environment)
        assert result["status"] == "succeeded", result
        return result

    start = history("begin", input=str(source), output_project=str(folder / "range-label-history-start.aup4"))
    default = dry_run([{"track": 0, "range_edit": delete}])
    assert default["label_tracks"] == seed["label_tracks"], default

    deleted = dry_run(job["edits"][:1])
    assert timestamps(deleted, 0) == {
        "before": (0.125, 0.125), "end": (0.25, 0.25), "insertion point": (0.5, 0.5),
        "α": (0.75, 0.75), "after": (0.875, 0.875), "before region": (0.125, 0.25),
        "trim end": (0.125, 0.25), "trim start": (0.25, 0.5), "spanning": (0.125, 0.625),
        "insertion region": (0.5, 0.75),
    }, deleted

    inserted = timestamps(dry_run(job["edits"][:2]), 0)
    assert inserted["trim start"] == (0.25, 0.5), inserted
    assert inserted["insertion point"] == (0.75, 0.75), inserted
    assert inserted["insertion region"] == (0.75, 1), inserted
    assert inserted["spanning"] == (0.125, 0.875), inserted

    invalid_edits = [job["edits"][0], timeline_edit(insert, targets=(3,))]
    invalid = dry_run(invalid_edits, status=1)
    assert invalid["error_code"] == "label_track_not_found" and invalid["edit_index"] == 1, invalid
    checks = {check["name"]: check for check in invalid["checks"]}
    assert checks["project"]["status"] == "passed" and checks["edits"]["status"] == "failed", checks

    preflight = dry_run(job["edits"])
    rejected = folder / "range-label-invalid.aup4"
    failure = manifest(cli, [{
        **job, "edits": invalid_edits, "label_track": 0, "output_project": str(rejected),
    }], environment, expected_exit=1)[0]
    assert failure["error_code"] == "label_track_not_found" and failure["edit_index"] == 1, failure
    assert not rejected.exists(), failure
    result = mcp_call(cli, environment, {"jobs": [job]})[0]
    reopened = manifest(cli, [{
        "input": str(saved), "include_labels": True, "include_clip_intervals": True,
    }], environment)[0]
    expected = {
        "before": (0.125, 0.125), "end": (0.5, 0.5), "α": (1.25, 1.25),
        "after": (1.375, 1.375), "before region": (0.125, 0.25), "trim end": (0.125, 0.25),
        "trim start": (0.5, 0.75), "spanning": (0.125, 1.25),
    }
    for checked in (preflight, result, reopened):
        assert checked["label_tracks"] == preflight["label_tracks"], checked
        assert checked["label_tracks"][1] == seed["label_tracks"][1], checked
        for track in (0, 2):
            assert timestamps(checked, track) == expected, checked
            spectral = next(label for label in checked["label_tracks"][track]["labels"]
                            if label["text"] == "spanning")
            assert (spectral["low_hz"], spectral["high_hz"]) == (100, 500), spectral
        clips = [track["clip_intervals"] for track in checked["tracks"]]
        assert clips[0] == clips[1] and clips[0] != seed["tracks"][0]["clip_intervals"], checked
        assert clips[2] == seed["tracks"][2]["clip_intervals"], checked

    changed = history("apply", start, output_project=str(folder / "range-label-history-edited.aup4"),
                      edits=job["edits"])
    undone = history("undo", changed)
    redone = history("redo", undone)
    assert undone["project_details"]["label_tracks"] == seed["label_tracks"], undone
    assert redone["project_details"]["label_tracks"] == preflight["label_tracks"], redone
    assert hashlib.sha256(source.read_bytes()).digest() == before
