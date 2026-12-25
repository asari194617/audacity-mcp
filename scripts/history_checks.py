"""Check headless history transitions against the real Audacity worker."""

import hashlib
import json
import shutil

from e2e_support import cli_call
from mcp_test_client import mcp_client
from project_creation_checks import write_tone


def check_unrestricted_inspection_history(cli, environment, folder):
    audio = folder / "inspection-tone.wav"
    source = folder / "inspection-source.aup4"
    initial = folder / "inspection-initial.aup4"
    edited = folder / "inspection-edited.aup4"
    write_tone(audio, 48000, 1)

    def assert_closed(path, expected_digest):
        assert hashlib.sha256(path.read_bytes()).hexdigest() == expected_digest, path
        assert not any(path.parent.glob(path.name + "-*")), path

    def transition(result, action, **options):
        return {"action": action, "state": result["state"],
                "expected_observation_id": result["state"]["observation_id"], **options}

    with mcp_client(cli, environment, "--enable-file-output",
                    name="unrestricted-inspection-history", timeout=90) as client:
        def call(tool, arguments):
            result = client.call(tool, arguments)
            assert not result.get("isError"), result
            content = result["structuredContent"]
            assert content["status"] == "succeeded", content
            return content

        created = call("audacity_process_projects", {"jobs": [{
            "create_sample_rate": 48000, "imports": [{"input": str(audio), "name": "Tone"}],
            "output_project": str(source),
        }]})
        assert created["jobs"][0]["saved_project"] == str(source), created
        original = hashlib.sha256(source.read_bytes()).hexdigest()
        assert_closed(source, original)
        inspected = call("audacity_inspect_projects", {"inputs": [str(source)]})
        assert inspected["jobs"][0]["tracks"][0]["name"] == "Tone", inspected
        assert_closed(source, original)

        first = call("audacity_project_history", {"action": "begin", "input": str(source),
                                                 "output_project": str(initial)})
        initial_hash = first["state"]["snapshots"][0]["sha256"]
        assert_closed(initial, initial_hash)
        call("audacity_process_projects", {"jobs": [{"input": str(initial)}]})
        plan = folder / "inspection-dry-run.aup4"
        call("audacity_process_projects", {"dry_run": True, "jobs": [{
            "input": str(initial), "output_project": str(plan),
        }]})
        assert not plan.exists(), plan
        assert_closed(initial, initial_hash)

        second = call("audacity_project_history", transition(first, "apply", output_project=str(edited),
                      edits=[{"track": 0, "name": "Edited tone"},
                             {"track": 0, "clip_edit": {"operation": "rename", "index": 0, "name": "Edited clip"}}]))
        edited_hash = second["state"]["snapshots"][1]["sha256"]
        inspected = call("audacity_inspect_projects", {"inputs": [str(edited)]})
        assert inspected["jobs"][0]["tracks"][0]["name"] == "Edited tone", inspected
        assert_closed(edited, edited_hash)
        details = {"include_project_details": True, "include_clip_details": True}
        undone = call("audacity_project_history", transition(second, "undo", **details))
        undone_track = undone["project_details"]["tracks"][0]
        assert undone_track["name"] == undone_track["clip_intervals"][0]["name"] == "Tone", undone
        redone = call("audacity_project_history", transition(undone, "redo", **details))
        redone_track = redone["project_details"]["tracks"][0]
        assert redone_track["name"] == "Edited tone" and redone_track["clip_intervals"][0]["name"] == "Edited clip", redone

    for path, expected in ((source, original), (initial, initial_hash), (edited, edited_hash)):
        assert_closed(path, expected)
    print("Unrestricted inspection and dry runs preserved closed source and history snapshots.")


def check_history(cli, environment, legacy, folder):
    check_unrestricted_inspection_history(cli, environment, folder)
    source = folder / "history-input.aup3"
    shutil.copyfile(legacy, source)
    initial = folder / "history-initial.aup4"
    edited = folder / "history-edited.aup4"
    branch = folder / "history-branch.aup4"

    def history(request, status=0):
        return cli_call(cli, "project-history", "-", environment=environment, status=status,
                        stdin=json.dumps({**request, "include_project_details": True}))

    def transition(result, action, **options):
        return {"action": action, "state": result["state"],
                "expected_observation_id": result["state"]["observation_id"], **options}

    original = hashlib.sha256(source.read_bytes()).hexdigest()
    first = history({"action": "begin", "input": str(source), "output_project": str(initial)})
    assert first["status"] == "succeeded" and not first["can_undo"] and not first["can_redo"], first
    original_name = first["project_details"]["tracks"][0]["name"]
    second = history(transition(first, "apply", output_project=str(edited),
                                edits=[{"track": 0, "name": "History edit"}]))
    assert second["can_undo"] and not second["can_redo"], second
    stale = transition(second, "undo", expected_observation_id=first["state"]["observation_id"])
    assert history(stale, status=1)["error_code"] == "stale_history"
    undone = history(transition(second, "undo"))
    assert not undone["can_undo"] and undone["can_redo"], undone
    assert undone["project_details"]["tracks"][0]["name"] == original_name, undone
    redone = history(transition(undone, "redo"))
    assert redone["project_details"]["tracks"][0]["name"] == "History edit", redone
    assert redone["state"]["observation_id"] != second["state"]["observation_id"], redone

    labels_project = folder / "history-labels.aup4"
    labeled = history(transition(redone, "apply", output_project=str(labels_project), include_labels=True,
                                 label_edits=[{"operation": "create_track", "name": "Markers"},
                                              {"operation": "add_label", "track": 0, "start_seconds": 0, "end_seconds": 0, "text": "Intro"}]))
    assert labeled["project_details"]["label_tracks"][0]["labels"][0]["text"] == "Intro", labeled
    labels_undone = history(transition(labeled, "undo", include_labels=True))
    assert labels_undone["project_details"]["label_tracks"] == [], labels_undone
    labels_redone = history(transition(labels_undone, "redo", include_labels=True))
    assert labels_redone["project_details"]["label_count"] == 1, labels_redone

    with mcp_client(cli, environment, "--enable-file-output", "--read-root", str(folder),
                    "--output-root", str(folder), name="project-history", timeout=90) as client:
        result = client.call("audacity_project_history", transition(undone, "apply",
                             output_project=str(branch), edits=[{"track": 0, "name": "History branch"}]))
        assert not result.get("isError"), result
        branched = result["structuredContent"]
        assert not branched["can_redo"], branched
        status = client.call("audacity_project_history", {"action": "status", "state": branched["state"],
                             "include_project_details": True})
        assert not status.get("isError"), status
        assert status["structuredContent"]["project_details"]["tracks"][0]["name"] == "History branch", status

    for result, path in ((first, initial), (second, edited), (branched, branch)):
        snapshot = result["state"]["snapshots"][result["state"]["current_index"]]
        assert snapshot["sha256"] == hashlib.sha256(path.read_bytes()).hexdigest(), path
        assert not any(path.parent.glob(path.name + "-*")), path
    assert hashlib.sha256(source.read_bytes()).hexdigest() == original
    print("Headless project history preserved snapshots through guarded undo, redo, private inspections and branching.")
