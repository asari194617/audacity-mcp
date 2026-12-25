package main

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"slices"

	"github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
)

func checkProjectCreation(s suite, folder string) {
	folder = filepath.Join(folder, "project-creation")
	sources := filepath.Join(folder, "sources")
	outputs := filepath.Join(folder, "outputs")
	for _, dir := range []string{sources, outputs} {
		must(os.MkdirAll(dir, 0o700))
	}
	mono := filepath.Join(sources, "mono.wav")
	stereo := filepath.Join(sources, "stereo.wav")
	writeTone(mono, 8000, 1)
	writeTone(stereo, 48000, 2)
	before := [2]string{digest(mono), digest(stereo)}

	emptyPath := filepath.Join(outputs, "empty.aup4")
	empty := s.manifest([]object{{"create_sample_rate": 44100, "output_project": emptyPath}})[0]
	reopenedEmpty := s.manifest([]object{{"input": emptyPath}})[0]
	for _, result := range []object{empty, reopenedEmpty} {
		require(integer(result["sample_rate"]) == 44100 && equal(result["tracks"], []object{}), result)
		eligibility := obj(result["eligibility"])
		require(obj(eligibility["save_project"])["supported"] == true, result)
		require(obj(eligibility["export_wav"])["reason"] == "no_audio", result)
	}

	project := filepath.Join(outputs, "created.aup4")
	export := filepath.Join(outputs, "created.wav")
	job := object{
		"create_sample_rate": 48000,
		"imports": []object{
			{"input": mono, "start_seconds": 0.5, "name": "Dialogue"},
			{"input": stereo, "start_seconds": 0.125, "name": "Music"},
			{"input": mono, "track": 0, "start_seconds": 1, "name": "Second line"},
		},
		"edits":                  []object{{"track": 0, "gain_db": -3}},
		"include_clip_intervals": true,
		"output_project":         project,
		"output_wav":             export,
	}
	plan := object{"dry_run": true, "jobs": []object{job}}
	dry := objects(s.cliJSON([]string{"projects", "-"}, testworkflow.CLIOptions{Input: jsonText(plan)})["jobs"])[0]
	require(equal(dry["published"], object{}) && !exists(project) && !exists(export), dry)
	checks := make(map[string]string)
	for _, item := range objects(dry["checks"]) {
		checks[str(item["name"])] = str(item["status"])
	}
	require(checks["imports"] == "passed", dry)
	created := s.mcp(object{"jobs": []object{job}}, mcpFlags("--read-root", sources, "--output-root", outputs))[0]
	require(created["saved_project"] == project && created["exported_wav"] == export, created)
	reopened := s.manifest([]object{{"input": project, "include_clip_intervals": true}})[0]
	for _, result := range []object{dry, created, reopened} {
		tracks := objects(result["tracks"])
		require(integer(result["sample_rate"]) == 48000 && len(tracks) == 2, result)
		dialogue, music := tracks[0], tracks[1]
		require(dialogue["name"] == "Dialogue" && integer(dialogue["channels"]) == 1, dialogue)
		require(integer(dialogue["clip_count"]) == 2 && len(array(dialogue["clip_intervals"])) == 2, dialogue)
		require(equal(dialogue["clip_intervals"], []object{
			{"start_seconds": 0.5, "end_seconds": 0.75},
			{"start_seconds": 1, "end_seconds": 1.25},
		}), dialogue)
		require(music["name"] == "Music" && integer(music["channels"]) == 2, music)
		require(near(num(music["start_seconds"]), 0.125, 0.125e-9) &&
			near(num(music["end_seconds"]), 0.375, 0.375e-9), music)
		gain := math.Pow(10, -3.0/20)
		require(near(num(dialogue["gain_linear"]), gain, gain*1e-6), dialogue)
	}
	wave := readWAV(export)
	require(wave.rate == 48000 && wave.channels == 2, export, wave.rate, wave.channels)
	frames := len(wave.data) / (wave.channels * wave.sampleBytes)
	require(frames >= 59999 && frames <= 60001, export, frames)
	require(slices.ContainsFunc(wave.data, func(value byte) bool { return value != 0 }), export)

	bad := filepath.Join(sources, "invalid.wav")
	writeFile(bad, []byte("not audio"))
	partial := filepath.Join(outputs, "partial.aup4")
	for _, tc := range []struct {
		second object
		code   string
	}{
		{object{"input": mono, "track": 0, "start_seconds": 0.125}, "import_overlap"},
		{object{"input": bad}, "invalid_import_audio"},
		{object{"input": stereo, "track": 0, "start_seconds": 1}, "invalid_import_track"},
	} {
		failedJob := object{
			"create_sample_rate": 48000,
			"output_project":     partial,
			"imports":            []object{{"input": mono}, tc.second},
		}
		failed := s.manifest([]object{failedJob}, 1)[0]
		require(failed["error_code"] == tc.code && integer(failed["import_index"]) == 1, failed)
		require(equal(failed["published"], object{}) && !exists(partial), failed)
		dryFailure := objects(s.cliJSON([]string{"projects", "-"}, testworkflow.CLIOptions{
			Input: jsonText(object{"dry_run": true, "jobs": []object{failedJob}}), Status: 1,
		})["jobs"])[0]
		require(dryFailure["error_code"] == tc.code && integer(dryFailure["import_index"]) == 1, dryFailure)
		require(equal(dryFailure["published"], object{}) && !exists(partial), dryFailure)
	}

	originalProject := readFile(project)
	occupied := s.manifest([]object{job}, 1)[0]
	require(occupied["error_code"] == "output_exists" && bytes.Equal(readFile(project), originalProject), occupied)
	require(before == [2]string{digest(mono), digest(stereo)}, "import changed the input audio")

	appended := filepath.Join(outputs, "appended.aup4")
	result := s.manifest([]object{{
		"input": project, "output_project": appended,
		"imports": []object{{"input": mono, "track": 0, "start_seconds": 2}},
	}})[0]
	require(integer(objects(result["tracks"])[0]["clip_count"]) == 3 &&
		bytes.Equal(readFile(project), originalProject), result)
}
