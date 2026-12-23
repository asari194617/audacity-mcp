package server_test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/command"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/google/jsonschema-go/jsonschema"
)

func TestGeneratorCLIAndMCP(t *testing.T) {
	dir := t.TempDir()
	app := command.App{Audio: audio.NewEngine(), Projects: projects.NewEngine("")}
	conn := connectJobClient(t, app)
	manifest := func(path string) string {
		return fmt.Sprintf(`{"jobs":[{"output":%q,"generator":{"type":"tone","duration_seconds":0.1,"sample_rate":8000,"channels":1,"waveform":"sine","frequency_hz":1000,"amplitude":0.5}}]}`, path)
	}
	output := filepath.Join(dir, "cli.wav")
	cli := runManifest[audio.BatchResult](t, app, "batch", manifest(output), 0)
	if cli.Jobs[0].Published.WAV != output || cli.Jobs[0].Frames != 800 || cli.Status != jobs.Succeeded {
		t.Fatal(cli)
	}
	output = filepath.Join(dir, "mcp.wav")
	result := callJobTool(t, conn, "audacity_process_batch", manifest(output))
	mcp := decodeJSON[audio.BatchResult](t, result.StructuredContent)
	if result.IsError || mcp.Jobs[0].Published.WAV != output || mcp.Jobs[0].Frames != 800 || mcp.Status != jobs.Succeeded {
		t.Fatal(result, mcp)
	}
	list, err := conn.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name != "audacity_process_batch" {
			continue
		}
		schema := decodeJSON[*jsonschema.Schema](t, tool.InputSchema)
		resolved, err := schema.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, test := range []struct {
			arguments string
			valid     bool
		}{
			{manifest(output), true},
			{`{"jobs":[{"output":"x.wav"}]}`, false},
			{`{"jobs":[{"input":"existing.wav","output":"x.wav","generator":{"type":"silence","duration_seconds":1,"sample_rate":8000,"channels":1}}]}`, false},
			{`{"jobs":[{"output":"x.wav","generator":{"type":"silence","duration_seconds":1,"sample_rate":8000,"channels":1}}]}`, true},
			{`{"jobs":[{"output":"x.wav","generator":{"type":"tone","duration_seconds":1,"sample_rate":8000,"channels":1,"frequency_hz":1000,"waveform":"sine"}}]}`, false},
			{`{"jobs":[{"output":"x.wav","generator":{"type":"noise","duration_seconds":1,"sample_rate":8000,"channels":1,"noise_color":"pink","amplitude":0.3,"seed":-12}}]}`, true},
		} {
			args := decodeJSON[any](t, json.RawMessage(test.arguments))
			if err := resolved.Validate(args); (err == nil) != test.valid {
				t.Fatalf("schema validity mismatch for %s: %v", test.arguments, err)
			}
		}
		return
	}
	t.Fatal("process batch tool missing")
}

func TestGeneratorCapabilitiesWithFilePermissions(t *testing.T) {
	for _, test := range []struct {
		name                 string
		read, write, enabled bool
		wantReason           string
	}{
		{name: "output-only scope", write: true, enabled: true},
		{name: "read-only scope", read: true, enabled: true, wantReason: "output_roots_required"},
		{name: "writes disabled", write: true, wantReason: "writes_disabled"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var readRoots, outputRoots []string
			if test.read {
				readRoots = []string{t.TempDir()}
			}
			if test.write {
				outputRoots = []string{t.TempDir()}
			}
			policy, err := filescope.New(readRoots, outputRoots)
			if err != nil {
				t.Fatal(err)
			}
			defer policy.Close()
			app := command.App{Audio: audio.NewEngineWithScope(policy), Projects: projects.NewEngine("")}
			conn := connectTestClient(t, app, test.enabled)
			result := callJobTool(t, conn, "audacity_capabilities", "{}")
			report := decodeJSON[struct {
				WAV struct {
					Generate struct {
						Available bool
						Reason    string
					}
					GeneratorTypes []string `json:"generator_types"`
				}
			}](t, result.StructuredContent)
			if result.IsError || report.WAV.Generate.Available != (test.wantReason == "") ||
				report.WAV.Generate.Reason != test.wantReason || !slices.Equal(report.WAV.GeneratorTypes, audio.GeneratorTypes()) {
				t.Fatal(report, result)
			}
		})
	}
}
