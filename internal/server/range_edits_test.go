package server_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/command"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/google/jsonschema-go/jsonschema"
)

func TestRangeEditDiscoveryAndWAVParity(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "source.wav")
	// Four mono, 16-bit PCM samples at 8 kHz.
	const wave = "RIFF\x2c\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x08\x00\x00\x00\x00\x20\x00\x20\x00\x20\x00\x20"
	if err := os.WriteFile(input, []byte(wave), 0600); err != nil {
		t.Fatal(err)
	}
	app := command.App{Audio: audio.NewEngine(), Projects: projects.NewEngine("")}
	conn := connectJobClient(t, app)
	list, err := conn.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	schemas := make(map[string]*jsonschema.Schema)
	for _, tool := range list.Tools {
		schemas[tool.Name] = decodeJSON[*jsonschema.Schema](t, tool.InputSchema)
	}
	for _, test := range []struct {
		tool, manifest string
		valid          bool
	}{
		{"audacity_process_batch", `{"jobs":[{"input":"in","output":"out.wav","range_edits":[{"type":"delete","start_seconds":0,"end_seconds":1}]}]}`, true},
		{"audacity_process_batch", `{"jobs":[{"input":"in","output":"out.wav","range_edits":[{"type":"delete","start_seconds":0,"end_seconds":1,"sync_label_tracks":[0]}]}]}`, false},
		{"audacity_process_batch", `{"jobs":[{"input":"in","output":"out.wav","range_edits":[{"type":"insert_silence","duration_seconds":1}]}]}`, false},
		{"audacity_process_projects", `{"jobs":[{"input":"in.aup4","output_project":"out.aup4","edits":[{"track":0,"range_edit":{"type":"copy_from_range","start_seconds":0,"end_seconds":1,"at_seconds":2,"additional_tracks":[1],"source_track":2}}]}]}`, true},
		{"audacity_process_projects", `{"jobs":[{"input":"in.aup4","output_project":"out.aup4","edits":[{"track":0,"range_edit":{"type":"delete","start_seconds":0,"end_seconds":1,"sync_label_tracks":[0,1]}}]}]}`, true},
		{"audacity_process_projects", `{"jobs":[{"input":"in.aup4","output_project":"out.aup4","edits":[{"track":0,"range_edit":{"type":"delete","start_seconds":0,"end_seconds":1,"sync_label_tracks":[0,0]}}]}]}`, false},
		{"audacity_process_projects", `{"jobs":[{"input":"in.aup4","output_project":"out.aup4","edits":[{"track":0,"range_edit":{"type":"delete","start_seconds":0,"end_seconds":1,"sync_label_tracks":[null]}}]}]}`, false},
		{"audacity_process_projects", `{"jobs":[{"input":"in.aup4","output_project":"out.aup4","edits":[{"track":0,"range_edit":{"type":"silence","start_seconds":0,"end_seconds":1,"sync_label_tracks":[0]}}]}]}`, false},
		{"audacity_process_projects", `{"jobs":[{"input":"in.aup4","output_project":"out.aup4","edits":[{"track":0,"range_edit":{"type":"delete","start_seconds":0,"end_seconds":1,"source_track":2}}]}]}`, false},
		{"audacity_process_batch", `{"jobs":[{"generator":{"type":"silence","duration_seconds":1,"sample_rate":8000,"channels":1},"output":"out.wav","range_edits":[{"type":"delete","start_seconds":0,"end_seconds":1}]}]}`, false},
		{"audacity_process_projects", `{"jobs":[{"input":"in.aup4","output_project":"out.aup4","edits":[{"track":0,"range_edit":{"type":"delete","start_seconds":0,"end_seconds":1},"solo":true}]}]}`, false},
	} {
		resolved, err := schemas[test.tool].Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		var data any
		if err := json.Unmarshal([]byte(test.manifest), &data); err != nil {
			t.Fatal(err)
		}
		if err := resolved.Validate(data); (err == nil) != test.valid {
			t.Errorf("schema validity for %s: %v", test.manifest, err)
		}
	}
	manifest := func(path string) string {
		return fmt.Sprintf(`{"jobs":[{"input":%q,"output":%q,
			"range_edits":[{"type":"delete","start_seconds":0.000125,"end_seconds":0.00025},
			{"type":"insert_silence","at_seconds":0.000125,"duration_seconds":0.00025}]}]}`, input, path)
	}
	cliPath, mcpPath := filepath.Join(dir, "cli.wav"), filepath.Join(dir, "mcp.wav")
	cli := runManifest[audio.BatchResult](t, app, "batch", manifest(cliPath), 0)
	result := callJobTool(t, conn, "audacity_process_batch", manifest(mcpPath))
	if result.IsError {
		t.Fatal(result)
	}
	mcp := decodeJSON[audio.BatchResult](t, result.StructuredContent)
	if cli.Jobs[0].Frames != 5 || mcp.Jobs[0].Frames != 5 {
		t.Fatal(cli, mcp)
	}
	a, err := os.ReadFile(cliPath)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(mcpPath)
	if err != nil || string(a) != string(b) {
		t.Fatal("CLI and MCP outputs differ", err)
	}
}
