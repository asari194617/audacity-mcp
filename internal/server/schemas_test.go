package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/command"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/asari194617/audacity-tools/internal/server"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func connectJobClient(t *testing.T, app command.App) *mcp.ClientSession {
	t.Helper()
	return connectTestClient(t, app, true)
}

func connectTestClient(t *testing.T, app command.App, enableWrites bool) *mcp.ClientSession {
	t.Helper()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	service := server.New(app.Audio, app.Projects, enableWrites)
	session, err := service.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "job schema test", Version: "1"}, nil)
	conn, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func decodeJSON[T any](t *testing.T, result any) T {
	t.Helper()
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func callJobTool(t *testing.T, conn *mcp.ClientSession, name, arguments string) *mcp.CallToolResult {
	t.Helper()
	result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: json.RawMessage(arguments)})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestJobSchemaDiscovery(t *testing.T) {
	conn := connectJobClient(t, command.App{Audio: audio.NewEngine(), Projects: projects.NewEngine("")})
	list, err := conn.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	schemas := make(map[string]*jsonschema.Schema)
	for _, tool := range list.Tools {
		schemas[tool.Name] = decodeJSON[*jsonschema.Schema](t, tool.InputSchema)
	}

	for _, test := range []struct {
		tool, entries          string
		maxEntries, maxWorkers int
		defaultWorkers         string
	}{
		{"audacity_process_batch", "jobs", 256, 16, "4"},
		{"audacity_process_projects", "jobs", 128, 8, "2"},
		{"audacity_inspect_projects", "inputs", 128, 8, "2"},
	} {
		entries := schemas[test.tool].Properties[test.entries]
		workers := schemas[test.tool].Properties["workers"]
		if entries.MinItems == nil || *entries.MinItems != 1 || entries.MaxItems == nil || *entries.MaxItems != test.maxEntries ||
			workers.Minimum == nil || *workers.Minimum != 0 || workers.Maximum == nil || *workers.Maximum != float64(test.maxWorkers) ||
			string(workers.Default) != test.defaultWorkers {
			t.Fatalf("%s entries or workers missing expected bounds and default: %+v %+v", test.tool, entries, workers)
		}
	}

	batch := schemas["audacity_process_batch"].Properties["jobs"].Items
	effects := batch.Properties["effects"]
	catalogResponse := callJobTool(t, conn, "audacity_list_effects", "{}")
	if catalogResponse.IsError {
		t.Fatal(catalogResponse.Content)
	}
	catalog := decodeJSON[server.EffectList](t, catalogResponse.StructuredContent)
	var names []any
	for _, effect := range catalog.Effects {
		names = append(names, effect.Type)
	}
	if !slices.Equal(names, effects.Items.Properties["type"].Enum) {
		t.Fatal("effect catalog and input schema advertise different effects")
	}
	if effects.MaxItems == nil || *effects.MaxItems != 24 ||
		!strings.Contains(effects.Items.Properties["cutoff_hz"].Description, "half the source sample rate") ||
		!strings.Contains(batch.Properties["start_seconds"].Description, "at least one frame apart") {
		t.Fatal("missing WAV effect or trim constraints")
	}

	project := schemas["audacity_process_projects"].Properties["jobs"].Items
	edits := project.Properties["edits"]
	if edits.MaxItems == nil || *edits.MaxItems != 128 ||
		!strings.Contains(edits.Items.Properties["track"].Description, "Zero-based index") ||
		!strings.Contains(edits.Items.Properties["split_at_seconds"].Description, "inside a clip") ||
		!strings.Contains(project.Properties["output_project"].Description, ".aup4") ||
		!strings.Contains(project.Properties["output_wav"].Description, ".wav") ||
		!strings.Contains(schemas["audacity_inspect_projects"].Properties["inputs"].Items.Description, ".aup3 or .aup4") {
		t.Fatal("missing project edit, path, or inspection constraints")
	}

	for _, test := range []struct {
		tool, arguments string
		valid           bool
	}{
		{"audacity_process_batch", `{"jobs":[]}`, false},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","preview":null}]}`, true},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","preview":{"start_seconds":0,"end_seconds":1}}]}`, true},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","preview":{"start_seconds":0,"end_seconds":0}}]}`, false},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","preview":{"start_seconds":-1,"end_seconds":1}}]}`, false},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","preview":{"start_seconds":0}}]}`, false},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","preview":{"start_seconds":null,"end_seconds":1}}]}`, false},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.WAV","effects":[{"type":"low_pass","cutoff_hz":1000,"order":null,"db":null},{"type":"invert","seconds":null},{"type":"amplify","db":60},{"type":"fade_out","seconds":1}]}]}`, true},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","effects":[{"type":"low_pass","cutoff_hz":null}]}]}`, false},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","effects":[{"type":"high_pass","cutoff_hz":1000,"order":11}]}]}`, false},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","effects":[{"type":"amplify","db":-61}]}]}`, false},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","effects":[{"type":"invert","db":0}]}]}`, false},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","effects":[{"type":"fade_in","seconds":0}]}]}`, false},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","effects":[{"type":"normalize"}]}]}`, false},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","normalization":null}]}`, true},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","normalization":{"mode":"peak","target":0}}]}`, true},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","normalization":{"mode":"lufs","target":-16,"peak_ceiling_dbfs":-1}}]}`, true},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","normalization":{"mode":"rms","target":-3}}]}`, false},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","normalization":{"mode":"peak","target":null}}]}`, false},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","normalization":{"mode":"lufs","target":-71}}]}`, false},
		{"audacity_process_batch", `{"jobs":[{"input":"tone","output":"x.wav","normalization":{"mode":"peak","target":-1,"peak_ceiling_dbfs":1}}]}`, false},
		{"audacity_process_projects", `{"jobs":[{"input":"x.aup3","edits":null}]}`, true},
		{"audacity_process_projects", `{"jobs":[{"create_sample_rate":48000,"output_project":"new.aup4","imports":[{"input":"tone.wav","start_seconds":0.5}]}]}`, true},
		{"audacity_process_projects", `{"jobs":[{"create_sample_rate":48000,"input":"old.aup3","output_project":"new.aup4"}]}`, false},
		{"audacity_process_projects", `{"jobs":[{"create_sample_rate":48000}]}`, false},
		{"audacity_process_projects", `{"jobs":[{"create_sample_rate":48000,"output_labels":"new.txt","label_edits":[{"operation":"create_track","name":"Markers"}]}]}`, true},
		{"audacity_process_projects", `{"jobs":[{"input":"old.aup3","imports":[{"input":"tone.wav"}]}]}`, false},
		{"audacity_process_projects", `{"jobs":[{"input":"x.aup3","output_project":"y.AUP4","edits":[{"track":0,"mute":false,"pan":null,"gain_db":36}]}]}`, true},
		{"audacity_process_projects", `{"jobs":[{"input":"x.aup3","output_wav":"y.wav","edits":[{"track":null,"mute":true}]}]}`, false},
		{"audacity_process_projects", `{"jobs":[{"input":"x.aup3","output_wav":"y.wav","edits":[{"track":0,"name":null}]}]}`, false},
		{"audacity_process_projects", `{"jobs":[{"input":"x.aup3","output_wav":"y.wav","edits":[{"track":0,"pan":1.1}]}]}`, false},
		{"audacity_process_projects", `{"jobs":[{"input":"x.aup3","output_wav":"","edits":[{"track":0,"name":"New name"}]}]}`, false},
		{"audacity_process_projects", `{"jobs":[{"input":"old.aup3","output_project":"new.aup4","edits":[{"track":0,"clip_edit":{"operation":"rename","index":0,"name":"Outro"}}]}]}`, true},
		{"audacity_process_projects", `{"jobs":[{"input":"old.aup3","output_project":"new.aup4","edits":[{"track":0,"clip_edit":{"operation":"rename","index":0,"name":""}}]}]}`, true},
		{"audacity_process_projects", `{"jobs":[{"input":"old.aup3","output_project":"new.aup4","edits":[{"track":0,"clip_edit":{"operation":"rename","index":0}}]}]}`, false},
		{"audacity_process_projects", `{"jobs":[{"input":"old.aup3","output_project":"new.aup4","edits":[{"track":0,"clip_edit":{"operation":"rename","index":0,"name":null}}]}]}`, false},
		{"audacity_process_projects", `{"jobs":[{"input":"old.aup3","output_project":"new.aup4","edits":[{"track":0,"clip_edit":{"operation":"delete","index":0,"name":"Outro"}}]}]}`, false},
		{"audacity_inspect_projects", `{"inputs":["x.aup3"],"workers":0,"recover_autosave":true}`, true},
		{"audacity_inspect_projects", `{"inputs":["x.aup3"],"workers":9}`, false},
		{"audacity_inspect_projects", `{"inputs":["x.aup4"],"include_labels":true,"label_track":0,"label_offset":256,"label_limit":256}`, true},
		{"audacity_inspect_projects", `{"inputs":["x.aup4"],"include_labels":true,"label_track":0,"label_limit":257}`, false},
	} {
		resolved, err := schemas[test.tool].Resolve(&jsonschema.ResolveOptions{ValidateDefaults: true})
		if err != nil {
			t.Fatal(err)
		}
		var arguments any
		if err := json.Unmarshal([]byte(test.arguments), &arguments); err != nil {
			t.Fatal(err)
		}
		if err := resolved.Validate(arguments); (err == nil) != test.valid {
			t.Errorf("%s schema validity = %v for %s: %v", test.tool, err == nil, test.arguments, err)
		}
	}
}

func runManifest[T any](t *testing.T, app command.App, subcommand, manifest string, exitCode int) T {
	t.Helper()
	var out, diagnostics bytes.Buffer
	code := app.Run(t.Context(), []string{subcommand, "-"}, strings.NewReader(manifest), &out, &diagnostics)
	if code != exitCode {
		t.Fatalf("CLI exit %d, want %d: %s%s", code, exitCode, out.String(), diagnostics.String())
	}
	return decodeJSON[T](t, json.RawMessage(out.Bytes()))
}

func TestWAVRequestParity(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "tone")
	// A mono, 8 kHz, 16-bit PCM WAV containing four samples.
	const wave = "RIFF\x2c\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x08\x00\x00\x00\x00\x20\x00\x20\x00\x20\x00\x20"
	if err := os.WriteFile(input, []byte(wave), 0600); err != nil {
		t.Fatal(err)
	}
	app := command.App{Audio: audio.NewEngine(), Projects: projects.NewEngine("")}
	conn := connectJobClient(t, app)
	manifest := func(prefix string) string {
		return fmt.Sprintf(`{"workers":0,"jobs":[
			{"input":%[1]q,"output":%[2]q,"start_seconds":0.000125,"end_seconds":null,
			 "effects":[{"type":"low_pass","cutoff_hz":1000,"order":null},{"type":"invert","db":null}]},
			{"input":%[1]q,"output":%[3]q,"effects":[{"type":"high_pass","cutoff_hz":4000}]},
			{"input":%[1]q,"output":%[4]q,"effects":[{"type":"invert","db":0}]}
		]}`, input, filepath.Join(dir, prefix+".WAV"), filepath.Join(dir, prefix+"-nyquist.wav"), filepath.Join(dir, prefix+"-bad.wav"))
	}
	cli := runManifest[audio.BatchResult](t, app, "batch", manifest("cli"), 1)
	response := callJobTool(t, conn, "audacity_process_batch", manifest("mcp"))
	if response.IsError {
		t.Fatal(response.Content)
	}
	mcpResult := decodeJSON[audio.BatchResult](t, response.StructuredContent)
	for _, result := range []audio.BatchResult{cli, mcpResult} {
		if len(result.Jobs) != 3 || result.Jobs[0].Error != "" || result.Jobs[0].Frames != 3 ||
			result.Jobs[0].SampleRate != 8000 || !strings.Contains(result.Jobs[1].Error, "Nyquist") ||
			!strings.Contains(result.Jobs[2].Error, "takes no parameters") {
			t.Fatalf("unexpected WAV jobs: %+v", result.Jobs)
		}
	}
	cliWAV, err := os.ReadFile(cli.Jobs[0].Output)
	if err != nil {
		t.Fatal(err)
	}
	mcpWAV, err := os.ReadFile(mcpResult.Jobs[0].Output)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(cliWAV, mcpWAV) {
		t.Fatal("CLI and MCP generated different WAV data")
	}
}

func TestProjectRequestParity(t *testing.T) {
	dir := t.TempDir()
	input, worker := filepath.Join(dir, "source.AUP3"), filepath.Join(dir, "worker")
	if err := os.WriteFile(input, nil, 0600); err != nil {
		t.Fatal(err)
	}
	const script = `#!/bin/sh
set -eu
if [ "$1" = --protocol-version ]; then
    printf '1\n'
    exit 0
fi
grep -q '"recover_autosave":true' "$1"
if grep -q '"save_project":true' "$1"; then
    grep -q '"track":0,"gain_db":36,"mute":false' "$1"
    printf 'project copy\n' > staged.aup4
    # The publishable staged copy is created in the destination directory.
    target=$(sed -n 's/.*"staged_project":"\([^"]*\)".*/\1/p' "$1")
    mv staged.aup4 "$target"
fi
printf '{"sample_rate":48000,"tracks":[],"label_count":1}\n' > "$2"
`
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	app := command.App{Audio: audio.NewEngine(), Projects: projects.NewEngine(worker)}
	conn := connectJobClient(t, app)

	inspected := callJobTool(t, conn, "audacity_inspect_projects", fmt.Sprintf(`{"inputs":[%q],"recover_autosave":true}`, input))
	if inspected.IsError {
		t.Fatal(inspected.Content)
	}
	inspection := decodeJSON[projects.BatchResult](t, inspected.StructuredContent)
	if len(inspection.Jobs) != 1 || inspection.Jobs[0].Error != "" || inspection.Jobs[0].LabelCount != 1 {
		t.Fatalf("unexpected inspection: %+v", inspection.Jobs)
	}

	manifest := func(prefix string) string {
		return fmt.Sprintf(`{"jobs":[
			{"input":%[1]q,"output_project":%[2]q,"recover_autosave":true,"edits":[{"track":0,"pan":null,"mute":false,"gain_db":36}]},
			{"input":%[1]q,"edits":[{"track":0,"mute":true}]}
		]}`, input, filepath.Join(dir, prefix+".AUP4"))
	}
	cli := runManifest[projects.BatchResult](t, app, "projects", manifest("cli"), 1)
	response := callJobTool(t, conn, "audacity_process_projects", manifest("mcp"))
	if response.IsError {
		t.Fatal(response.Content)
	}
	mcpResult := decodeJSON[projects.BatchResult](t, response.StructuredContent)
	for _, result := range []projects.BatchResult{cli, mcpResult} {
		if len(result.Jobs) != 2 || result.Jobs[0].Error != "" || result.Jobs[0].SavedProject == "" ||
			result.Jobs[0].SampleRate != 48000 || !strings.Contains(result.Jobs[1].Error, "edits require an output path") {
			t.Fatalf("unexpected project jobs: %+v", result.Jobs)
		}
	}
}
