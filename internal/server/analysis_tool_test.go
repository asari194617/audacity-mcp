package server_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/command"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/asari194617/audacity-tools/internal/server"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAnalysisReadOnlyParity(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "stereo.wav")
	data, err := os.ReadFile("../../testdata/wavs/stereo-pcm16.wav")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(input, data, 0600); err != nil {
		t.Fatal(err)
	}
	policy, err := filescope.New([]string{dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(policy.Close)
	app := command.App{Audio: audio.NewEngineWithScope(policy), Projects: projects.NewEngine("")}
	conn := connectTestClient(t, app, false)
	tools, err := conn.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	const name = "audacity_analyze_audio"
	var annotations *mcp.ToolAnnotations
	for _, tool := range tools.Tools {
		switch tool.Name {
		case name:
			annotations = tool.Annotations
		case "audacity_process_batch":
			t.Fatal("unexpected WAV write tool")
		}
	}
	if annotations == nil || !annotations.ReadOnlyHint || annotations.OpenWorldHint == nil || *annotations.OpenWorldHint {
		t.Fatalf("missing read-only local tool annotations: %+v", annotations)
	}

	var out, diagnostics bytes.Buffer
	if code := app.Run(t.Context(), []string{"analyze", input}, nil, &out, &diagnostics); code != 0 {
		t.Fatalf("CLI exited %d: %s", code, &diagnostics)
	}
	result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: server.WAVProbeInput{Path: input}})
	if err != nil || result.IsError {
		t.Fatal(result, err)
	}
	cli := decodeJSON[map[string]any](t, json.RawMessage(out.Bytes()))
	tool := decodeJSON[map[string]any](t, result.StructuredContent)
	if _, ok := cli["integrated_lufs"]; !ok || cli["integrated_lufs"] != nil ||
		cli["sample_peak"] != 100./32768 || !reflect.DeepEqual(tool, cli) {
		t.Fatalf("CLI = %v, MCP = %v", cli, tool)
	}
	if after, err := os.ReadFile(input); err != nil || !bytes.Equal(data, after) {
		t.Fatalf("input changed: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("unexpected output: %v, %v", entries, err)
	}
}
