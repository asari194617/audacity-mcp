package main

import (
	"math"
	"path/filepath"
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
}
