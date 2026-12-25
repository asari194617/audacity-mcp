package main

import (
	"fmt"
	"maps"
	"path/filepath"
	"sync"
	"time"

	"github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
)

func historyTransition(result object, action string, options object) object {
	state := obj(result["state"])
	request := object{
		"action": action, "state": state, "expected_observation_id": state["observation_id"],
	}
	maps.Copy(request, options)
	return request
}

func requireClosedProject(path, expectedDigest string) {
	require(digest(path) == expectedDigest, "project changed", path)
	sidecars, err := filepath.Glob(path + "-*")
	require(err == nil && len(sidecars) == 0, "project has sidecars", path, sidecars, err)
}

func checkUnrestrictedInspectionHistory(s suite, folder string) {
	audio := filepath.Join(folder, "inspection-tone.wav")
	source := filepath.Join(folder, "inspection-source.aup4")
	initial := filepath.Join(folder, "inspection-initial.aup4")
	edited := filepath.Join(folder, "inspection-edited.aup4")
	writeTone(audio, 48000, 1)

	client, err := testworkflow.StartMCP(s.cli, s.env, "unrestricted-inspection-history", "--enable-file-output")
	must(err)
	closeClient := sync.OnceValue(client.Close)
	defer closeClient()
	call := func(tool string, arguments object) object {
		result, err := client.Call(tool, arguments, testworkflow.Timeout(90*time.Second))
		require(err == nil && result["isError"] != true, result, err)
		content := obj(result["structuredContent"])
		require(content["status"] == "succeeded", content)
		return content
	}

	created := call("audacity_process_projects", object{"jobs": []object{{
		"create_sample_rate": 48000, "imports": []object{{"input": audio, "name": "Tone"}},
		"output_project": source,
	}}})
	require(objects(created["jobs"])[0]["saved_project"] == source, created)
	original := digest(source)
	requireClosedProject(source, original)
	inspected := call("audacity_inspect_projects", object{"inputs": []string{source}})
	require(objects(objects(inspected["jobs"])[0]["tracks"])[0]["name"] == "Tone", inspected)
	requireClosedProject(source, original)

	first := call("audacity_project_history", object{"action": "begin", "input": source, "output_project": initial})
	initialHash := str(objects(obj(first["state"])["snapshots"])[0]["sha256"])
	requireClosedProject(initial, initialHash)
	call("audacity_process_projects", object{"jobs": []object{{"input": initial}}})
	plan := filepath.Join(folder, "inspection-dry-run.aup4")
	call("audacity_process_projects", object{"dry_run": true, "jobs": []object{{
		"input": initial, "output_project": plan,
	}}})
	require(!exists(plan), plan)
	requireClosedProject(initial, initialHash)

	second := call("audacity_project_history", historyTransition(first, "apply", object{
		"output_project": edited, "edits": []object{
			{"track": 0, "name": "Edited tone"},
			clipEdit(0, 0, "rename", object{"name": "Edited clip"}),
		},
	}))
	editedHash := str(objects(obj(second["state"])["snapshots"])[1]["sha256"])
	inspected = call("audacity_inspect_projects", object{"inputs": []string{edited}})
	require(objects(objects(inspected["jobs"])[0]["tracks"])[0]["name"] == "Edited tone", inspected)
	requireClosedProject(edited, editedHash)
	details := object{"include_project_details": true, "include_clip_details": true}
	undone := call("audacity_project_history", historyTransition(second, "undo", details))
	undoneTrack := objects(obj(undone["project_details"])["tracks"])[0]
	require(undoneTrack["name"] == "Tone" && objects(undoneTrack["clip_intervals"])[0]["name"] == "Tone", undone)
	redone := call("audacity_project_history", historyTransition(undone, "redo", details))
	redoneTrack := objects(obj(redone["project_details"])["tracks"])[0]
	require(redoneTrack["name"] == "Edited tone" && objects(redoneTrack["clip_intervals"])[0]["name"] == "Edited clip", redone)

	must(closeClient())
	requireClosedProject(source, original)
	requireClosedProject(initial, initialHash)
	requireClosedProject(edited, editedHash)
	fmt.Println("Unrestricted inspection and dry runs preserved closed source and history snapshots.")
}

func checkHistory(s suite, legacy, folder string) {
	checkUnrestrictedInspectionHistory(s, folder)
	source := filepath.Join(folder, "history-input.aup3")
	copyFile(legacy, source)
	initial := filepath.Join(folder, "history-initial.aup4")
	edited := filepath.Join(folder, "history-edited.aup4")
	branch := filepath.Join(folder, "history-branch.aup4")

	history := func(request object, status int) object {
		body := maps.Clone(request)
		body["include_project_details"] = true
		return s.cliJSON([]string{"project-history", "-"}, testworkflow.CLIOptions{Input: jsonText(body), Status: status})
	}

	original := digest(source)
	first := history(object{"action": "begin", "input": source, "output_project": initial}, 0)
	require(first["status"] == "succeeded" && first["can_undo"] == false && first["can_redo"] == false, first)
	originalName := objects(obj(first["project_details"])["tracks"])[0]["name"]
	second := history(historyTransition(first, "apply", object{
		"output_project": edited, "edits": []object{{"track": 0, "name": "History edit"}},
	}), 0)
	require(second["can_undo"] == true && second["can_redo"] == false, second)
	stale := historyTransition(second, "undo", object{"expected_observation_id": obj(first["state"])["observation_id"]})
	require(history(stale, 1)["error_code"] == "stale_history", stale)
	undone := history(historyTransition(second, "undo", nil), 0)
	require(undone["can_undo"] == false && undone["can_redo"] == true, undone)
	require(objects(obj(undone["project_details"])["tracks"])[0]["name"] == originalName, undone)
	redone := history(historyTransition(undone, "redo", nil), 0)
	require(objects(obj(redone["project_details"])["tracks"])[0]["name"] == "History edit", redone)
	require(obj(redone["state"])["observation_id"] != obj(second["state"])["observation_id"], redone)

	labelsProject := filepath.Join(folder, "history-labels.aup4")
	labeled := history(historyTransition(redone, "apply", object{
		"output_project": labelsProject, "include_labels": true,
		"label_edits": []object{
			{"operation": "create_track", "name": "Markers"},
			{"operation": "add_label", "track": 0, "start_seconds": 0, "end_seconds": 0, "text": "Intro"},
		},
	}), 0)
	labelTracks := objects(obj(labeled["project_details"])["label_tracks"])
	require(objects(labelTracks[0]["labels"])[0]["text"] == "Intro", labeled)
	labelsUndone := history(historyTransition(labeled, "undo", object{"include_labels": true}), 0)
	require(equal(obj(labelsUndone["project_details"])["label_tracks"], []object{}), labelsUndone)
	labelsRedone := history(historyTransition(labelsUndone, "redo", object{"include_labels": true}), 0)
	require(integer(obj(labelsRedone["project_details"])["label_count"]) == 1, labelsRedone)

	client, err := testworkflow.StartMCP(s.cli, s.env, "project-history",
		"--enable-file-output", "--read-root", folder, "--output-root", folder)
	must(err)
	closeClient := sync.OnceValue(client.Close)
	defer closeClient()
	result, err := client.Call("audacity_project_history", historyTransition(undone, "apply", object{
		"output_project": branch, "edits": []object{{"track": 0, "name": "History branch"}},
	}), testworkflow.Timeout(90*time.Second))
	require(err == nil && result["isError"] != true, result, err)
	branched := obj(result["structuredContent"])
	require(branched["can_redo"] == false, branched)
	status, err := client.Call("audacity_project_history", object{
		"action": "status", "state": branched["state"], "include_project_details": true,
	}, testworkflow.Timeout(90*time.Second))
	require(err == nil && status["isError"] != true, status, err)
	require(objects(obj(obj(status["structuredContent"])["project_details"])["tracks"])[0]["name"] == "History branch", status)

	must(closeClient())
	for _, entry := range []struct {
		result object
		path   string
	}{{first, initial}, {second, edited}, {branched, branch}} {
		state := obj(entry.result["state"])
		snapshot := objects(state["snapshots"])[integer(state["current_index"])]
		requireClosedProject(entry.path, str(snapshot["sha256"]))
	}
	require(digest(source) == original, source)
	fmt.Println("Headless project history preserved snapshots through guarded undo, redo, private inspections and branching.")
}
