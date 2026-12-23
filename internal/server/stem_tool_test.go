package server

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/desktop"
	"github.com/asari194617/audacity-tools/internal/headless"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestStemToolPermissionsLimitsAndReducedDetail(t *testing.T) {
	t.Setenv("AUDACITY_MCP_REDUCED_DETAIL", "1")
	dir := t.TempDir()
	engine := projects.NewEngine(filepath.Join(dir, "missing-worker"))
	controller := desktop.New(trustedDesktop{})
	const name = "audacity_export_stems"
	track := 0
	batch := projects.StemBatch{Input: filepath.Join(dir, "source.aup3"), Stems: []projects.Stem{
		{Track: &track, ID: "first", OutputWAV: filepath.Join(dir, "output.wav")},
	}}
	readonly := connect(t, NewWithOptions(controller, audio.NewEngine(), engine, Options{DesktopWrites: true}))
	call := mcp.CallToolParams{Name: name, Arguments: batch}
	assertToolCall(t, readonly, call, false, "")

	writer := connect(t, NewWithOptions(controller, audio.NewEngine(), engine, Options{FileOutput: true}))
	result, err := writer.CallTool(t.Context(), &call)
	if err != nil || !result.IsError {
		t.Fatal(result, err)
	}
	data, err := json.Marshal(result.StructuredContent)
	var reply projects.StemBatchResult
	if err != nil || json.Unmarshal(data, &reply) != nil || strings.Contains(string(data), dir) ||
		reply.ErrorCode != jobs.WorkerUnavailable || len(reply.Jobs) != 1 || reply.Jobs[0].ID != "first" ||
		reply.Jobs[0].WAVExported || reply.Jobs[0].Requested.WAV != "" || reply.Jobs[0].Published.WAV != "" {
		t.Fatal(string(data), err)
	}
	batch.Input = strings.Repeat("x", headless.RequestBytes)
	assertToolCall(t, writer, mcp.CallToolParams{Name: name, Arguments: batch}, true, "headless tool arguments exceed 1 MiB")
}
