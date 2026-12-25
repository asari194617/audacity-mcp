package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestHeadlessOnlyOverStdio(t *testing.T) {
	// Run the MCP stdio server in a child test process to verify the public
	// tool surface and a headless WAV action independently of Audacity.
	const serverProcess = "AUDACITY_TEST_HEADLESS_SERVER"
	if os.Getenv(serverProcess) == "1" {
		service := New(audio.NewEngine(), projects.NewEngine(""), true)
		if err := service.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHeadlessOnlyOverStdio$")
	cmd.Env = append(os.Environ(), serverProcess+"=1", "AUDACITY_MCP_REDUCED_DETAIL=0")
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "headless-tools-ci", Version: "1"}, nil)
	conn, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal("initialize MCP over stdio:", err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Error("close MCP stdio session:", err)
		}
	}()

	list, err := conn.ListTools(ctx, nil)
	if err != nil {
		t.Fatal("tools/list:", err)
	}
	for _, name := range []string{
		"audacity_capabilities", "audacity_list_effects", "audacity_list_plugins", "audacity_audio_unit_info",
		"audacity_apply_audio_unit", "audacity_probe_wav", "audacity_analyze_audio", "audacity_detect_silence",
		"audacity_waveform", "audacity_spectrogram", "audacity_process_batch", "audacity_inspect_projects",
		"audacity_process_projects", "audacity_project_history", "audacity_export_stems",
		"audacity_transport", "audacity_transport_status", "audacity_list_audio_inputs",
		"audacity_record_audio", "audacity_recording_status", "audacity_list_audio_outputs", "audacity_run_duplex",
	} {
		if !slices.ContainsFunc(list.Tools, func(tool *mcp.Tool) bool { return tool.Name == name }) {
			t.Fatalf("tools/list omitted %s: %+v", name, list)
		}
	}
	for _, request := range []mcp.CallToolParams{
		{Name: "audacity_status"},
		{Name: "audacity_list_menu"},
		{Name: "audacity_invoke_menu", Arguments: map[string]any{"path": []string{"Edit", "Undo"}}},
	} {
		if slices.ContainsFunc(list.Tools, func(tool *mcp.Tool) bool { return tool.Name == request.Name }) {
			t.Fatalf("tools/list still exposes %s", request.Name)
		}
		assertToolCall(t, conn, request, false, "")
	}

	output := filepath.Join(t.TempDir(), "silence.wav")
	batch := audio.Batch{Jobs: []audio.Job{{
		Output:    output,
		Generator: &audio.Generator{Type: audio.GenerateSilence, DurationSeconds: 0.1, SampleRate: 8000, Channels: 1},
	}}}
	result, err := conn.CallTool(ctx, &mcp.CallToolParams{Name: "audacity_process_batch", Arguments: batch})
	if err != nil || result == nil || result.IsError {
		t.Fatalf("headless WAV generation returned %+v, %v", result, err)
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var generated audio.BatchResult
	if err := json.Unmarshal(data, &generated); err != nil || generated.Status != jobs.Succeeded ||
		len(generated.Jobs) != 1 || generated.Jobs[0].Published.WAV != output || generated.Jobs[0].Frames != 800 {
		t.Fatalf("unexpected generated WAV result %s, error %v", data, err)
	}
	if _, err := os.Stat(output); err != nil {
		t.Fatal("missing generated WAV:", err)
	}
}
