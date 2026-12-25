package main

import (
	"maps"
	"math"
	"path/filepath"

	"github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
)

func synchronizedRangeEdit(kind string, parameters object) object {
	move := object{"type": kind, "additional_tracks": []int{1}}
	for key, value := range parameters {
		move[key] = value
	}
	return object{"track": 0, "range_edit": move}
}

func checkRangeEdits(s suite, legacy, folder string) {
	source := filepath.Join(folder, "range-edit-source.aup3")
	saved := filepath.Join(folder, "range-edit-result.aup4")
	output := filepath.Join(folder, "range-edit-result.wav")
	addClipTracks(legacy, source, [][]float64{{0, 0.5}, {0, 0.5}})
	before := digest(source)

	job := object{
		"input": source, "output_project": saved, "output_wav": output,
		"include_clip_intervals": true,
		"edits": []object{
			synchronizedRangeEdit("split_delete", object{"start_seconds": 0.05, "end_seconds": 0.1}),
			synchronizedRangeEdit("delete", object{"start_seconds": 0.25, "end_seconds": 0.5}),
			synchronizedRangeEdit("copy_from_range", object{"start_seconds": 0, "end_seconds": 0.05, "at_seconds": 0.5, "source_track": 1}),
			synchronizedRangeEdit("insert_silence", object{"at_seconds": 0.25, "duration_seconds": 0.05}),
			synchronizedRangeEdit("cut_and_paste", object{"start_seconds": 0.55, "end_seconds": 0.6, "at_seconds": 0}),
			synchronizedRangeEdit("silence", object{"start_seconds": 0, "end_seconds": 0.05}),
		},
	}
	preflight := s.projectRequest(object{"dry_run": true, "jobs": []object{job}}, 0)
	require(str(preflight["status"]) == "succeeded", preflight)
	require(!exists(saved) && !exists(output), job)
	edited := s.mcp(object{"jobs": []object{job}})[0]
	reopened := s.manifest([]object{{"input": saved, "include_clip_intervals": true}})[0]
	expected := [][2]float64{{0, 0.05}, {0.05, 0.1}, {0.15, 0.3}, {0.3, 0.35}, {0.35, 0.6}}
	for _, project := range []object{edited, reopened} {
		tracks := array(project["tracks"])
		require(len(tracks) == 2, project)
		tolerance := 1 / num(project["sample_rate"])
		for _, track := range tracks {
			clips := array(obj(track)["clip_intervals"])
			require(len(clips) == len(expected), project)
			for index, item := range clips {
				clip := obj(item)
				require(math.Abs(num(clip["start_seconds"])-expected[index][0]) <= tolerance, project)
				require(math.Abs(num(clip["end_seconds"])-expected[index][1]) <= tolerance, project)
			}
		}
	}

	wave := readWAV(output)
	samples := wave.samples()
	frames := len(samples) / wave.channels
	require(math.Abs(float64(frames)-math.RoundToEven(0.6*float64(wave.rate))) <= 1, output)
	prefix := int(math.RoundToEven(0.05*float64(wave.rate))) * wave.channels
	// Audacity dithers PCM16 output, including otherwise silent intervals.
	require(pcmPeak(samples[:prefix]) <= 16, output)
	require(pcmPeak(samples[prefix:]) > 100, output)
	require(digest(source) == before, source)

	invalid := s.manifest([]object{{
		"input": source, "output_project": filepath.Join(folder, "range-edit-invalid.aup4"),
		"edits": []object{synchronizedRangeEdit("delete", object{"start_seconds": 0, "end_seconds": 5})},
	}}, 1)[0]
	require(str(invalid["error_code"]) == "invalid_range_edit" && num(invalid["edit_index"]) == 0, invalid)
	require(!exists(str(obj(invalid["requested"])["project"])), invalid)

	checkRangeLabelSync(s, legacy, folder)
}

func checkRangeLabelSync(s suite, legacy, folder string) {
	audio := filepath.Join(folder, "range-label-audio.aup3")
	source := filepath.Join(folder, "range-label-source.aup4")
	saved := filepath.Join(folder, "range-label-result.aup4")
	starts := []float64{0.25, 0.5, 0.75, 1}
	addClipTracks(legacy, audio, [][]float64{starts, starts, {0.25, 1}})
	labels := []struct {
		text       string
		start, end float64
	}{
		{"before", 0.125, 0.125},
		{"start", 0.25, 0.25},
		{"inside", 0.375, 0.375},
		{"end", 0.5, 0.5},
		{"insertion point", 0.75, 0.75},
		{"α", 1, 1},
		{"after", 1.125, 1.125},
		{"before region", 0.125, 0.25},
		{"trim end", 0.125, 0.375},
		{"trim start", 0.375, 0.75},
		{"contained", 0.25, 0.5},
		{"insertion region", 0.75, 1},
	}
	labelInput := filepath.Join(folder, "range-label-spectral.txt")
	writeFile(labelInput, []byte("0.125\t0.875\tspanning\n\\\t100\t500\n"))
	var labelEdits []object
	for _, name := range []string{"Chapters", "Fixed", "Notes"} {
		labelEdits = append(labelEdits, object{"operation": "create_track", "name": name})
	}
	for track := range 3 {
		for _, label := range labels {
			labelEdits = append(labelEdits, object{
				"operation": "add_label", "track": track, "text": label.text,
				"start_seconds": label.start, "end_seconds": label.end,
			})
		}
	}
	for track := range 3 {
		labelEdits = append(labelEdits, object{"operation": "import_labels", "track": track, "input": labelInput})
	}
	seed := s.manifest([]object{{
		"input": audio, "output_project": source, "include_labels": true,
		"include_clip_intervals": true, "label_edits": labelEdits,
	}})[0]
	before := digest(source)

	deleteRange := object{"start_seconds": 0.25, "end_seconds": 0.5}
	insert := object{"at_seconds": 0.5, "duration_seconds": 0.25}
	copyRange := object{"start_seconds": 0.25, "end_seconds": 0.5, "at_seconds": 0.75, "source_track": 1}
	move := object{"start_seconds": 1, "end_seconds": 1.25, "at_seconds": 0.25}
	timelineEdit := func(kind string, rangeEdit object, targets ...int) object {
		fields := maps.Clone(rangeEdit)
		fields["sync_label_tracks"] = targets
		return synchronizedRangeEdit(kind, fields)
	}
	edits := []object{
		timelineEdit("delete", deleteRange, 0, 2),
		timelineEdit("insert_silence", insert, 0, 2),
		timelineEdit("copy_from_range", copyRange, 0, 2),
		timelineEdit("cut_and_paste", move, 0, 2),
	}
	job := object{
		"input": source, "output_project": saved, "include_labels": true,
		"include_clip_intervals": true, "edits": edits,
	}
	timestamps := func(project object, track int) map[string][2]float64 {
		labels := objects(objects(project["label_tracks"])[track]["labels"])
		times := make(map[string][2]float64, len(labels))
		for _, label := range labels {
			times[str(label["text"])] = [2]float64{num(label["start_seconds"]), num(label["end_seconds"])}
		}
		return times
	}
	dryRun := func(edits []object, status int) object {
		request := maps.Clone(job)
		request["edits"] = edits
		plan := s.projectRequest(object{"dry_run": true, "jobs": []object{request}}, status)
		require(!exists(saved), plan)
		return objects(plan["jobs"])[0]
	}
	history := func(action string, previous, options object) object {
		request := object{"action": action}
		if previous != nil {
			request = historyTransition(previous, action, nil)
		}
		request["include_project_details"], request["include_labels"] = true, true
		maps.Copy(request, options)
		result := s.cliJSON([]string{"project-history", "-"}, testworkflow.CLIOptions{Input: jsonText(request)})
		require(result["status"] == "succeeded", result)
		return result
	}

	start := history("begin", nil, object{
		"input": source, "output_project": filepath.Join(folder, "range-label-history-start.aup4"),
	})
	defaultDelete := maps.Clone(deleteRange)
	defaultDelete["type"] = "delete"
	defaultPlan := dryRun([]object{{"track": 0, "range_edit": defaultDelete}}, 0)
	require(equal(defaultPlan["label_tracks"], seed["label_tracks"]), defaultPlan)

	deleted := dryRun(edits[:1], 0)
	expectedAfterDelete := map[string][2]float64{
		"before": {0.125, 0.125}, "end": {0.25, 0.25}, "insertion point": {0.5, 0.5},
		"α": {0.75, 0.75}, "after": {0.875, 0.875}, "before region": {0.125, 0.25},
		"trim end": {0.125, 0.25}, "trim start": {0.25, 0.5}, "spanning": {0.125, 0.625},
		"insertion region": {0.5, 0.75},
	}
	require(maps.Equal(timestamps(deleted, 0), expectedAfterDelete), deleted)

	inserted := timestamps(dryRun(edits[:2], 0), 0)
	require(inserted["trim start"] == [2]float64{0.25, 0.5}, inserted)
	require(inserted["insertion point"] == [2]float64{0.75, 0.75}, inserted)
	require(inserted["insertion region"] == [2]float64{0.75, 1}, inserted)
	require(inserted["spanning"] == [2]float64{0.125, 0.875}, inserted)

	invalidEdits := []object{edits[0], timelineEdit("insert_silence", insert, 3)}
	invalid := dryRun(invalidEdits, 1)
	require(invalid["error_code"] == "label_track_not_found" && integer(invalid["edit_index"]) == 1, invalid)
	checks := map[string]any{}
	for _, check := range objects(invalid["checks"]) {
		checks[str(check["name"])] = check["status"]
	}
	require(checks["project"] == "passed" && checks["edits"] == "failed", checks)

	preflight := dryRun(edits, 0)
	rejected := filepath.Join(folder, "range-label-invalid.aup4")
	badJob := maps.Clone(job)
	badJob["edits"], badJob["label_track"], badJob["output_project"] = invalidEdits, 0, rejected
	failure := s.manifest([]object{badJob}, 1)[0]
	require(failure["error_code"] == "label_track_not_found" && integer(failure["edit_index"]) == 1 && !exists(rejected), failure)
	result := s.mcp(object{"jobs": []object{job}})[0]
	reopened := s.manifest([]object{{
		"input": saved, "include_labels": true, "include_clip_intervals": true,
	}})[0]
	expected := map[string][2]float64{
		"before": {0.125, 0.125}, "end": {0.5, 0.5}, "α": {1.25, 1.25},
		"after": {1.375, 1.375}, "before region": {0.125, 0.25}, "trim end": {0.125, 0.25},
		"trim start": {0.5, 0.75}, "spanning": {0.125, 1.25},
	}
	for _, checked := range []object{preflight, result, reopened} {
		require(equal(checked["label_tracks"], preflight["label_tracks"]), checked)
		labelTracks := objects(checked["label_tracks"])
		require(equal(labelTracks[1], objects(seed["label_tracks"])[1]), checked)
		for _, index := range []int{0, 2} {
			require(maps.Equal(timestamps(checked, index), expected), checked)
			for _, label := range objects(labelTracks[index]["labels"]) {
				if label["text"] == "spanning" {
					require(num(label["low_hz"]) == 100 && num(label["high_hz"]) == 500, label)
				}
			}
		}
		tracks := objects(checked["tracks"])
		seedTracks := objects(seed["tracks"])
		require(equal(tracks[0]["clip_intervals"], tracks[1]["clip_intervals"]) &&
			!equal(tracks[0]["clip_intervals"], seedTracks[0]["clip_intervals"]), checked)
		require(equal(tracks[2]["clip_intervals"], seedTracks[2]["clip_intervals"]), checked)
	}

	changed := history("apply", start, object{
		"output_project": filepath.Join(folder, "range-label-history-edited.aup4"), "edits": edits,
	})
	undone := history("undo", changed, nil)
	redone := history("redo", undone, nil)
	require(equal(obj(undone["project_details"])["label_tracks"], seed["label_tracks"]), undone)
	require(equal(obj(redone["project_details"])["label_tracks"], preflight["label_tracks"]), redone)
	require(digest(source) == before, source)
}
