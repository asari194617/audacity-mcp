// test-mcp-workflows exercises discover, process, verify and retry over MCP stdio.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	test "github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
)

type record = map[string]any

const (
	rate  = 8000
	start = 1000
	end   = 4000

	wavTool            = "audacity_process_batch"
	describeBatchTool  = "audacity_describe_batch"
	processProjectTool = "audacity_process_projects"
	projectTool        = "audacity_inspect_projects"
	capabilitiesTool   = "audacity_capabilities"
	probeTool          = "audacity_probe_wav"
	analyzeTool        = "audacity_analyze_audio"
	silenceTool        = "audacity_detect_silence"
)

var readTools = []string{
	capabilitiesTool, probeTool, projectTool, analyzeTool, silenceTool, describeBatchTool,
	"audacity_list_effects", "audacity_list_project_realtime_effects", "audacity_waveform", "audacity_spectrogram",
	"audacity_list_plugins", "audacity_audio_unit_info",
	"audacity_transport_status", "audacity_list_audio_inputs", "audacity_recording_status",
}
var batchTools = []string{wavTool, processProjectTool, "audacity_export_stems"}
var fileOutputTools = slices.Concat(batchTools, []string{
	"audacity_apply_audio_unit", "audacity_project_history", "audacity_transport", "audacity_record_audio",
})
var removedDesktopTools = []string{"audacity_status", "audacity_list_menu", "audacity_invoke_menu"}

func samples() []int16 {
	result := make([]int16, rate)
	for index := range result {
		result[index] = int16(4 * (index - 3000))
	}
	return result
}

func verifyWAV(path string, expected []int16, scale float64) {
	actual := test.Must(test.ReadFloatMono(path, rate))
	test.Check(len(actual) == len(expected), "%s: got %d samples, wanted %d", path, len(actual), len(expected))
	for index, sample := range expected {
		want := float64(sample) * scale
		test.Check(math.Abs(float64(actual[index])-want) < 1e-7,
			"%s frame %d = %g, wanted %g", path, index, actual[index], want)
	}
}

func checkTools(client *test.MCPClient, writesEnabled bool) {
	response := test.Must(client.Send("tools/list", nil))
	tools := make(map[string]record)
	for _, tool := range test.Objects(response["tools"]) {
		name, ok := tool["name"].(string)
		test.Check(ok, "invalid tool name: %v", tool)
		tools[name] = tool
	}
	for _, name := range readTools {
		test.Check(tools[name] != nil, "read tool %s not advertised", name)
	}
	for _, name := range fileOutputTools {
		test.Check((tools[name] != nil) == writesEnabled, "unexpected availability of write tool %s", name)
	}
	for _, name := range removedDesktopTools {
		test.Check(tools[name] == nil, "desktop tool %s advertised", name)
	}
	for _, name := range []string{wavTool, processProjectTool} {
		if tool := tools[name]; tool != nil {
			description, _ := tool["description"].(string)
			test.Check(strings.Contains(description, describeBatchTool) && strings.Contains(description, `"jobs":[`),
				"missing batch discovery details for %s: %v", name, tool)
		}
	}
	for _, name := range slices.Concat([]string{projectTool}, batchTools) {
		if tool := tools[name]; tool != nil {
			properties := test.Object(test.Field(tool, "outputSchema", "properties", "jobs", "items", "properties"))
			for _, key := range []string{"requested", "published"} {
				_, found := properties[key]
				test.Check(found, "missing job field %s in %s: %v", key, name, tool)
			}
		}
	}
}

func checkJob(job record, index int, request record, errorCode string) {
	test.Check(job["index"] == float64(index) && job["id"] == request["id"], "wrong job identity: %v", job)
	test.Check(test.Field(job, "requested", "wav") == request["output"], "wrong requested path: %v", job)
	if errorCode != "" {
		test.Check(job["status"] == "failed" && job["error_code"] == errorCode &&
			len(test.Object(job["published"])) == 0, "wrong failure outcome: %v", job)
	} else {
		test.Check(job["status"] == "succeeded" && test.Field(job, "published", "wav") == request["output"],
			"wrong success outcome: %v", job)
	}
}

func structured(reply record, toolError bool) record {
	test.Check((reply["isError"] == true) == toolError, "unexpected tool result: %v", reply)
	return test.Object(reply["structuredContent"])
}

func onlyJob(result record) record {
	jobs := test.Objects(result["jobs"])
	test.Check(len(jobs) == 1, "expected one job: %v", result)
	return jobs[0]
}

func checkMissingWorker(client *test.MCPClient, project string) {
	reply := test.Must(client.Call(capabilitiesTool, nil))
	capabilities := structured(reply, false)
	inspect := test.Object(test.Field(capabilities, "projects", "inspect"))
	test.Check(inspect["available"] == false && inspect["reason"] == "worker_missing", "unexpected project capability: %v", inspect)
	hint, _ := inspect["setup_hint"].(string)
	test.Check(hint != "", "missing project worker setup hint: %v", inspect)
	process := test.Object(test.Field(capabilities, "wav", "process"))
	test.Check(process["available"] == false && process["reason"] == "writes_disabled", "unexpected process capability: %v", process)
	test.Check(!strings.Contains(test.JSON(capabilities), filepath.Dir(project)), "capabilities leaked project path: %v", capabilities)

	catalog := structured(test.Must(client.Call("audacity_list_project_realtime_effects", nil)), false)
	expected := record{"available": false, "effects": []any{}, "reason": "worker_missing", "setup_hint": hint}
	test.Check(reflect.DeepEqual(catalog, expected), "unexpected project effects catalog: %v", catalog)

	failed := structured(test.Must(client.Call(projectTool, record{"inputs": []string{project}})), true)
	test.Check(failed["status"] == "failed" && failed["error_code"] == "worker_unavailable",
		"unexpected project inspection outcome: %v", failed)
	job := onlyJob(failed)
	test.Check(job["index"] == float64(0) && job["input"] == project, "wrong project inspection input: %v", job)
	test.Check(job["status"] == "failed" && job["error_code"] == "worker_unavailable" &&
		len(test.Object(job["published"])) == 0, "unexpected project inspection job outcome: %v", job)
}

func discoverBatch(client *test.MCPClient, tool, field string) record {
	arguments := record{"tool": tool}
	if field != "" {
		arguments["field"] = field
	}
	result := structured(test.Must(client.Call(describeBatchTool, arguments)), false)
	test.Check(result["tool"] == tool && (field == "" || result["field"] == field), "wrong discovery result: %v", result)
	return result
}

func discoveredExamples(discovery record) map[string]record {
	examples := make(map[string]record)
	for _, example := range test.Objects(discovery["examples"]) {
		name, nameOK := example["name"].(string)
		args, argsOK := example["arguments_json"].(string)
		test.Check(nameOK && argsOK, "invalid batch example: %v", example)
		var parsed record
		test.MustDo(json.Unmarshal([]byte(args), &parsed))
		examples[name] = parsed
	}
	return examples
}

func checkDiscoveredBatches(reader, writer *test.MCPClient, folder string) {
	// Simulate a client whose nested job types are unavailable. Use discovered
	// example strings to build the requests.
	generator := discoverBatch(reader, wavTool, "jobs.generator")
	test.Check(generator["file_output_enabled"] == false, "wrong read-only generator discovery: %v", generator)
	schema, ok := generator["schema_json"].(string)
	test.Check(ok, "missing generator schema: %v", generator)
	var schemaJSON record
	test.MustDo(json.Unmarshal([]byte(schema), &schemaJSON))
	properties := test.Object(schemaJSON["properties"])
	for _, key := range []string{"waveform", "frequency_hz", "noise_color", "amplitude"} {
		_, found := properties[key]
		test.Check(found, "generator property %q missing: %v", key, generator)
	}

	discovery := discoverBatch(writer, wavTool, "")
	test.Check(discovery["file_output_enabled"] == true, "wrong write-enabled discovery: %v", discovery)
	examples := discoveredExamples(discovery)
	tone := examples["generate_tone"]
	tonePath := filepath.Join(folder, "discovered-tone.wav")
	onlyJob(tone)["output"] = tonePath
	job := onlyJob(structured(test.Must(writer.Call(wavTool, tone)), false))
	test.Check(job["status"] == "succeeded" && job["frames"] == float64(48000) &&
		test.Field(job, "published", "wav") == tonePath, "discovered tone job failed: %v", job)

	process := examples["process_audio"]
	editedPath := filepath.Join(folder, "discovered-edit.wav")
	request := onlyJob(process)
	request["input"], request["output"] = tonePath, editedPath
	job = onlyJob(structured(test.Must(writer.Call(wavTool, process)), false))
	achieved, ok := test.Field(job, "normalization", "achieved_level").(float64)
	test.Check(job["status"] == "succeeded" && test.Field(job, "published", "wav") == editedPath &&
		ok && math.Abs(achieved+1) < 1e-5, "discovered processing job failed: %v", job)

	project := discoverBatch(writer, processProjectTool, "")
	creation := discoveredExamples(project)["create_and_import"]
	creation["dry_run"] = true
	request = onlyJob(creation)
	imports := test.Objects(request["imports"])
	test.Check(len(imports) > 0, "missing discovered project import: %v", request)
	imports[0]["input"] = tonePath
	output := filepath.Join(folder, "discovered-project.aup4")
	request["output_project"] = output
	// This workflow deliberately runs without a real project worker.
	result := structured(test.Must(writer.Call(processProjectTool, creation)), true)
	test.Check(result["error_code"] == "worker_unavailable" && result["dry_run"] == true && !test.Exists(output),
		"wrong discovered project outcome: %v", result)
}

func checkProcessing(client *test.MCPClient, good, bad record, fixture []int16) {
	capabilities := structured(test.Must(client.Call(capabilitiesTool, nil)), false)
	_, desktop := capabilities["desktop"]
	test.Check(test.Field(capabilities, "wav", "process", "available") == true && !desktop,
		"wrong processing capabilities: %v", capabilities)
	effects := structured(test.Must(client.Call("audacity_list_effects", nil)), false)
	names := map[string]bool{}
	for _, effect := range test.Objects(effects["effects"]) {
		name, _ := effect["type"].(string)
		names[name] = true
	}
	test.Check(names["amplify"] && names["invert"], "processing effects missing: %v", effects)

	mixed := structured(test.Must(client.Call(wavTool, record{"workers": 2, "jobs": []record{good, bad}})), false)
	jobs := test.Objects(mixed["jobs"])
	test.Check(mixed["status"] == "partial" && len(jobs) == 2, "wrong mixed outcome: %v", mixed)
	success, failure := jobs[0], jobs[1]
	checkJob(success, 0, good, "")
	checkJob(failure, 1, bad, "input_not_found")
	test.Check(success["sample_rate"] == float64(rate) && success["channels"] == float64(1) &&
		success["frames"] == float64(end-start), "wrong processed WAV details: %v", success)
	published := good["output"].(string)
	verifyWAV(published, fixture[start:end], -1.0/65536)
	originalOutput := test.Must(os.ReadFile(published))
	recovered := bad["output"].(string)
	test.Check(!test.Exists(recovered), "failed output was published: %s", recovered)

	// Fix the input, and resubmit the unpublished job only.
	test.MustDo(test.WritePCM16(bad["input"].(string), rate, fixture))
	retried := structured(test.Must(client.Call(wavTool, record{"jobs": []record{bad}})), false)
	test.Check(retried["status"] == "succeeded", "targeted retry failed: %v", retried)
	checkJob(onlyJob(retried), 0, bad, "")
	verifyWAV(recovered, fixture, 1.0/32768)

	repeated := structured(test.Must(client.Call(wavTool, record{"jobs": []record{good}})), true)
	test.Check(repeated["status"] == "failed", "existing output not rejected: %v", repeated)
	checkJob(onlyJob(repeated), 0, good, "output_exists")
	test.Check(bytes.Equal(test.Must(os.ReadFile(published)), originalOutput), "replay mutated %s", published)
}

func checkNormalizedPreview(reader, writer *test.MCPClient, source, output string) {
	// This ramp crosses zero once. At -40 dBFS, samples -324 through 324
	// (inclusive) fall below the 327.68 threshold in PCM16 units.
	pauses := structured(test.Must(reader.Call(silenceTool, record{"path": source, "min_duration_seconds": 0.02})), false)
	intervals := test.Objects(pauses["intervals"])
	test.Check(len(intervals) == 1 && intervals[0]["start_frame"] == float64(2919) &&
		intervals[0]["end_frame"] == float64(3082), "wrong silence interval: %v", pauses)
	request := record{
		"input": source, "output": output,
		"normalization": record{"mode": "peak", "target": 0, "peak_ceiling_dbfs": -1},
		"preview":       record{"start_seconds": 0.25, "end_seconds": 0.75},
	}
	job := onlyJob(structured(test.Must(writer.Call(wavTool, record{"jobs": []record{request}})), false))
	test.Check(job["status"] == "succeeded" && test.Field(job, "normalization", "ceiling_limited") == true,
		"preview did not apply normalization ceiling: %v", job)
	levels := structured(test.Must(reader.Call(analyzeTool, record{"path": output})), false)
	peak, ok := levels["sample_peak_dbfs"].(float64)
	test.Check(levels["frames"] == float64(rate/2) && levels["clipped_samples"] == float64(0) &&
		ok && peak < -1 && peak == test.Field(job, "normalization", "achieved_level"),
		"wrong normalized preview levels: %v, job: %v", levels, job)
}

func checkWriter(cli string, environment []string, reader *test.MCPClient, folder, source, preview string, good, bad record, fixture []int16) {
	writer := test.Must(test.StartMCP(cli, environment, "agent-smoke-file-output", "--enable-file-output"))
	defer func() { test.MustDo(writer.Close()) }()
	checkTools(writer, true)
	checkProcessing(writer, good, bad, fixture)
	discoveryDir := test.Must(os.MkdirTemp(folder, "discovery-"))
	checkDiscoveredBatches(reader, writer, discoveryDir)
	test.MustDo(os.RemoveAll(discoveryDir))
	checkNormalizedPreview(reader, writer, source, preview)
}

func checkAlias(cli string, environment []string) {
	client := test.Must(test.StartMCP(cli, environment, "agent-smoke-discovery", "--enable-writes"))
	defer func() { test.MustDo(client.Close()) }()
	checkTools(client, true)
}

func run(cli, projectFixture, folder string) {
	environment := append(os.Environ(), "AUDACITY_PROJECT_WORKER="+filepath.Join(folder, "not-installed"), "AUDACITY_MCP_REDUCED_DETAIL=0")
	source := filepath.Join(folder, "source.wav")
	project := filepath.Join(folder, "source.aup3")
	preview := filepath.Join(folder, "preview.wav")
	fixture := samples()
	test.MustDo(test.WritePCM16(source, rate, fixture))
	originalInput := test.Must(os.ReadFile(source))
	originalProject := test.Must(os.ReadFile(projectFixture))
	test.MustDo(os.WriteFile(project, originalProject, 0o600))
	good := record{
		"id": "trim-and-invert", "input": source, "output": filepath.Join(folder, "edited.wav"),
		"start_seconds": float64(start) / rate, "end_seconds": float64(end) / rate,
		"effects": []record{{"type": "amplify", "db": 20 * math.Log10(0.5)}, {"type": "invert"}},
	}
	bad := record{"id": "retry-me", "input": filepath.Join(folder, "missing.wav"), "output": filepath.Join(folder, "recovered.wav")}

	checkAlias(cli, environment)
	reader := test.Must(test.StartMCP(cli, environment, "agent-smoke-read-only"))
	defer func() { test.MustDo(reader.Close()) }()
	checkTools(reader, false)
	rejection := test.Must(reader.Call(wavTool, record{"jobs": []record{good}}, test.ExpectCode(-32602)))
	message, _ := rejection["message"].(string)
	test.Check(strings.Contains(message, wavTool) && !test.Exists(good["output"].(string)),
		"read-only write was not rejected: %v", rejection)
	checkMissingWorker(reader, project)
	fmt.Println("Read-only discovery, direct write rejection and missing project worker verified.")

	checkWriter(cli, environment, reader, folder, source, preview, good, bad, fixture)
	fmt.Println("WAV processing, schema discovery, mixed outcomes, targeted retry and output conflict verified.")
	probe := structured(test.Must(reader.Call(probeTool, record{"path": good["output"]})), false)
	test.Check(probe["frames"] == float64(end-start) && probe["sample_rate"] == float64(rate) &&
		probe["channels"] == float64(1) && probe["encoding"] == "ieee_float" && probe["bit_depth"] == float64(32),
		"wrong processed WAV details: %v", probe)
	test.Check(bytes.Equal(test.Must(os.ReadFile(source)), originalInput) &&
		bytes.Equal(test.Must(os.ReadFile(project)), originalProject), "workflow modified its inputs")
	expected := map[string]bool{}
	for _, file := range []string{source, project, preview, good["output"].(string), bad["input"].(string), bad["output"].(string)} {
		expected[filepath.Base(file)] = true
	}
	actual := map[string]bool{}
	for _, entry := range test.Must(os.ReadDir(folder)) {
		actual[entry.Name()] = true
	}
	test.Check(maps.Equal(expected, actual), "unexpected output files: %v, wanted %v", actual, expected)
}

func main() {
	cliFlag := flag.String("cli", "", "path to the CLI executable")
	projectFlag := flag.String("project", "", "path to a test project")
	flag.Parse()
	if *cliFlag == "" || *projectFlag == "" {
		flag.Usage()
		os.Exit(2)
	}
	cli := test.Must(filepath.EvalSymlinks(*cliFlag))
	cli = test.Must(filepath.Abs(cli))
	folder := test.Must(test.TemporaryDirectory("audacity-mcp-ci-"))
	defer os.RemoveAll(folder)
	run(cli, *projectFlag, folder)
}
