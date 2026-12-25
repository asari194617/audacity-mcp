package main

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
)

func checkRealtimeEffectEdits(s suite, legacy, reference, folder string) {
	catalog := s.cliJSON([]string{"project-effects"}, testworkflow.CLIOptions{})
	checkRealtimeCatalog(s, catalog)
	require(catalog["available"] == true, catalog)
	effects := objects(catalog["effects"])
	factories := make(map[string]object, len(effects))
	for _, effect := range effects {
		factories[str(effect["name"])] = effect
	}
	require(len(factories) == 4, catalog)
	for _, name := range []string{"Bass and Treble", "Compressor", "Limiter", "Reverb"} {
		require(factories[name] != nil, catalog)
	}
	for _, effect := range factories {
		require(effect["track"] == true && effect["master"] == true, effect)
		for _, parameter := range objects(effect["parameters"]) {
			value, err := strconv.ParseFloat(str(parameter["default"]), 64)
			require(err == nil && num(parameter["minimum"]) <= value && value <= num(parameter["maximum"]), parameter, err)
		}
	}
	bass := factories["Bass and Treble"]["id"]
	reverb := factories["Reverb"]["id"]
	var gain object
	for _, parameter := range objects(factories["Bass and Treble"]["parameters"]) {
		if parameter["name"] == "Gain" {
			gain = parameter
			break
		}
	}
	require(gain != nil && gain["type"] == "number" && gain["unit"] == "dB" &&
		num(gain["minimum"]) <= -6 && -6 <= num(gain["maximum"]), gain)
	gainName := str(gain["name"])
	const missing = "Effect_VST3_Synthetic_Missing_/missing.vst3"
	original := digest(legacy)
	saved := filepath.Join(folder, "edited-effect-stack.aup4")
	mixed := filepath.Join(folder, "edited-effect-stack.wav")

	// Every catalog factory must accept its serialized defaults. Bypass each
	// instance to check that discovery does not alter the exported mix.
	defaultMix := filepath.Join(folder, "discovered-effect-defaults.wav")
	defaultEdits := make([]object, 0, len(effects))
	defaults := make([]object, 0, len(effects))
	for _, effect := range effects {
		parameters := object{}
		for _, parameter := range objects(effect["parameters"]) {
			parameters[str(parameter["name"])] = parameter["default"]
		}
		defaults = append(defaults, parameters)
		defaultEdits = append(defaultEdits, realtimeEdit("add", false, object{
			"effect_id": effect["id"], "parameters": parameters, "enabled": false,
		}))
	}
	discovered := s.mcp(object{"jobs": []object{{
		"input": legacy, "output_wav": defaultMix, "include_realtime_effects": true, "edits": defaultEdits,
	}}})[0]
	discoveredChain := objects(trackEffectChain(discovered)["effects"])
	require(len(discoveredChain) == len(effects), discovered)
	for i, effect := range discoveredChain {
		require(effect["id"] == effects[i]["id"] && effect["enabled"] == false && equal(effect["parameters"], defaults[i]), discovered)
	}
	require(near(peak(defaultMix)/peak(reference), 1, 0.002), discovered)

	// The track chain contains bypassed Reverb and enabled Bass and Treble.
	// The master chain contributes a second -6 dB stage.
	edits := []object{
		realtimeEdit("add", false, object{"effect_id": bass, "parameters": object{gainName: "-3"}}),
		realtimeEdit("configure", false, object{"index": 0, "effect_id": bass, "parameters": object{gainName: "-6"}}),
		realtimeEdit("add", false, object{"effect_id": reverb, "enabled": false}),
		realtimeEdit("move", false, object{"index": 1, "to_index": 0, "effect_id": reverb}),
		realtimeEdit("add", true, object{"effect_id": bass, "parameters": object{gainName: "-6"}}),
		realtimeEdit("add", true, object{"effect_id": reverb, "enabled": false}),
		realtimeEdit("remove", true, object{"index": 1, "effect_id": reverb}),
	}
	result := s.manifest([]object{{
		"input": legacy, "output_project": saved, "output_wav": mixed, "include_realtime_effects": true, "edits": edits,
	}})[0]
	trackChain := trackEffectChain(result)
	trackEffects := objects(trackChain["effects"])
	require(trackChain["active"] == true && len(trackEffects) == 2, result)
	require(trackEffects[0]["id"] == reverb && trackEffects[0]["enabled"] == false && trackEffects[1]["id"] == bass, result)
	gainDB, err := strconv.ParseFloat(str(obj(trackEffects[1]["parameters"])["Gain"]), 64)
	require(err == nil && gainDB == -6, result, err)
	require(objects(obj(result["master_realtime_effects"])["effects"])[0]["id"] == bass, result)
	require(near(peak(mixed)/peak(reference), math.Pow(10, -12.0/20), 0.002), result)

	reopened := s.mcp(object{"inputs": []string{saved}, "include_realtime_effects": true}, mcpTool("audacity_inspect_projects"))[0]
	require(equal(trackEffectChain(reopened), trackChain) && equal(reopened["master_realtime_effects"], result["master_realtime_effects"]), reopened)

	bypassed := filepath.Join(folder, "bypassed-effect-stack.wav")
	bypass := s.mcp(object{"jobs": []object{{
		"input": saved, "output_wav": bypassed, "include_realtime_effects": true,
		"edits": []object{
			realtimeEdit("chain_enable", true, object{"enabled": false}),
			realtimeEdit("enable", false, object{"index": 1, "enabled": false}),
		},
	}}})[0]
	require(obj(bypass["master_realtime_effects"])["active"] == false &&
		objects(trackEffectChain(bypass)["effects"])[1]["enabled"] == false, bypass)
	require(near(peak(bypassed)/peak(reference), 1, 0.002), bypass)

	failures := []struct {
		edit object
		code string
	}{
		{realtimeEdit("configure", false, object{"index": 1, "parameters": object{"unknown parameter": "1"}}), "invalid_realtime_effect_edit"},
		{realtimeEdit("configure", false, object{"index": 1, "parameters": object{"Gain": "invalid"}}), "invalid_job"},
		{realtimeEdit("configure", false, object{"index": 1, "parameters": object{"Gain": "999999"}}), "invalid_realtime_effect_edit"},
		{realtimeEdit("remove", false, object{"index": 99}), "invalid_realtime_effect_edit"},
		{realtimeEdit("enable", false, object{"index": 1, "effect_id": reverb, "enabled": false}), "invalid_realtime_effect_edit"},
		{realtimeEdit("add", true, object{"effect_id": missing}), "unsupported_realtime_effect"},
	}
	for i, failure := range failures {
		destination := filepath.Join(folder, fmt.Sprintf("invalid-effect-edit-%d.aup4", i))
		reply := s.manifest([]object{{"input": saved, "output_project": destination, "edits": []object{failure.edit}}}, 1)[0]
		require(reply["error_code"] == failure.code && !exists(destination), reply)
		if failure.code != "invalid_job" {
			require(integer(reply["edit_index"]) == 0, reply)
		}
	}

	unavailable := filepath.Join(folder, "unsupported-effect-inspection.aup3")
	addRealtimeEffects(legacy, unavailable, &fixtureEffect{id: missing, active: true, enabled: true}, nil)
	inspected := s.mcp(object{"inputs": []string{unavailable}, "include_realtime_effects": true},
		mcpTool("audacity_inspect_projects"))[0]
	effect := objects(trackEffectChain(inspected)["effects"])[0]
	require(effect["id"] == missing && effect["available"] == false && effect["enabled"] == true, inspected)
	require(obj(obj(inspected["eligibility"])["save_project"])["supported"] == false, inspected)
	require(digest(legacy) == original && exists(saved), legacy, saved)
}

func checkRealtimeCatalog(s suite, catalog object) {
	client, err := testworkflow.StartMCP(s.cli, s.env, "project-realtime-catalog-ci")
	require(err == nil, err)
	defer func() {
		err := client.Close()
		require(err == nil, err)
	}()
	capabilities, err := client.Call("audacity_capabilities", nil)
	require(err == nil, err)
	projects := obj(obj(capabilities["structuredContent"])["projects"])
	features := array(obj(projects["worker"])["features"])
	require(slices.Contains(features, any("realtime_effect_catalog")), capabilities)
	reply, err := client.Call("audacity_list_project_realtime_effects", nil)
	require(err == nil && reply["isError"] != true && equal(reply["structuredContent"], catalog), err, reply)
}

func realtimeEdit(action string, master bool, effect object) object {
	effect["action"] = action
	edit := object{"realtime_effect": effect}
	if master {
		effect["master"] = true
	} else {
		edit["track"] = 0
	}
	return edit
}

func trackEffectChain(result object) object {
	return obj(objects(result["tracks"])[0]["realtime_effects"])
}
