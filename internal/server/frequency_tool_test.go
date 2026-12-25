package server_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/command"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestFrequencyReadOnlyCLIParity(t *testing.T) {
	root := t.TempDir()
	input := filepath.Join(root, "source.wav")
	outside := filepath.Join(t.TempDir(), "outside.wav")
	data, err := os.ReadFile("../../testdata/wavs/stereo-pcm16.wav")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{input, outside} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	policy, err := filescope.New([]string{root}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(policy.Close)
	app := command.App{Audio: audio.NewEngineWithScope(policy), Projects: projects.NewEngine("")}
	conn := connectTestClient(t, app, false)
	const name = "audacity_measure_frequency"
	tools, err := conn.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var annotations *mcp.ToolAnnotations
	for _, tool := range tools.Tools {
		if tool.Name == name {
			annotations = tool.Annotations
		}
	}
	if annotations == nil || !annotations.ReadOnlyHint || annotations.OpenWorldHint == nil || *annotations.OpenWorldHint {
		t.Fatal("missing read-only, local tool", annotations)
	}

	args := []string{"measure-frequency", "--frequency-hz", "1500", "--frequency-hz", "3000", "--channel", "0",
		"--frame-count", "2", "--window", "rectangular", "--reference", input, "--min-signal-to-background-db", "1", input}
	var out, diagnostics bytes.Buffer
	if code := app.Run(t.Context(), args, nil, &out, &diagnostics); code != 0 {
		t.Fatalf("CLI exited %d: %s", code, &diagnostics)
	}
	request := audio.FrequencyRequest{
		Path: input, FrequenciesHz: []float64{1500, 3000}, Channels: []int{0}, FrameCount: 2,
		Window: "rectangular", ReferencePath: input,
		Thresholds: &audio.FrequencyThresholds{MinSignalToBackgroundDB: new(float64)},
	}
	*request.Thresholds.MinSignalToBackgroundDB = 1
	call := func(input audio.FrequencyRequest) *mcp.CallToolResult {
		t.Helper()
		result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: input})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	result := call(request)
	if result.IsError {
		t.Fatal(result.Content)
	}
	cli := decodeJSON[map[string]any](t, json.RawMessage(out.Bytes()))
	tool := decodeJSON[map[string]any](t, result.StructuredContent)
	if !reflect.DeepEqual(cli, tool) {
		t.Fatalf("CLI = %v, MCP = %v", cli, tool)
	}

	request.Path = outside
	checkScope := func(result *mcp.CallToolResult) {
		t.Helper()
		if !result.IsError || len(result.Content) != 1 {
			t.Fatal("expected scope error", result)
		}
		item, ok := result.Content[0].(*mcp.TextContent)
		if !ok || !strings.Contains(item.Text, "filesystem scope") {
			t.Fatal(result.Content)
		}
	}
	checkScope(call(request))
	request.Path, request.ReferencePath = input, outside
	checkScope(call(request))

	if after, err := os.ReadFile(input); err != nil || !bytes.Equal(data, after) {
		t.Fatalf("input changed: %v", err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 {
		t.Fatalf("unexpected output: %v, %v", entries, err)
	}
}
