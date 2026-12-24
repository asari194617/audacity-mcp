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
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestVisualizationReadOnlyCLIParity(t *testing.T) {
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
	for _, tc := range []struct {
		command   []string
		tool      string
		arguments map[string]any
	}{
		{[]string{"waveform", "--bins", "2", input}, "audacity_waveform", map[string]any{"path": input, "bins": 2}},
		{[]string{"spectrogram", "--fft-size", "64", "--hop-frames", "1", "--max-windows", "2", input}, "audacity_spectrogram", map[string]any{"path": input, "fft_size": 64, "hop_frames": 1, "max_windows": 2}},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			var annotations *mcp.ToolAnnotations
			for _, tool := range tools.Tools {
				if tool.Name == tc.tool {
					annotations = tool.Annotations
				}
			}
			if annotations == nil || !annotations.ReadOnlyHint || annotations.OpenWorldHint == nil || *annotations.OpenWorldHint {
				t.Fatal("missing read-only, local tool", annotations)
			}
			var out, diagnostics bytes.Buffer
			if code := app.Run(t.Context(), tc.command, nil, &out, &diagnostics); code != 0 {
				t.Fatalf("CLI exited %d: %s", code, &diagnostics)
			}
			result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: tc.tool, Arguments: tc.arguments})
			if err != nil || result.IsError {
				t.Fatal(result, err)
			}
			cli := decodeJSON[map[string]any](t, json.RawMessage(out.Bytes()))
			tool := decodeJSON[map[string]any](t, result.StructuredContent)
			if !reflect.DeepEqual(cli, tool) {
				t.Fatalf("CLI = %v, MCP = %v", cli, tool)
			}
			result, err = conn.CallTool(t.Context(), &mcp.CallToolParams{Name: tc.tool, Arguments: map[string]any{"path": filepath.Join(dir, "..", "outside.wav")}})
			if err != nil || !result.IsError {
				t.Fatal("out of scope request should fail", result, err)
			}
		})
	}
	if after, err := os.ReadFile(input); err != nil || !bytes.Equal(data, after) {
		t.Fatalf("input changed: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("unexpected output: %v, %v", entries, err)
	}
}
