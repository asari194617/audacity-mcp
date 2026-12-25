package main

import (
	"os"
	"path/filepath"
	"sync"

	"github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
)

func checkDryRun(s suite, legacy, folder string) {
	source := filepath.Join(folder, "plan.aup3")
	unavailable := filepath.Join(folder, "blocked.aup3")
	addClipTracks(legacy, source, [][]float64{{0, 0.75}})
	addRealtimeEffects(legacy, unavailable, &fixtureEffect{id: "Effect_VST3_Missing", active: true, enabled: true}, nil)
	original := [2]string{digest(source), digest(unavailable)}
	outputs := filepath.Join(folder, "dry-run")
	must(os.Mkdir(outputs, 0o700))
	plannedJobs := []object{
		{"id": "split", "input": source, "output_project": filepath.Join(outputs, "split.aup4"),
			"output_wav": filepath.Join(outputs, "split.wav"), "edits": []object{{"track": 0, "split_at_seconds": 0.125}}},
		{"id": "gap", "input": source, "output_wav": filepath.Join(outputs, "gap.wav"),
			"edits": []object{{"track": 0, "split_at_seconds": 0.5}}},
		{"id": "missing", "input": source, "output_project": filepath.Join(outputs, "missing.aup4"),
			"edits": []object{{"track": 1, "mute": true}}},
		{"id": "blocked", "input": unavailable, "output_wav": filepath.Join(outputs, "blocked.wav")},
		{"id": "muted", "input": unavailable, "output_wav": filepath.Join(outputs, "muted.wav"),
			"edits": []object{{"track": 0, "mute": true}}},
	}
	plan := object{"dry_run": true, "jobs": plannedJobs}
	cliResult := s.cliJSON([]string{"projects", "-"}, testworkflow.CLIOptions{Input: jsonText(plan), Status: 1})
	require(cliResult["dry_run"] == true && cliResult["status"] == "partial", cliResult)
	for _, results := range [][]object{objects(cliResult["jobs"]), s.mcp(plan)} {
		require(len(results) == len(plannedJobs), results)
		for index, job := range results {
			require(job["id"] == plannedJobs[index]["id"] && equal(job["published"], object{}), results)
		}
		valid, gap, missing, blocked, muted := results[0], results[1], results[2], results[3], results[4]
		require(valid["status"] == "succeeded" && integer(objects(valid["tracks"])[0]["clip_count"]) == 3, valid)
		for _, tc := range []struct {
			job  object
			code string
		}{{gap, "invalid_split_point"}, {missing, "track_not_found"}} {
			require(tc.job["status"] == "failed" && tc.job["error_code"] == tc.code, tc.job)
			require(integer(tc.job["edit_index"]) == 0, tc.job)
			checks := make(map[string]object)
			for _, item := range objects(tc.job["checks"]) {
				checks[str(item["name"])] = item
			}
			require(checks["project"]["status"] == "passed", tc.job)
			require(checks["edits"]["error_code"] == tc.code, tc.job)
		}
		require(blocked["error_code"] == "unavailable_track_realtime_effect", blocked)
		require(muted["status"] == "succeeded" && obj(obj(muted["eligibility"])["export_wav"])["supported"] == true, muted)
	}
	entries, err := os.ReadDir(outputs)
	require(err == nil && len(entries) == 0 && original == [2]string{digest(source), digest(unavailable)}, entries, err)
}

func checkProjectFailures(s suite, legacy, modern, reference, folder string) {
	corrupt := filepath.Join(folder, "corrupt.aup3")
	writeFile(corrupt, []byte("not a project database"))
	original := [3]string{digest(legacy), digest(modern), digest(reference)}
	for _, entry := range []string{"cli", "mcp"} {
		output := filepath.Join(folder, entry+"-valid.wav")
		brokenOutput := filepath.Join(folder, entry+"-corrupt.wav")
		jobs := []object{
			{"input": corrupt, "output_wav": brokenOutput},
			{"input": legacy, "output_wav": output},
			{"input": modern, "output_wav": reference},
			{"input": legacy, "edits": []object{{"track": 0, "mute": true}}},
		}
		var results []object
		if entry == "cli" {
			results = s.manifest(jobs, 1)
		} else {
			results = s.mcp(object{"workers": 2, "jobs": jobs})
		}
		require(len(results) == len(jobs), results)
		corruptJob, good, overwrite, noOutput := results[0], results[1], results[2], results[3]
		require(corruptJob["error_code"] == "worker_failed" && !exists(brokenOutput), corruptJob)
		require(good["status"] == "succeeded" && obj(good["published"])["wav"] == output && peak(output) > 0, good)
		require(overwrite["error_code"] == "output_exists" && len(obj(overwrite["published"])) == 0, overwrite)
		require(noOutput["error_code"] == "invalid_job" && len(obj(noOutput["published"])) == 0, noOutput)
	}

	client, err := testworkflow.StartMCP(s.cli, s.env, "project-engine-invalid", "--enable-file-output")
	must(err)
	closeClient := sync.OnceValue(client.Close)
	defer closeClient()
	for _, jobs := range [][]object{
		{{"input": legacy, "output_project": modern}, {"input": modern}},
		{{"input": legacy, "output_wav": reference}, {"input": legacy, "output_wav": reference}},
	} {
		batch := object{"jobs": jobs}
		result := s.cliJSON([]string{"projects", "-"}, testworkflow.CLIOptions{Input: jsonText(batch), Status: 2})
		require(result["error_code"] == "invalid_batch" && equal(result["jobs"], []object{}), result)
		reply, err := client.Call("audacity_process_projects", batch)
		require(err == nil && reply["isError"] == true && obj(reply["structuredContent"])["error_code"] == "invalid_batch", reply, err)
	}
	must(closeClient())
	require(original == [3]string{digest(legacy), digest(modern), digest(reference)}, "invalid batch changed an input")
}
