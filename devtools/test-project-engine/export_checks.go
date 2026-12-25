package main

import (
	"bytes"
	"fmt"
	"maps"
	"path/filepath"

	"github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
)

func checkEmptyExports(s suite, source, folder string) {
	inspection := s.manifest([]object{{"input": source}})[0]
	tracks := objects(inspection["tracks"])
	require(len(tracks) == 1, inspection)
	track := tracks[0]
	require(integer(track["channels"]) == 1 && integer(track["clip_count"]) == 1, inspection)
	edits := []struct {
		kind string
		edit object
	}{
		{"clip", clipEdit(0, 0, "delete")},
		{"track", object{"track": 0, "delete": true}},
		{"range", object{"track": 0, "range_edit": object{
			"type": "delete", "start_seconds": track["start_seconds"], "end_seconds": track["end_seconds"],
		}}},
	}
	var saved, exports, reopen []object
	for _, scenario := range edits {
		path := filepath.Join(folder, fmt.Sprintf("empty-%s.aup4", scenario.kind))
		operations := []object{scenario.edit}
		saved = append(saved, object{"input": source, "output_project": path, "edits": operations})
		reopen = append(reopen, object{"input": path})
		for _, mode := range []string{"default", "configured"} {
			job := object{
				"input": source, "edits": operations,
				"output_wav": filepath.Join(folder, fmt.Sprintf("empty-%s-%s.wav", scenario.kind, mode)),
			}
			if mode == "configured" {
				job["export"] = object{"encoding": "pcm24"}
			}
			exports = append(exports, job)
		}
	}
	labeled := filepath.Join(folder, "empty-export-source-with-label.aup4")
	s.manifest([]object{{
		"input": source, "output_project": labeled,
		"label_edits": []object{
			{"operation": "create_track", "name": "Markers"},
			{"operation": "add_label", "track": 0, "start_seconds": 1, "end_seconds": 1, "text": "Marker"},
		},
	}})
	withLabel := maps.Clone(exports[0])
	withLabel["input"] = labeled
	withLabel["output_project"] = filepath.Join(folder, "empty-with-label.aup4")
	withLabel["output_wav"] = filepath.Join(folder, "empty-with-label.wav")
	exports = append(exports, withLabel)

	before := digest(source)
	const message = "The project has no audio to export."
	plan := s.projectRequest(object{"dry_run": true, "jobs": exports}, 1)
	planned := objects(plan["jobs"])
	for _, result := range planned {
		require(equal(obj(result["eligibility"])["export_wav"], object{
			"supported": false, "reason": "no_audio", "message": message,
		}), result)
	}
	for _, results := range [][]object{planned, s.manifest(exports, 1), s.mcp(object{"jobs": exports}, mcpError())} {
		require(len(results) == len(exports), results)
		for index, result := range results {
			require(result["status"] == "failed" && result["error_code"] == "no_audio", result)
			require(result["error"] == message && equal(result["published"], object{}), result)
			require(!exists(str(exports[index]["output_wav"])), result)
			if project, ok := exports[index]["output_project"]; ok {
				require(!exists(str(project)), result)
			}
		}
	}

	s.manifest(saved)
	for index, result := range s.manifest(reopen) {
		tracks := objects(result["tracks"])
		count := 1
		if edits[index].kind == "track" {
			count = 0
		}
		require(len(tracks) == count, result)
		for _, remaining := range tracks {
			require(integer(remaining["clip_count"]) == 0, result)
		}
		eligibility := obj(result["eligibility"])
		require(equal(eligibility["save_project"], object{"supported": true}), result)
		require(obj(eligibility["export_wav"])["reason"] == "no_audio", result)
	}
	require(digest(source) == before, source)
}

func checkConfigurableExport(s suite, source, folder string) {
	output := filepath.Join(folder, "configured-mix.wav")
	settings := object{
		"sample_rate": 16000, "channels": 2, "encoding": "pcm24",
		"start_seconds": 0.05, "end_seconds": 0.15, "tags": object{"title": "Selected mix"},
	}
	job := object{"input": source, "output_wav": output, "export": settings}
	batch := object{"jobs": []object{job}}
	expected := object{"frames": 1600, "channels": 2, "sample_rate": 16000, "encoding": "pcm24"}

	checked := s.cliJSON([]string{"projects", "-"}, testworkflow.CLIOptions{
		Input: jsonText(object{"jobs": []object{job}, "dry_run": true}),
	})
	require(equal(objects(checked["jobs"])[0]["export"], expected) && !exists(output), checked)

	reply := s.mcp(batch)[0]
	require(reply["status"] == "succeeded" && equal(reply["export"], expected), reply)

	wav := readWAV(output)
	require(wav.channels == 2 && wav.rate == 16000 && wav.sampleBytes == 3 && len(wav.data) == 1600*6,
		"unexpected configured WAV format", output)
	anySignal := false
	for i := 0; i < len(wav.data); i += 6 {
		left, right := wav.data[i:i+3], wav.data[i+3:i+6]
		require(bytes.Equal(left, right), "configured mono source differs between channels at frame", i/6)
		anySignal = anySignal || left[0] != 0 || left[1] != 0 || left[2] != 0
	}
	require(anySignal, "configured export was silent", output)
	require(bytes.Contains(readFile(output), []byte("INAM\x0d\x00\x00\x00Selected mix\x00")), "configured title missing", output)

	floating := filepath.Join(folder, "configured-float.wav")
	job["output_wav"], settings["encoding"], expected["encoding"] = floating, "float32", "float32"
	actual := s.cliJSON([]string{"projects", "-"}, testworkflow.CLIOptions{Input: jsonText(batch)})
	require(equal(objects(actual["jobs"])[0]["export"], expected), actual)
	probe := s.cliJSON([]string{"probe", floating}, testworkflow.CLIOptions{})
	require(probe["encoding"] == "ieee_float" && integer(probe["bit_depth"]) == 32, probe)
}
