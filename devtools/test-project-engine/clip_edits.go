package main

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
)

func checkClipNames(s suite, audio, folder string) {
	source := filepath.Join(folder, "clip-names-source.aup4")
	created := s.manifest([]object{{
		"create_sample_rate": 48000, "output_project": source,
		"imports": []object{
			{"input": audio, "name": "Intro"},
			{"input": audio, "name": "Outro", "track": 0, "start_seconds": 2},
		},
	}})[0]
	require(created["saved_project"] == source, created)
	sourceHash := digest(source)
	inspect := func(path, field string) object {
		reply := s.manifest([]object{{"input": path, field: true}})[0]
		return objects(reply["tracks"])[0]
	}
	first := inspect(source, "include_clip_details")
	reopened := s.mcp(object{"inputs": []string{source}, "include_clip_details": true}, mcpTool("audacity_inspect_projects"))[0]
	for _, track := range []object{first, objects(reopened["tracks"])[0]} {
		clips := objects(track["clip_intervals"])
		require(track["name"] == "Intro" && equal(labelNames(clips, "name"), []string{"Intro", "Outro"}), track)
		require(equal(labelIndices(clips), []int{0, 1}), clips)
	}
	for _, clip := range objects(inspect(source, "include_clip_intervals")["clip_intervals"]) {
		_, named := clip["name"]
		require(!named, clip)
	}

	output := filepath.Join(folder, "clip-names-edited.aup4")
	const newName = "エンディング 🎙"
	edited := s.mcp(object{"jobs": []object{{
		"input": source, "output_project": output, "include_clip_details": true,
		"edits": []object{clipEdit(0, 0, "move", object{"start_seconds": 4}), clipEdit(0, 0, "rename", object{"name": newName})},
	}}})[0]
	require(edited["saved_project"] == output, edited)
	for _, track := range []object{objects(edited["tracks"])[0], inspect(output, "include_clip_details")} {
		clips := objects(track["clip_intervals"])
		require(track["name"] == "Intro" && equal(labelNames(clips, "name"), []string{newName, "Intro"}), track)
		require(num(clips[0]["start_seconds"]) == 2 && num(clips[1]["start_seconds"]) == 4, clips)
	}

	cleared := filepath.Join(folder, "clip-names-cleared.aup4")
	s.mcp(object{"jobs": []object{{
		"input": output, "output_project": cleared, "edits": []object{clipEdit(0, 0, "rename", object{"name": ""})},
	}}})
	require(equal(labelNames(objects(inspect(cleared, "include_clip_details")["clip_intervals"]), "name"), []string{"", "Intro"}), cleared)

	rejected := filepath.Join(folder, "clip-names-rejected.aup4")
	failed := s.mcp(object{"jobs": []object{{
		"input": source, "output_project": rejected,
		"edits": []object{clipEdit(0, 0, "rename", object{"name": "Changed"}), clipEdit(0, 2, "rename", object{"name": "Missing"})},
	}}}, mcpError())[0]
	require(failed["error_code"] == "clip_not_found" && integer(failed["edit_index"]) == 1, failed)
	require(!exists(rejected) && digest(source) == sourceHash, failed)

	// Escaping these names doubles their byte size in the worker response.
	longName := strings.Repeat("\\", 1024)
	crowded := filepath.Join(folder, "clip-names-large.aup4")
	imports := make([]object, 24)
	for index := range imports {
		imports[index] = object{"input": audio, "name": longName, "track": 0, "start_seconds": 4 + 2*index}
	}
	s.manifest([]object{{"input": source, "output_project": crowded, "imports": imports}})
	track := inspect(crowded, "include_clip_details")
	clips := objects(track["clip_intervals"])
	require(integer(track["clip_count"]) == 26 && track["clip_intervals_truncated"] == true && len(clips) > 2 && len(clips) < 26, track)
	expected := []string{"Intro", "Outro"}
	for range clips[2:] {
		expected = append(expected, longName)
	}
	require(equal(labelNames(clips, "name"), expected), clips)
}

func clipEdit(track, index int, operation string, parameters ...object) object {
	fields := object{"index": index, "operation": operation}
	for _, parameter := range parameters {
		for key, value := range parameter {
			fields[key] = value
		}
	}
	return object{"track": track, "clip_edit": fields}
}

func requireClipBounds(result object, track int, bounds ...[2]float64) []object {
	intervals := objects(result["tracks"])[track]["clip_intervals"]
	require(intervals != nil, result)
	clips := objects(intervals)
	require(len(clips) == len(bounds), result, bounds)
	tolerance := 1 / num(result["sample_rate"])
	for index, clip := range clips {
		require(integer(clip["index"]) == index && str(clip["clip_id"]) != "", clip)
		require(near(num(clip["start_seconds"]), bounds[index][0], tolerance), clip)
		require(near(num(clip["end_seconds"]), bounds[index][1], tolerance), clip)
	}
	return clips
}

func checkClipEdits(s suite, legacy, folder string) {
	source := filepath.Join(folder, "clip-edits-source.aup3")
	addClipTracks(legacy, source, [][]float64{{0.75, 0}, {0.5}, {}})
	sourceHash := digest(source)
	inspected := s.mcp(object{"inputs": []string{source}, "include_clip_details": true}, mcpTool("audacity_inspect_projects"))[0]
	original := requireClipBounds(inspected, 0, [2]float64{0, 0.25}, [2]float64{0.75, 1})
	require(num(original[0]["sequence_start_seconds"]) == 0 && num(original[0]["sequence_end_seconds"]) == 0.25, original)
	require(original[0]["clip_id"] != original[1]["clip_id"], original)

	save := func(input, outputName string, edits ...object) object {
		return s.manifest([]object{{
			"input": input, "output_project": filepath.Join(folder, outputName), "edits": edits, "include_clip_details": true,
		}})[0]
	}
	reopen := func(path string) object {
		return s.manifest([]object{{"input": path, "include_clip_details": true}})[0]
	}

	moved := save(source, "clip-edits-moved.aup4",
		clipEdit(0, 0, "trim", object{"start_seconds": 0.05, "end_seconds": 0.2}),
		clipEdit(0, 0, "move", object{"start_seconds": 1.25, "destination_track": 2}),
		clipEdit(2, 0, "duplicate", object{"start_seconds": 1.75}),
	)
	requireClipBounds(moved, 0, [2]float64{0.75, 1})
	requireClipBounds(moved, 2, [2]float64{1.25, 1.4}, [2]float64{1.75, 1.9})
	reopened := reopen(str(moved["saved_project"]))
	for _, clip := range requireClipBounds(reopened, 2, [2]float64{1.25, 1.4}, [2]float64{1.75, 1.9}) {
		tolerance := 1 / num(reopened["sample_rate"])
		require(near(num(clip["start_seconds"])-num(clip["sequence_start_seconds"]), 0.05, tolerance), clip)
		require(near(num(clip["sequence_end_seconds"])-num(clip["end_seconds"]), 0.05, tolerance), clip)
	}
	restored := save(str(moved["saved_project"]), "clip-edits-restored.aup4",
		clipEdit(2, 0, "trim", object{"start_seconds": 1.2, "end_seconds": 1.45}),
	)
	requireClipBounds(restored, 2, [2]float64{1.2, 1.45}, [2]float64{1.75, 1.9})
	joined := save(str(restored["saved_project"]), "clip-edits-joined.aup4", clipEdit(2, 0, "join", object{"last_index": 1}))
	requireClipBounds(reopen(str(joined["saved_project"])), 2, [2]float64{1.2, 1.9})
	deleted := save(str(joined["saved_project"]), "clip-edits-deleted.aup4", clipEdit(2, 0, "delete"))
	requireClipBounds(reopen(str(deleted["saved_project"])), 2)

	replaced := save(source, "clip-edits-replaced.aup4",
		clipEdit(1, 0, "move", object{"start_seconds": 0.1, "destination_track": 0, "overlap": "replace"}),
	)
	clips := requireClipBounds(reopen(str(replaced["saved_project"])), 0, [2]float64{0, 0.1}, [2]float64{0.1, 0.35}, [2]float64{0.75, 1})
	require(near(num(clips[0]["sequence_end_seconds"]), 0.25, 2.5e-10), clips)
	group := save(source, "clip-edits-group.aup4",
		clipEdit(0, 0, "group", object{"members": []object{{"track": 1, "index": 0}}}),
		clipEdit(0, 0, "trim", object{"start_seconds": 0.05, "end_seconds": 0.2}),
		clipEdit(0, 0, "move", object{"start_seconds": 2}),
		clipEdit(0, 1, "duplicate", object{"start_seconds": 3}),
	)
	reopenedGroup := reopen(str(group["saved_project"]))
	left := requireClipBounds(reopenedGroup, 0, [2]float64{0.75, 1}, [2]float64{2, 2.15}, [2]float64{3, 3.15})
	right := requireClipBounds(reopenedGroup, 1, [2]float64{2.5, 2.65}, [2]float64{3.5, 3.65})
	require(left[1]["group_id"] != nil && left[1]["group_id"] == right[0]["group_id"], reopenedGroup)
	require(left[2]["group_id"] == right[1]["group_id"] && right[1]["group_id"] != left[1]["group_id"], reopenedGroup)
	ungrouped := save(str(group["saved_project"]), "clip-edits-ungrouped.aup4",
		clipEdit(1, 0, "ungroup"), clipEdit(0, 1, "delete"), clipEdit(1, 1, "delete"),
	)
	result := reopen(str(ungrouped["saved_project"]))
	requireClipBounds(result, 0, [2]float64{0.75, 1})
	_, hasGroup := requireClipBounds(result, 1, [2]float64{2.5, 2.65})[0]["group_id"]
	require(!hasGroup, result)

	stereoSource := filepath.Join(folder, "clip-edits-stereo.aup3")
	// Aligned legacy channels with the same boundaries become one stereo track.
	addClipTracks(legacy, stereoSource, [][]float64{{0}, {0}, {0.5}})
	db := openDB(stereoSource)
	doc := db.blobs("SELECT doc FROM project")[0]
	link := aup3IntegerField(8, 0)
	require(bytes.Count(doc, link) == 3, stereoSource)
	db.exec("UPDATE project SET doc = ?", bytes.Replace(doc, link, aup3IntegerField(8, 3), 1))
	db.close()
	stereo := reopen(stereoSource)
	tracks := objects(stereo["tracks"])
	require(len(tracks) == 2 && integer(tracks[0]["channels"]) == 2 && integer(tracks[1]["channels"]) == 1, stereo)

	stereoOutput := filepath.Join(folder, "clip-edits-stereo.aup4")
	stereoWAV := filepath.Join(folder, "clip-edits-stereo.wav")
	stereoResult := s.manifest([]object{{
		"input": stereoSource, "output_project": stereoOutput, "output_wav": stereoWAV, "include_clip_details": true,
		"edits": []object{clipEdit(0, 0, "move", object{"start_seconds": 0.75}), clipEdit(0, 0, "duplicate", object{"start_seconds": 1.25})},
	}})[0]
	requireClipBounds(stereoResult, 0, [2]float64{0.75, 1}, [2]float64{1.25, 1.5})
	requireClipBounds(reopen(stereoOutput), 0, [2]float64{0.75, 1}, [2]float64{1.25, 1.5})
	wave := readWAV(stereoWAV)
	require(wave.channels == 2 && len(wave.data)/(wave.channels*wave.sampleBytes) == int(1.5*float64(wave.rate)), stereoWAV)

	mismatch := s.mcp(object{"jobs": []object{{
		"input": stereoSource, "output_project": filepath.Join(folder, "clip-edits-channel-mismatch.aup4"),
		"edits": []object{clipEdit(0, 0, "move", object{"start_seconds": 1, "destination_track": 1})},
	}}}, mcpError())[0]
	require(str(mismatch["error_code"]) == "invalid_clip_edit" && equal(mismatch["published"], object{}), mismatch)

	badEdits := []struct {
		edit object
		code string
	}{
		{clipEdit(0, 9, "delete"), "clip_not_found"},
		{clipEdit(0, 0, "move", object{"start_seconds": 0.75}), "clip_overlap"},
		{clipEdit(0, 0, "trim", object{"end_seconds": 0.4}), "invalid_clip_edit"},
		{clipEdit(0, 0, "move", object{"start_seconds": 1, "destination_track": 9}), "track_not_found"},
		{clipEdit(0, 0, "group", object{"members": []object{{"track": 0, "index": 0}}}), "invalid_clip_edit"},
	}
	requests := make([]object, len(badEdits))
	for index, failure := range badEdits {
		requests[index] = object{
			"input": source, "output_project": filepath.Join(folder, fmt.Sprintf("clip-edits-bad-%d.aup4", index)),
			"edits": []object{failure.edit},
		}
	}
	failures := s.mcp(object{"jobs": requests}, mcpError())
	require(len(failures) == len(badEdits), failures)
	for index, failure := range failures {
		require(str(failure["error_code"]) == badEdits[index].code && integer(failure["edit_index"]) == 0 && equal(failure["published"], object{}), failure)
		require(!exists(str(obj(failure["requested"])["project"])), failure)
	}
	dryOutput := filepath.Join(folder, "clip-edit-dry.aup4")
	dry := s.mcp(object{"dry_run": true, "jobs": []object{{
		"input": source, "output_project": dryOutput, "include_clip_details": true,
		"edits": []object{clipEdit(0, 0, "move", object{"start_seconds": 0.2})},
	}}})[0]
	requireClipBounds(dry, 0, [2]float64{0.2, 0.45}, [2]float64{0.75, 1})
	require(!exists(dryOutput) && equal(dry["published"], object{}), dry)
	require(digest(source) == sourceHash, source)
}
