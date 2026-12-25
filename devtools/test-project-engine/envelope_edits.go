package main

import (
	"fmt"
	"math"
	"path/filepath"
	"time"

	"github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
)

func envelopeEdit(clip int, operation string, time float64, parameters ...object) object {
	settings := object{"clip_index": clip, "operation": operation, "time_seconds": time}
	for _, parameter := range parameters {
		for key, value := range parameter {
			settings[key] = value
		}
	}
	return object{"track": 0, "envelope_edit": settings}
}

func envelopeSamples(path string, frames int) []int16 {
	wave := readWAV(path)
	require(wave.channels == 1 && wave.rate == 44100 && wave.sampleBytes == 2, path)
	samples := wave.samples()
	require(len(samples) == frames, path, len(samples), frames)
	return samples
}

func firstEnvelopeClip(result object) object {
	tracks := objects(result["tracks"])
	require(len(tracks) == 1, result)
	clips := objects(tracks[0]["clip_intervals"])
	require(len(clips) == 1, result)
	return clips[0]
}

func checkEnvelopes(s suite, legacy, reference, folder string) {
	original := digest(legacy)
	saved := filepath.Join(folder, "envelope.aup4")
	rendered := filepath.Join(folder, "envelope.wav")
	reopenedWave := filepath.Join(folder, "envelope-reopened.wav")
	edits := []object{
		{"track": 0, "gain_db": 20 * math.Log10(0.5)},
		envelopeEdit(0, "set", 0, object{"gain_linear": 0.25}),
		envelopeEdit(0, "set", 0.0625, object{"gain_linear": 0.25}),
		envelopeEdit(0, "set", 0.125, object{"gain_linear": 0.75}),
		envelopeEdit(0, "set", 0.125, object{"gain_linear": 0.5}),
		envelopeEdit(0, "move", 0.125, object{"to_time_seconds": 0.1875}),
		envelopeEdit(0, "set", 0.21875, object{"gain_linear": 0.8}),
		envelopeEdit(0, "remove", 0.21875),
		envelopeEdit(0, "set", 0.25, object{"gain_linear": 0.5}),
	}
	job := object{
		"input": legacy, "output_project": saved, "output_wav": rendered,
		"include_envelopes": true, "edits": edits,
	}
	dry := s.projectRequest(object{"dry_run": true, "jobs": []object{job}}, 0)
	result := objects(dry["jobs"])[0]
	require(str(result["status"]) == "succeeded" && equal(result["published"], object{}), result)
	require(!exists(saved) && !exists(rendered), job)

	result = func() object {
		client, err := testworkflow.StartMCP(s.cli, s.env, "envelope-edit", "--enable-file-output")
		must(err)
		defer func() { must(client.Close()) }()
		capabilities, err := client.Call("audacity_capabilities", object{}, testworkflow.Timeout(90*time.Second))
		must(err)
		worker := obj(obj(obj(capabilities["structuredContent"])["projects"])["worker"])
		hasEnvelopeFeature := false
		for _, feature := range array(worker["features"]) {
			if str(feature) == "envelope_edits" {
				hasEnvelopeFeature = true
				break
			}
		}
		require(hasEnvelopeFeature, capabilities)
		reply, err := client.Call("audacity_process_projects", object{"jobs": []object{job}}, testworkflow.Timeout(90*time.Second))
		must(err)
		require(reply["isError"] != true, reply)
		jobs := objects(obj(reply["structuredContent"])["jobs"])
		require(len(jobs) == 1 && str(jobs[0]["status"]) == "succeeded", reply)
		return jobs[0]
	}()

	expectedPoints := []object{
		{"time_seconds": 0, "gain_linear": 0.25},
		{"time_seconds": 0.0625, "gain_linear": 0.25},
		{"time_seconds": 0.1875, "gain_linear": 0.5},
		{"time_seconds": 0.25, "gain_linear": 0.5},
	}
	checkPoints := func(inspection object) {
		clip := firstEnvelopeClip(inspection)
		require(equal(clip["envelope_points"], expectedPoints), clip)
		require(clip["envelope_points_truncated"] != true, clip)
		require(str(clip["envelope_interpolation"]) == "exponential", clip)
		require(num(clip["envelope_default_gain"]) == 1, clip)
		require(num(clip["envelope_duration_seconds"]) == 0.25, clip)
	}
	checkPoints(result)
	reopened := s.mcp(object{"inputs": []string{saved}, "include_envelopes": true}, mcpTool("audacity_inspect_projects"))[0]
	checkPoints(reopened)
	result = s.manifest([]object{{"input": saved, "output_wav": reopenedWave, "include_envelopes": true}})[0]
	checkPoints(result)

	tone := envelopeSamples(reference, 11025)
	expected := make([]float64, len(tone))
	for index, value := range tone {
		time := float64(index) / 44100
		fraction := min(1, max(0, (time-0.0625)/0.125))
		// Wave envelopes interpolate exponentially. Track gain is independent.
		expected[index] = float64(value) * (0.25 * math.Exp2(fraction) * 0.5)
	}
	for _, path := range []string{rendered, reopenedWave} {
		// Allow small differences caused by independent PCM dithering.
		var difference float64
		for index, sample := range envelopeSamples(path, 11025) {
			difference = max(difference, math.Abs(float64(sample)-expected[index]))
		}
		require(difference < 32, path, difference)
	}

	// A nonzero project offset confirms point times are sequence-local.
	offset := filepath.Join(folder, "envelope-offset.aup3")
	shifted := filepath.Join(folder, "envelope-shifted.wav")
	addClipTracks(legacy, offset, [][]float64{{0.75}})
	result = s.manifest([]object{{
		"input": offset, "output_wav": shifted, "include_envelopes": true,
		"edits": []object{envelopeEdit(0, "set", 0, object{"gain_linear": 0.5})},
	}})[0]
	clip := firstEnvelopeClip(result)
	require(num(clip["start_seconds"]) == 0.75 && equal(clip["envelope_points"], []object{
		{"time_seconds": 0, "gain_linear": 0.5},
	}), clip)
	actual := envelopeSamples(shifted, 44100)
	require(pcmPeak(actual[:33075]) < 32, shifted)
	var difference float64
	for index, sample := range actual[33075:] {
		difference = max(difference, math.Abs(float64(sample)-float64(tone[index])*0.5))
	}
	require(difference < 32, shifted, difference)

	// Moving and trimming retain sequence-local points. Stretch rescales
	// their times, including the points hidden by trim.
	transformed := filepath.Join(folder, "envelope-transformed.aup4")
	result = s.manifest([]object{{
		"input": saved, "output_project": transformed, "include_envelopes": true,
		"edits": []object{
			clipEdit(0, 0, "trim", object{"start_seconds": 0.05}),
			clipEdit(0, 0, "move", object{"start_seconds": 0.5}),
			{"track": 0, "clip_pitch": object{"index": 0, "tempo_ratio": 0.5}},
		},
	}})[0]
	clip = firstEnvelopeClip(result)
	require(near(num(clip["start_seconds"]), 0.5, 1.0/44100), clip)
	require(near(num(clip["sequence_start_seconds"]), 0.4, 1.0/44100), clip)
	require(num(clip["envelope_duration_seconds"]) == 0.5, clip)
	transformedPoints := make([]object, len(expectedPoints))
	for i, point := range expectedPoints {
		transformedPoints[i] = object{"time_seconds": 2 * num(point["time_seconds"]), "gain_linear": point["gain_linear"]}
	}
	require(equal(clip["envelope_points"], transformedPoints), clip)
	reopened = s.manifest([]object{{"input": transformed, "include_envelopes": true}})[0]
	require(equal(firstEnvelopeClip(reopened)["envelope_points"], clip["envelope_points"]), reopened)

	var rejectedJobs []object
	for index, edit := range []object{
		envelopeEdit(0, "set", 1, object{"gain_linear": 0.5}),
		envelopeEdit(0, "remove", 0.03125),
		envelopeEdit(0, "move", 0, object{"to_time_seconds": 0.0625}),
		envelopeEdit(1, "set", 0, object{"gain_linear": 0.5}),
	} {
		rejectedJobs = append(rejectedJobs, object{
			"input": saved, "output_project": filepath.Join(folder, fmt.Sprintf("rejected-envelope-%d.aup4", index)), "edits": []object{edit},
		})
	}
	rejected := objects(s.projectRequest(object{"jobs": rejectedJobs}, 1)["jobs"])
	require(len(rejected) == len(rejectedJobs), rejected)
	for _, failure := range rejected {
		require(str(failure["status"]) == "failed" && str(failure["error_code"]) == "invalid_envelope_point", failure)
		require(integer(failure["edit_index"]) == 0 && equal(failure["published"], object{}), failure)
	}
	planned := objects(s.projectRequest(object{"dry_run": true, "jobs": rejectedJobs}, 1)["jobs"])
	require(len(planned) == len(rejectedJobs), planned)
	for _, failure := range planned {
		require(str(failure["error_code"]) == "invalid_envelope_point" && integer(failure["edit_index"]) == 0, failure)
		failedEdit := false
		for _, check := range objects(failure["checks"]) {
			if str(check["name"]) == "edits" && str(check["status"]) == "failed" {
				failedEdit = true
				break
			}
		}
		require(failedEdit, failure)
	}
	rejectedFiles, err := filepath.Glob(filepath.Join(folder, "rejected-envelope-*.aup4"))
	require(err == nil && len(rejectedFiles) == 0, err, rejectedFiles)
	require(digest(legacy) == original, legacy)
}
