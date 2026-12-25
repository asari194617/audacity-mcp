package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
)

func builtinRealtimeID(name string) string {
	return "Effect_Audacity_Audacity_" + name + "_Built-in Effect: " + name
}

func checkRealtimeEffects(s suite, legacy, reference, folder string) {
	const unavailable = "Effect_VST3_Synthetic_Missing_/missing.vst3"
	saved := filepath.Join(folder, "realtime-saved.aup4")
	active := &fixtureEffect{
		id: builtinRealtimeID("Bass and Treble"), active: true, enabled: true,
		settings: [][2]string{{"Bass", "0"}, {"Treble", "0"}, {"Gain", "-6"}, {"Link Sliders", "0"}},
	}
	attenuation := math.Pow(10, -6.0/20)
	variants := []struct {
		name          string
		track, master *fixtureEffect
		expected      float64
	}{
		{name: "track", track: active, expected: attenuation},
		{name: "master", master: active, expected: attenuation},
		{name: "both", track: active, master: active, expected: attenuation * attenuation},
		{
			name: "bypassed", expected: 1,
			track:  &fixtureEffect{id: unavailable, enabled: true},
			master: &fixtureEffect{id: unavailable, active: true},
		},
	}
	jobs := make([]object, 0, len(variants))
	original := make([]string, 0, len(variants))
	for _, variant := range variants {
		source := filepath.Join(folder, "realtime-"+variant.name+".aup3")
		addRealtimeEffects(legacy, source, variant.track, variant.master)
		job := object{"input": source, "output_wav": filepath.Join(folder, "realtime-"+variant.name+".wav")}
		if variant.name == "both" {
			job["output_project"] = saved
		}
		jobs = append(jobs, job)
		original = append(original, digest(source))
	}
	referencePeak := peak(reference)
	results := s.manifest(jobs)
	require(len(results) == len(variants), results)
	for i, result := range results {
		require(near(peak(str(result["exported_wav"]))/referencePeak, variants[i].expected, 0.002), result)
		eligibility := obj(result["eligibility"])
		require(equal(eligibility["export_wav"], object{"supported": true}), result)
		saving := obj(eligibility["save_project"])
		if variants[i].name == "bypassed" {
			require(saving["supported"] == false && saving["reason"] == "unavailable_master_realtime_effect", result)
		} else {
			require(equal(saving, object{"supported": true}), result)
		}
	}
	reopened := s.manifest([]object{{"input": saved, "output_wav": filepath.Join(folder, "reopened.wav")}})[0]
	require(near(peak(str(reopened["exported_wav"]))/referencePeak, attenuation*attenuation, 0.002), reopened)
	for i, job := range jobs {
		require(digest(str(job["input"])) == original[i], job)
	}

	muted := filepath.Join(folder, "realtime-muted.aup4")
	silentWAV := filepath.Join(folder, "realtime-muted.wav")
	s.manifest([]object{{
		"input": jobs[1]["input"], "output_project": muted, "output_wav": silentWAV,
		"edits": []object{{"track": 0, "mute": true}},
	}})
	assertSilence(silentWAV, reference)
	restoredWAV := filepath.Join(folder, "realtime-unmuted.wav")
	s.manifest([]object{{
		"input": muted, "output_wav": restoredWAV, "edits": []object{{"track": 0, "mute": false}},
	}})
	require(near(peak(restoredWAV)/referencePeak, attenuation, 0.002), restoredWAV)

	compareRealtimeDefaults(s, legacy, reference, folder)
	checkUnavailableRealtimeEffects(s, legacy, reference, folder, unavailable, str(jobs[0]["input"]), str(jobs[len(jobs)-1]["input"]))
}

func compareRealtimeDefaults(s suite, legacy, reference, folder string) {
	names := []string{"Compressor", "Limiter", "Reverb"}
	var jobs []object
	for _, name := range names {
		source := filepath.Join(folder, name+".aup3")
		addRealtimeEffects(legacy, source, nil, &fixtureEffect{id: builtinRealtimeID(name), active: true, enabled: true})
		jobs = append(jobs, object{"input": source, "output_wav": filepath.Join(folder, name+".wav")})
	}
	// Parameter defaults, gain staging and output padding can differ between
	// the native realtime effects and the separate headless DSP stages.
	referenceInfo := s.cliJSON([]string{"analyze", reference}, testworkflow.CLIOptions{})
	referencePeak := peak(reference)
	results := s.manifest(jobs)
	require(len(results) == len(names), results)
	for i, result := range results {
		name := names[i]
		exported := str(result["exported_wav"])
		ratio := peak(exported) / referencePeak
		require(ratio > 0 && math.Abs(ratio-1) > 0.01, ratio, result)
		effect := object{"type": strings.ToLower(name)}
		if name == "Limiter" {
			effect["threshold_db"] = -18
		}
		output := filepath.Join(folder, "headless-"+name+".wav")
		render := s.cliJSON([]string{"batch", "-"}, testworkflow.CLIOptions{Input: jsonText(object{
			"jobs": []object{{"input": reference, "output": output, "effects": []object{effect}}},
		})})
		rendered := objects(render["jobs"])[0]
		require(rendered["status"] == "succeeded", rendered)
		native := s.cliJSON([]string{"analyze", exported}, testworkflow.CLIOptions{})
		independent := s.cliJSON([]string{"analyze", output}, testworkflow.CLIOptions{})
		for _, field := range []string{"sample_rate", "channels"} {
			require(native[field] == independent[field] && independent[field] == referenceInfo[field], native, independent)
		}
		require(independent["frames"] == referenceInfo["frames"], independent)
		if name == "Limiter" {
			require(near(num(independent["sample_peak"]), math.Pow(10, -18.0/20), 1e-6), independent)
		} else {
			require(num(independent["sample_peak"]) > 0, independent)
		}
		fmt.Printf("%s: native peak %.4f (%d frames), headless peak %.4f (%d frames)\n",
			name, num(native["sample_peak"]), integer(native["frames"]),
			num(independent["sample_peak"]), integer(independent["frames"]))
	}
}

func checkUnavailableRealtimeEffects(s suite, legacy, reference, folder, unavailable, trackInput, bypassedInput string) {
	missingMaster := filepath.Join(folder, "realtime-unavailable-master.aup3")
	missingTrack := filepath.Join(folder, "realtime-unavailable-track.aup3")
	missing := &fixtureEffect{id: unavailable, active: true, enabled: true}
	addRealtimeEffects(legacy, missingMaster, nil, missing)
	addRealtimeEffects(legacy, missingTrack, missing, nil)
	inspections := s.mcp(object{
		"inputs": []string{missingMaster, missingTrack, trackInput},
	}, mcpTool("audacity_inspect_projects"))
	require(len(inspections) == 3, inspections)
	for i, scope := range []string{"master", "track"} {
		inspection := inspections[i]
		require(!strings.Contains(jsonText(inspection), unavailable), inspection)
		for _, operation := range []string{"save_project", "export_wav"} {
			eligibility := obj(obj(inspection["eligibility"])[operation])
			require(eligibility["supported"] == false && eligibility["reason"] == "unavailable_"+scope+"_realtime_effect", inspection)
		}
	}
	require(equal(inspections[2]["eligibility"], object{
		"save_project": object{"supported": true}, "export_wav": object{"supported": true},
	}), inspections[2])

	missingWAV := filepath.Join(folder, "unavailable.wav")
	missingSave := filepath.Join(folder, "unavailable.aup4")
	missingTrackWAV := filepath.Join(folder, "unavailable-track.wav")
	debugDir := filepath.Join(folder, "debug-realtime-errors")
	must(os.Mkdir(debugDir, 0700))
	debug := suite{cli: s.cli, env: environment(s.env, "AUDACITY_PROJECT_DEBUG_DIR="+debugDir)}
	results := debug.mcp(object{"jobs": []object{
		{"input": missingMaster, "output_wav": missingWAV},
		{"input": bypassedInput, "output_project": missingSave},
		{"input": missingTrack, "output_wav": missingTrackWAV},
	}}, mcpError())
	require(len(results) == 3, results)
	for _, job := range results {
		require(job["status"] == "failed" && job["error_code"] == "worker_failed", job)
		require(job["error"] == "Audacity project worker failed" && equal(job["published"], object{}), job)
	}
	logs, err := filepath.Glob(filepath.Join(debugDir, workerLogPattern))
	require(err == nil && len(logs) == 3, err, logs)
	var masterLogs, trackLogs int
	for _, log := range logs {
		content := string(readFile(log))
		if strings.Contains(content, "unavailable realtime effect on master") {
			masterLogs++
		}
		if strings.Contains(content, "unavailable realtime effect on track") {
			trackLogs++
		}
	}
	require(masterLogs == 2 && trackLogs == 1, logs)
	require(!exists(missingWAV) && !exists(missingSave) && !exists(missingTrackWAV), results)

	reduced := suite{cli: s.cli, env: environment(s.env, "AUDACITY_MCP_REDUCED_DETAIL=1")}
	wav := filepath.Join(folder, "reduced-export.wav")
	reducedResults := reduced.mcp(object{"jobs": []object{{"input": legacy, "output_wav": wav}}})
	require(len(reducedResults) == 1, reducedResults)
	result := reducedResults[0]
	info, err := os.Stat(wav)
	require(err == nil && info.Mode().IsRegular() && result["status"] == "succeeded" && result["wav_exported"] == true, err, result)
	_, hasInput := result["input"]
	_, hasExport := result["exported_wav"]
	require(!hasInput && !hasExport, result)
	details := jsonText(result)
	require(!strings.Contains(details, wav) && !strings.Contains(details, legacy), result)

	for _, variant := range []struct{ scope, source string }{{"track", missingTrack}, {"master", missingMaster}} {
		destination := filepath.Join(folder, "realtime-muted-unavailable-"+variant.scope+".wav")
		job := object{"input": variant.source, "output_wav": destination, "edits": []object{{"track": 0, "mute": true}}}
		plannedResults := s.mcp(object{"dry_run": true, "jobs": []object{job}})
		require(len(plannedResults) == 1, plannedResults)
		planned := plannedResults[0]
		require(planned["status"] == "succeeded" && equal(planned["published"], object{}) && !exists(destination), planned)
		mutedResults := s.manifest([]object{job})
		require(len(mutedResults) == 1, mutedResults)
		muted := mutedResults[0]
		assertSilence(str(muted["exported_wav"]), reference)
		for _, result := range []object{planned, muted} {
			eligibility := obj(result["eligibility"])
			require(equal(eligibility["export_wav"], object{"supported": true}), result)
			require(obj(eligibility["save_project"])["reason"] == "unavailable_"+variant.scope+"_realtime_effect", result)
		}
	}
}
