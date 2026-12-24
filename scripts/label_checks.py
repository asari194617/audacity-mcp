"""Round-trip label tracks and Audacity label text through the real worker."""
import json
import math

from e2e_support import cli_call


def check_labels(cli, environment, legacy, folder, manifest, mcp_call):
    original = manifest(cli, [{"input": str(legacy), "include_labels": True}], environment)[0]
    assert original["label_tracks"] == [] and original["label_count"] == 0, original
    marker_input = folder / "markers-source.txt"
    marker_input.write_text("0.12345678901234567\t0.12345678901234567\t声 — café\n"
                            "0.2\t0.24\tregion\n\\\t100\t500\n", encoding="utf-8")
    project = folder / "markers.aup4"
    exported = folder / "markers.txt"
    edits = [
        {"operation": "create_track", "name": "Markers"},
        {"operation": "create_track", "name": "Markers"},
        {"operation": "create_track", "name": "Empty"},
        {"operation": "add_label", "track": 0, "start_seconds": 0.01, "end_seconds": 0.01, "text": "duplicate"},
        {"operation": "add_label", "track": 0, "start_seconds": 0.01, "end_seconds": 0.01, "text": "duplicate"},
        {"operation": "update_label", "track": 0, "label_index": 0,
         "start_seconds": 0.08, "end_seconds": 0.1, "text": "updated"},
        {"operation": "import_labels", "track": 1, "input": str(marker_input)},
    ]
    job = {"input": str(legacy), "output_project": str(project), "output_labels": str(exported),
           "export_label_track": 1, "include_labels": True, "label_edits": edits}
    dry = cli_call(cli, "projects", "-", stdin=json.dumps({"dry_run": True, "jobs": [job]}), environment=environment)
    assert dry["status"] == "succeeded" and not project.exists() and not exported.exists(), dry
    saved = mcp_call(cli, environment, {"jobs": [job]})[0]
    assert saved["label_count"] == 4 and saved["published"]["labels"] == str(exported), saved
    loaded = mcp_call(cli, environment, {"inputs": [str(project)], "include_labels": True}, tool="audacity_inspect_projects")[0]
    tracks = loaded["label_tracks"]
    assert [track["name"] for track in tracks] == ["Markers", "Markers", "Empty"], tracks
    assert [track["index"] for track in tracks] == [0, 1, 2], tracks
    assert [label["text"] for label in tracks[0]["labels"]] == ["duplicate", "updated"], tracks
    assert [label["index"] for label in tracks[0]["labels"]] == [0, 1], tracks
    point, spectral = tracks[1]["labels"]
    assert math.isclose(point["start_seconds"], 0.12345678901234567, abs_tol=1e-12), point
    assert point["start_seconds"] == point["end_seconds"] and point["text"] == "声 — café", point
    assert spectral["low_hz"] == 100 and spectral["high_hz"] == 500, spectral
    lines = exported.read_text(encoding="utf-8").splitlines()
    assert len(lines) == 3 and lines[0].endswith("\t声 — café") and lines[2] == "\\\t100\t500", lines
    assert math.isclose(float(lines[0].split("\t")[0]), 0.12345678901234567, abs_tol=1e-15), lines

    new_project = folder / "markers-reimported.aup4"
    empty_export = folder / "markers-empty.txt"
    edited = manifest(cli, [{
        "input": str(project), "output_project": str(new_project), "output_labels": str(empty_export),
        "export_label_track": 1, "include_labels": True,
        "label_edits": [
            {"operation": "delete_label", "track": 0, "label_index": 0},
            {"operation": "delete_track", "track": 1},
            {"operation": "rename_track", "track": 0, "name": "One label"},
            {"operation": "create_track", "name": "Imported"},
            {"operation": "import_labels", "track": 2, "input": str(exported)},
        ],
    }], environment)[0]
    assert empty_export.read_bytes() == b"", edited
    reloaded = manifest(cli, [{"input": str(new_project), "include_labels": True}], environment)[0]
    assert reloaded["label_count"] == 3, reloaded
    assert [track["name"] for track in reloaded["label_tracks"]] == ["One label", "Empty", "Imported"], reloaded
    assert reloaded["label_tracks"][2]["labels"] == tracks[1]["labels"], reloaded

    too_many = folder / "many-markers.txt"
    too_many.write_text("".join(f"{index / 1000}\t{index / 1000}\t{index}\n" for index in range(300)))
    all_labels = folder / "all-markers.txt"
    bounded = manifest(cli, [{"input": str(legacy), "include_labels": True, "output_labels": str(all_labels),
        "label_edits": [{"operation": "create_track", "name": "Many"},
                        {"operation": "import_labels", "track": 0, "input": str(too_many)}]}], environment)[0]
    track = bounded["label_tracks"][0]
    assert track["label_count"] == 300 and track["labels_truncated"] and len(track["labels"]) <= 256, bounded
    assert len(all_labels.read_text().splitlines()) == 300

    failed_path = folder / "markers-invalid.aup4"
    for edit, code in [
        ({"operation": "add_label", "track": 0, "start_seconds": 1, "end_seconds": 0, "text": "bad"}, "invalid_job"),
        ({"operation": "delete_label", "track": 0, "label_index": 99}, "label_not_found"),
        ({"operation": "delete_track", "track": 99}, "label_track_not_found"),
    ]:
        failure = manifest(cli, [{"input": str(project), "output_project": str(failed_path),
                                 "label_edits": [edit]}], environment, expected_exit=1)[0]
        assert failure["error_code"] == code and not failed_path.exists(), failure
        if code != "invalid_job":
            assert failure["label_edit_index"] == 0, failure
    existing = exported.read_bytes()
    blocked = manifest(cli, [{"input": str(project), "output_labels": str(exported)}], environment, expected_exit=1)[0]
    assert blocked["error_code"] == "output_exists" and exported.read_bytes() == existing, blocked
