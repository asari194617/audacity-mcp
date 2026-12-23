package server

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/desktop"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestReadOnlyWAVProbeInspectsBatchOutput(t *testing.T) {
	engine := audio.NewEngine()
	input, err := filepath.Abs(filepath.Join("..", "..", "testdata", "wavs", "stereo-pcm16.wav"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	output := filepath.Join(dir, "rendered.wav")
	batch, err := engine.Run(t.Context(), audio.Batch{Jobs: []audio.Job{{Input: input, Output: output}}})
	if err != nil || batch.Failed() {
		t.Fatalf("render WAV: %+v, %v", batch, err)
	}
	before, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}

	// A fresh server with writes disabled may inspect the finished artifact.
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	server := New(desktop.New(desktop.Native{}), engine, projects.NewEngine(""), false)
	session, err := server.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	conn, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	tools, err := conn.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var probe *mcp.Tool
	for _, tool := range tools.Tools {
		if tool.Name == "audacity_probe_wav" {
			probe = tool
			break
		}
	}
	if probe == nil || probe.Annotations == nil || !probe.Annotations.ReadOnlyHint ||
		probe.Annotations.OpenWorldHint == nil || *probe.Annotations.OpenWorldHint {
		t.Fatalf("probe should be listed as read-only and local: %+v", probe)
	}

	result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: "audacity_probe_wav", Arguments: WAVProbeInput{Path: output}})
	if err != nil || result.IsError || result.StructuredContent == nil {
		t.Fatalf("call audacity_probe_wav: %+v, %v", result, err)
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var info audio.WAVInfo
	if err := json.Unmarshal(data, &info); err != nil {
		t.Fatal(err)
	}
	if info.Frames != 2 || info.DurationSeconds != 2.0/22050 || info.SampleRate != 22050 ||
		info.Channels != 2 || info.Encoding != "ieee_float" || info.BitDepth != 32 {
		t.Fatalf("probe WAV output = %+v", info)
	}

	after, err := os.ReadFile(output)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("output changed after probing: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "rendered.wav" {
		t.Fatalf("unexpected files alongside probed WAV: %v, %v", entries, err)
	}
}
