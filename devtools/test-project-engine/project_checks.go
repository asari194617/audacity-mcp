package main

import (
	"encoding/binary"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"strings"
)

const workerLogPattern = "audacity-project-worker-*.log"

func checkClipIntervals(s suite, legacy, folder string) {
	source := filepath.Join(folder, "clip-gap.aup3")
	large := filepath.Join(folder, "clip-limit.aup3")
	empty := filepath.Join(folder, "no-clips.aup3")
	addClipTracks(legacy, source, [][]float64{{0.75, 0}})
	offsets := make([]float64, 257)
	for i := range offsets {
		offsets[i] = float64(256 - i)
	}
	addClipTracks(legacy, large, [][]float64{offsets, {0}})
	addClipTracks(legacy, empty, [][]float64{{}})
	basic := s.manifest([]object{{"input": source}})[0]
	_, hasIntervals := objects(basic["tracks"])[0]["clip_intervals"]
	require(!hasIntervals, basic)

	inspected := s.mcp(object{
		"inputs": []string{source, large, empty}, "include_clip_intervals": true,
	}, mcpTool("audacity_inspect_projects"))
	require(len(inspected) == 3, inspected)
	detailed, capped, noClips := inspected[0], inspected[1], inspected[2]
	track := objects(detailed["tracks"])[0]
	intervals := objects(track["clip_intervals"])
	require(integer(track["clip_count"]) == 2 && track["clip_intervals_truncated"] != true, track)
	require(equal(intervals, []object{
		{"start_seconds": 0, "end_seconds": 0.25},
		{"start_seconds": 0.75, "end_seconds": 1},
	}), intervals)
	tracks := objects(capped["tracks"])
	require(len(tracks) == 2, capped)
	first, second := tracks[0], tracks[1]
	require(integer(first["clip_count"]) == 257 && first["clip_intervals_truncated"] == true, first)
	cappedIntervals := objects(first["clip_intervals"])
	require(len(cappedIntervals) == 256 && integer(cappedIntervals[255]["start_seconds"]) == 255, first)
	require(integer(second["clip_count"]) == 1 && second["clip_intervals_truncated"] == true &&
		equal(second["clip_intervals"], []any{}), second)
	require(equal(objects(noClips["tracks"])[0]["clip_intervals"], []any{}), noClips)
	require(obj(obj(noClips["eligibility"])["export_wav"])["reason"] == "no_audio", noClips)

	interior := (num(intervals[1]["start_seconds"]) + num(intervals[1]["end_seconds"])) / 2
	gap := (num(intervals[0]["end_seconds"]) + num(intervals[1]["start_seconds"])) / 2
	debugDir := filepath.Join(folder, "debug-clip-errors")
	must(os.Mkdir(debugDir, 0700))
	debug := suite{cli: s.cli, env: environment(s.env, "AUDACITY_PROJECT_DEBUG_DIR="+debugDir)}
	jobs := make([]object, 0, 3)
	for i, position := range []float64{interior, gap, num(intervals[1]["start_seconds"])} {
		jobs = append(jobs, object{
			"input": source, "output_project": filepath.Join(folder, fmt.Sprintf("clip-split-%d.aup4", i)),
			"edits": []object{{"track": track["index"], "split_at_seconds": position}}, "include_clip_intervals": true,
		})
	}
	results := debug.mcp(object{"jobs": jobs})
	require(len(results) == 3, results)
	split := results[0]
	splitTrack := objects(split["tracks"])[0]
	_, hasEditIndex := split["edit_index"]
	require(integer(splitTrack["clip_count"]) == 3 && !hasEditIndex, split)
	splitIntervals := objects(splitTrack["clip_intervals"])
	require(len(splitIntervals) == 3, splitIntervals)
	left, right := splitIntervals[1], splitIntervals[2]
	require(near(num(left["end_seconds"]), interior, 1/num(split["sample_rate"])), split)
	require(left["end_seconds"] == right["start_seconds"], split)
	const splitDiagnostic = "split position must be inside an audio clip"
	for _, job := range results[1:] {
		require(job["status"] == "failed" && job["error_code"] == "invalid_split_point", job)
		require(integer(job["edit_index"]) == 0 && equal(job["published"], object{}), job)
		require(!strings.Contains(jsonText(job), splitDiagnostic), job)
		require(!exists(str(obj(job["requested"])["project"])), job)
	}
	logs, err := filepath.Glob(filepath.Join(debugDir, workerLogPattern))
	require(err == nil && len(logs) == 2, err, logs)
	for _, log := range logs {
		require(strings.Contains(string(readFile(log)), splitDiagnostic), log)
	}
}

func checkEditBoundaries(s suite, source string, tracks []object, folder string) {
	require(len(tracks) == 1 && integer(tracks[0]["clip_count"]) == 1, tracks)
	track := tracks[0]
	cases := []struct {
		name, code, diagnostic string
		edit                   object
	}{
		{
			name: "split-at-start", code: "invalid_split_point",
			diagnostic: "split position must be inside an audio clip",
			edit:       object{"track": 0, "split_at_seconds": track["start_seconds"]},
		},
		{name: "lower-limits", edit: object{"track": 0, "gain_db": -60, "pan": -1}},
		{
			name: "past-last-track", code: "track_not_found",
			diagnostic: "edit track index is outside the project's audio tracks",
			edit:       object{"track": len(tracks), "mute": true},
		},
		{
			name: "split-at-end", code: "invalid_split_point",
			diagnostic: "split position must be inside an audio clip",
			edit:       object{"track": 0, "split_at_seconds": track["end_seconds"]},
		},
		{name: "upper-limits", edit: object{"track": 0, "gain_db": 36, "pan": 1}},
	}
	original := digest(source)
	for _, transport := range []string{"cli", "mcp"} {
		destination := filepath.Join(folder, "edit-boundaries-"+transport)
		diagnostics := filepath.Join(destination, "worker-diagnostics")
		must(os.Mkdir(destination, 0755))
		must(os.Mkdir(diagnostics, 0700))
		debug := suite{cli: s.cli, env: environment(s.env, "AUDACITY_PROJECT_DEBUG_DIR="+diagnostics)}
		var jobs []object
		for _, test := range cases {
			jobs = append(jobs, object{
				"input": source, "edits": []object{{"track": 0, "name": test.name}, test.edit},
				"output_project": filepath.Join(destination, test.name+".aup4"),
				"output_wav":     filepath.Join(destination, test.name+".wav"),
			})
		}
		var results []object
		if transport == "cli" {
			results = debug.manifest(jobs, 1)
		} else {
			results = debug.mcp(object{"workers": 2, "jobs": jobs})
		}
		require(len(results) == len(cases), results)
		var savedJobs, savedTracks []object
		expectedDiagnostics := make(map[string]int)
		for i, result := range results {
			job, test := jobs[i], cases[i]
			require(result["input"] == source, result)
			_, hasEditIndex := result["edit_index"]
			_, hasSaved := result["saved_project"]
			_, hasExport := result["exported_wav"]
			if test.diagnostic != "" {
				expectedDiagnostics[test.diagnostic]++
				require(result["status"] == "failed" && result["error_code"] == test.code, test.name, result)
				require(integer(result["edit_index"]) == 1 && equal(result["published"], object{}), result)
				require(!strings.Contains(jsonText(result), test.diagnostic), result)
				require(!hasSaved && !hasExport, result)
				require(!exists(str(job["output_project"])) && !exists(str(job["output_wav"])), job)
				continue
			}
			_, hasError := result["error"]
			require(!hasError && !hasEditIndex, result)
			require(result["saved_project"] == job["output_project"] && result["exported_wav"] == job["output_wav"], result)
			require(peak(str(result["exported_wav"])) > 0, result)
			expectedTrack := maps.Clone(track)
			expectedTrack["name"] = test.name
			expectedTrack["gain_linear"] = math.Pow(10, num(test.edit["gain_db"])/20)
			expectedTrack["pan"] = test.edit["pan"]
			savedJobs = append(savedJobs, object{"input": result["saved_project"]})
			savedTracks = append(savedTracks, expectedTrack)
		}

		logs, err := filepath.Glob(filepath.Join(diagnostics, workerLogPattern))
		require(err == nil, err)
		foundDiagnostics := make(map[string]int)
		totalExpected := 0
		for diagnostic, count := range expectedDiagnostics {
			totalExpected += count
			for _, log := range logs {
				if strings.Contains(string(readFile(log)), diagnostic) {
					foundDiagnostics[diagnostic]++
				}
			}
		}
		require(len(logs) == totalExpected && maps.Equal(foundDiagnostics, expectedDiagnostics), logs)

		reopened := s.manifest(savedJobs)
		require(len(reopened) == len(savedJobs), reopened)
		for i, result := range reopened {
			tracks := objects(result["tracks"])
			require(result["input"] == savedJobs[i]["input"] && len(tracks) == 1, result)
			actual, expected := tracks[0], savedTracks[i]
			gain := num(expected["gain_linear"])
			require(near(num(actual["gain_linear"]), gain, 1e-5*gain), actual)
			for _, field := range []string{"name", "pan", "clip_count", "start_seconds", "end_seconds"} {
				require(equal(actual[field], expected[field]), field, actual, expected)
			}
		}
		stagingPaths, err := filepath.Glob(filepath.Join(destination, ".audacity-project-*"))
		require(err == nil && len(stagingPaths) == 0, err, stagingPaths)
		require(digest(source) == original, source)
	}
}

func checkLiveWAL(s suite, legacy, reference, folder string) {
	source := filepath.Join(folder, "live.aup3")
	copyFile(legacy, source)
	db := openDB(source)
	defer db.close()
	mode := db.blobs("PRAGMA journal_mode=WAL")
	require(len(mode) == 1 && string(mode[0]) == "wal", mode)
	db.exec("PRAGMA wal_autocheckpoint=0")
	original := digest(source)
	samples := db.blobs("SELECT samples FROM sampleblocks WHERE blockid=1")
	require(len(samples) == 1 && len(samples[0])%4 == 0, source)
	boosted := samples[0]
	for offset := 0; offset < len(boosted); offset += 4 {
		value := math.Float32frombits(binary.LittleEndian.Uint32(boosted[offset:]))
		binary.LittleEndian.PutUint32(boosted[offset:], math.Float32bits(value*2))
	}
	db.exec("BEGIN")
	db.exec("UPDATE sampleblocks SET samples=? WHERE blockid=1", boosted)
	db.exec("COMMIT")
	db.exec("BEGIN")
	db.exec("UPDATE sampleblocks SET samples=zeroblob(length(samples)) WHERE blockid=1")

	jobs := make([]object, 0, 2)
	for i := range 2 {
		jobs = append(jobs, object{"input": source, "output_wav": filepath.Join(folder, fmt.Sprintf("live-%d.wav", i))})
	}
	for _, job := range s.manifest(jobs) {
		ratio := peak(str(job["exported_wav"])) / peak(reference)
		require(1.9 < ratio && ratio < 2.1, job)
	}
	require(digest(source) == original, source)
	db.exec("ROLLBACK")
}

func checkScopedProjects(s suite, legacy, folder string) {
	sourceRoot, outputRoot := filepath.Join(folder, "read-root"), filepath.Join(folder, "output-root")
	must(os.Mkdir(sourceRoot, 0755))
	must(os.Mkdir(outputRoot, 0755))
	source := filepath.Join(sourceRoot, "closed.aup3")
	copyFile(legacy, source)
	saved, exported := filepath.Join(outputRoot, "saved.aup4"), filepath.Join(outputRoot, "exported.wav")
	results := s.mcp(object{"jobs": []object{
		{"input": source, "output_project": saved, "output_wav": exported},
		{"input": legacy, "output_wav": filepath.Join(outputRoot, "denied.wav")},
	}}, mcpFlags("--read-root", sourceRoot, "--output-root", outputRoot))
	require(len(results) == 2, results)
	allowed, denied := results[0], results[1]
	_, hasError := allowed["error"]
	require(!hasError && allowed["saved_project"] == saved, allowed)
	outputs, err := os.ReadDir(outputRoot)
	require(err == nil && len(outputs) == 2 && peak(exported) > 0, err, outputs)
	require(strings.Contains(str(denied["error"]), "outside configured roots"), denied)
	inputs, err := os.ReadDir(sourceRoot)
	require(err == nil, err)
	require(digest(source) == digest(legacy) && len(inputs) == 1 && inputs[0].Name() == "closed.aup3", inputs)
}
