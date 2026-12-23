package server

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/desktop"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestReadOnlyDetectSilence(t *testing.T) {
	source, err := filepath.Abs("../../testdata/wavs/stereo-pcm16.wav")
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	path := filepath.Join(root, "input.wav")
	if err := os.WriteFile(path, before, 0400); err != nil {
		t.Fatal(err)
	}
	policy, err := filescope.New([]string{root}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(policy.Close)
	conn := connect(t, New(desktop.New(trustedDesktop{}), audio.NewEngineWithScope(policy), projects.NewEngine(""), false))
	const name = "audacity_detect_silence"
	list, err := conn.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var annotations *mcp.ToolAnnotations
	for _, tool := range list.Tools {
		if tool.Name == name {
			annotations = tool.Annotations
		}
	}
	if annotations == nil || !annotations.ReadOnlyHint || annotations.OpenWorldHint == nil || *annotations.OpenWorldHint {
		t.Fatalf("expected a local read-only tool, got %+v", annotations)
	}
	for _, tc := range []struct {
		args  map[string]any
		count int
	}{
		{map[string]any{"path": path}, 0},
		{map[string]any{"path": path, "threshold_dbfs": -60, "min_duration_seconds": 0.00001}, 1},
	} {
		result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: tc.args})
		if err != nil || result.IsError || result.StructuredContent == nil {
			t.Fatal(result, err)
		}
		data, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var got audio.SilenceResult
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if got.TotalIntervals != tc.count || got.Truncated || got.Intervals == nil || len(got.Intervals) != tc.count {
			t.Fatalf("unexpected silence report: %s", data)
		}
		if tc.count == 1 && got.Intervals[0] != (audio.SilenceInterval{EndFrame: 1, EndSeconds: 1.0 / 22050}) {
			t.Fatalf("unexpected pause: %s", data)
		}
	}
	denied, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: audio.SilenceRequest{Path: source}})
	if err != nil || !denied.IsError || strings.Contains(denied.Content[0].(*mcp.TextContent).Text, source) {
		t.Fatalf("expected a scoped error without the path, got %v, %v", denied, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("source changed after scanning: %v", err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 || entries[0].Name() != "input.wav" {
		t.Fatalf("unexpected directory contents after scan: %v, %v", entries, err)
	}
}
