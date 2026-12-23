"""Exercise ordered track lifecycle edits and solo state using the native worker."""

import hashlib
import json
from pathlib import Path

from e2e_support import cli_call
from project_fixtures import add_clip_tracks
from stem_checks import samples


def check_track_edits(cli, environment, legacy, reference, folder, manifest, mcp_call):
    source = folder / "track-edit-source.aup3"
    saved = folder / "track-edit-saved.aup4"
    mixed = folder / "track-edit-mix.wav"
    add_clip_tracks(legacy, source, [(0,), (0.5,), (0.75,)])
    original = hashlib.sha256(source.read_bytes()).digest()
    edits = [
        {"track": 1, "duplicate": True},
        {"track": 2, "move_to": 0},
        {"track": 2, "delete": True},
        {"track": 2, "move_to": 1},
        {"create_channels": 2, "name": "Empty stereo"},
        {"create_channels": 1, "name": "Empty mono"},
        {"track": 0, "solo": True, "mute": True},
        {"track": 1, "mute": True},
    ]
    job = {
        "input": str(source), "output_project": str(saved), "output_wav": str(mixed),
        "edits": edits, "include_clip_intervals": True,
    }
    result = mcp_call(cli, environment, {"jobs": [job]})[0]
    tracks = result["tracks"]
    assert [track["index"] for track in tracks] == list(range(5)), tracks
    assert [track["channels"] for track in tracks] == [1, 1, 1, 2, 1], tracks
    assert [track["clip_count"] for track in tracks] == [1, 1, 1, 0, 0], tracks
    assert [track["start_seconds"] for track in tracks[:3]] == [0.5, 0.75, 0], tracks
    assert len({track["name"] for track in tracks[:3]}) == 1, tracks
    assert [track["name"] for track in tracks[3:]] == ["Empty stereo", "Empty mono"], tracks
    assert [track["solo"] for track in tracks] == [True, False, False, False, False], tracks
    assert [track["mute"] for track in tracks] == [True, True, False, False, False], tracks

    reopened = manifest(cli, [{"input": str(saved), "include_clip_intervals": True}], environment)[0]
    assert reopened["tracks"] == tracks, reopened

    tone = samples(reference, 1, 11025)

    def check_mix(path, start):
        actual = samples(path, 2, 44100)
        expected = [0] * len(actual)
        for i, value in enumerate(tone, start):
            expected[2 * i:2 * i + 2] = [value, value]
        assert max(abs(a - b) for a, b in zip(actual, expected)) < 32, path

    # Mix export uses solo precedence, including a track that is also muted.
    check_mix(mixed, 22050)
    cleared = folder / "track-edit-clear-solo.wav"
    manifest(cli, [{"input": str(saved), "output_wav": str(cleared),
                    "edits": [{"track": 0, "solo": False}]}], environment)
    check_mix(cleared, 0)

    # Stem export overrides saved mute and solo and retains the common layout.
    stem = folder / "track-edit-muted-stem.wav"
    batch = {"input": str(saved), "stems": [{"track": 1, "output_wav": str(stem)}]}
    cli_call(cli, "stems", "-", stdin=json.dumps(batch), environment=environment)
    check_mix(stem, 33075)

    invalid = [
        {
            "input": str(source), "output_project": str(folder / "track-edit-missing.aup4"),
            "edits": [{"track": 2, "delete": True}, {"track": 2, "solo": True}],
        },
        {
            "input": str(source), "output_project": str(folder / "track-edit-position.aup4"),
            "edits": [{"track": 1, "move_to": 3}],
        },
    ]
    actual = manifest(cli, invalid, environment, expected_exit=1)
    for result, expected_index, code in zip(actual, [1, 0], ["track_not_found", "invalid_track_position"]):
        assert result["error_code"] == code and result["edit_index"] == expected_index, result
        assert not result["published"] and not Path(result["requested"]["project"]).exists(), result

    plan = {**job, "output_project": str(folder / "track-edit-dry.aup4"), "output_wav": ""}
    dry_run = cli_call(cli, "projects", "-", stdin=json.dumps({"dry_run": True, "jobs": [plan]}),
                       environment=environment)["jobs"][0]
    assert dry_run["tracks"] == tracks and not dry_run["published"], dry_run
    assert not Path(plan["output_project"]).exists(), plan
    assert hashlib.sha256(source.read_bytes()).digest() == original
