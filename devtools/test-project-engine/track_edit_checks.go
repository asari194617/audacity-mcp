package main

import (
	"maps"
	"path/filepath"

	"github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
)

func checkTrackEdits(s suite, legacy, reference, folder string) {
	source := filepath.Join(folder, "track-edit-source.aup3")
	saved := filepath.Join(folder, "track-edit-saved.aup4")
	mixed := filepath.Join(folder, "track-edit-mix.wav")
	addClipTracks(legacy, source, [][]float64{{0}, {0.5}, {0.75}})
	original := digest(source)
	edits := []object{
		{"track": 1, "duplicate": true},
		{"track": 2, "move_to": 0},
		{"track": 2, "delete": true},
		{"track": 2, "move_to": 1},
		{"create_channels": 2, "name": "Empty stereo"},
		{"create_channels": 1, "name": "Empty mono"},
		{"track": 0, "solo": true, "mute": true},
		{"track": 1, "mute": true},
	}
	job := object{
		"input": source, "output_project": saved, "output_wav": mixed,
		"edits": edits, "include_clip_intervals": true,
	}
	result := s.mcp(object{"jobs": []object{job}})[0]
	tracks := objects(result["tracks"])
	require(len(tracks) == 5, tracks)
	channels, clips := []int{1, 1, 1, 2, 1}, []int{1, 1, 1, 0, 0}
	for i, track := range tracks {
		require(integer(track["index"]) == i && integer(track["channels"]) == channels[i] &&
			integer(track["clip_count"]) == clips[i] && track["solo"] == (i == 0) && track["mute"] == (i < 2), tracks)
	}
	for i, start := range []float64{0.5, 0.75, 0} {
		require(num(tracks[i]["start_seconds"]) == start && tracks[i]["name"] == tracks[0]["name"], tracks)
	}
	require(tracks[3]["name"] == "Empty stereo" && tracks[4]["name"] == "Empty mono", tracks)

	reopened := s.manifest([]object{{"input": saved, "include_clip_intervals": true}})[0]
	require(equal(reopened["tracks"], tracks), reopened)

	tone := stemSamples(reference, 1, 11025)
	// Saved solo takes precedence even when the soloed track is muted.
	checkStereoMix(mixed, tone, 22050, 1, 1)
	cleared := filepath.Join(folder, "track-edit-clear-solo.wav")
	s.manifest([]object{{"input": saved, "output_wav": cleared, "edits": []object{{"track": 0, "solo": false}}}})
	checkStereoMix(cleared, tone, 0, 1, 1)

	// Stem export overrides saved mute and solo and retains the common layout.
	stem := filepath.Join(folder, "track-edit-muted-stem.wav")
	batch := object{"input": saved, "stems": []object{{"track": 1, "output_wav": stem}}}
	s.cliJSON([]string{"stems", "-"}, testworkflow.CLIOptions{Input: jsonText(batch)})
	checkStereoMix(stem, tone, 33075, 1, 1)

	invalid := []object{
		{
			"input": source, "output_project": filepath.Join(folder, "track-edit-missing.aup4"),
			"edits": []object{{"track": 2, "delete": true}, {"track": 2, "solo": true}},
		},
		{
			"input": source, "output_project": filepath.Join(folder, "track-edit-position.aup4"),
			"edits": []object{{"track": 1, "move_to": 3}},
		},
	}
	actual := s.manifest(invalid, 1)
	for i, code := range []string{"track_not_found", "invalid_track_position"} {
		failure := actual[i]
		require(failure["error_code"] == code && integer(failure["edit_index"]) == 1-i, failure)
		require(len(obj(failure["published"])) == 0 && !exists(str(obj(failure["requested"])["project"])), failure)
	}

	plan := maps.Clone(job)
	plan["output_project"], plan["output_wav"] = filepath.Join(folder, "track-edit-dry.aup4"), ""
	check := s.cliJSON([]string{"projects", "-"}, testworkflow.CLIOptions{
		Input: jsonText(object{"dry_run": true, "jobs": []object{plan}}),
	})
	dryRun := objects(check["jobs"])[0]
	require(equal(dryRun["tracks"], tracks) && len(obj(dryRun["published"])) == 0, dryRun)
	require(!exists(str(plan["output_project"])) && digest(source) == original, plan)
}
