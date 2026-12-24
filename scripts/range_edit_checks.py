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
