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

    check_label_pages(cli, environment, legacy, folder, manifest, mcp_call)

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


def check_label_pages(cli, environment, legacy, folder, manifest, mcp_call):
    tracks = [
        ("Long markers", ["x" * 6000 for _ in range(4)]),
        ("Short markers", [""] * 300),
        ("Oversized marker", ['"' * 8192, "next"]),
    ]
    edits = []
    for index, (name, labels) in enumerate(tracks):
        label_file = folder / f"pagination-{index}.txt"
        label_file.write_text("".join(f"{i}\t{i}\t{text}\n" for i, text in enumerate(labels)), encoding="utf-8")
        edits.extend([{"operation": "create_track", "name": name},
                      {"operation": "import_labels", "track": index, "input": str(label_file)}])
    project = folder / "label-pages.aup4"
    manifest(cli, [{"input": str(legacy), "output_project": str(project), "label_edits": edits}], environment)
    source = project.read_bytes()
    cli_args = {"input": str(project), "include_labels": True}
    mcp_args = {"inputs": [str(project)], "include_labels": True}

    def check_page(reply, index, expected):
        assert reply["label_count"] == 306 and not reply.get("label_tracks_truncated"), reply
        assert len(reply["label_tracks"]) == 1, reply
        page = reply["label_tracks"][0]
        assert (page["index"], page["name"], page["label_count"]) == (index, tracks[index][0], len(tracks[index][1])), page
        assert [label["index"] for label in page["labels"]] == list(expected), page
        assert len(json.dumps(reply["label_tracks"], ensure_ascii=False, separators=(",", ":")).encode("utf-8")) <= 16 * 1024
        return page

    # Continue the overview's byte-limited first track using a read-only CLI job.
    overview = manifest(cli, [cli_args], environment)[0]["label_tracks"][0]
    assert overview["labels_truncated"] and overview["next_label_offset"] == 2, overview
    page = check_page(manifest(cli, [dict(cli_args, label_track=0, label_offset=overview["next_label_offset"])],
                              environment)[0], 0, range(2, 4))
    assert [label["text"] for label in page["labels"]] == tracks[0][1][2:], page
    assert "next_label_offset" not in page and not page.get("labels_truncated"), page

    # The second track gets a fresh record budget in MCP without file-output permission.
    page = check_page(mcp_call(cli, environment, dict(mcp_args, label_track=1),
                               tool="audacity_inspect_projects")[0], 1, range(256))
    assert page["labels_truncated"] and page["next_label_offset"] == 256, page
    page = check_page(mcp_call(cli, environment, dict(mcp_args, label_track=1, label_offset=page["next_label_offset"]),
                               tool="audacity_inspect_projects")[0], 1, range(256, 300))
    assert "next_label_offset" not in page and not page.get("labels_truncated"), page
    page = check_page(manifest(cli, [dict(cli_args, label_track=1, label_offset=270, label_limit=3)],
                              environment)[0], 1, range(270, 273))
    assert page["labels_truncated"] and page["next_label_offset"] == 273, page
    page = check_page(manifest(cli, [dict(cli_args, label_track=1, label_offset=300)],
                              environment)[0], 1, range(0))
    assert "next_label_offset" not in page and not page.get("labels_truncated"), page

    page = check_page(manifest(cli, [dict(cli_args, label_track=2, label_limit=1)],
                              environment)[0], 2, range(1))
    assert page["labels"][0]["text_omitted"] and page["next_label_offset"] == 1, page
    page = check_page(manifest(cli, [dict(cli_args, label_track=2, label_offset=page["next_label_offset"])],
                              environment)[0], 2, range(1, 2))
    assert page["labels"][0]["text"] == "next" and "next_label_offset" not in page, page

    failure = manifest(cli, [dict(cli_args, label_track=3)], environment, expected_exit=1)[0]
    assert failure["error_code"] == "label_track_not_found" and "label_edit_index" not in failure, failure
    assert project.read_bytes() == source
