package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/recording"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type captureBackend struct{ closed chan struct{} }

func (captureBackend) Discover() recording.Inventory {
	return recording.Inventory{Available: true, Devices: []recording.Device{{ID: "controlled", Name: "Test input", InputChannels: 1, NominalSampleRate: 8000, Default: true}}, MicrophonePermission: "authorized"}
}
func (b captureBackend) Open(_ context.Context, _ recording.Device, _ int, consume func([]byte), _ func(error)) (recording.Source, error) {
	consume([]byte{0, 64, 0, 128})
	return b, nil
}
func (captureBackend) Pause() error   { return nil }
func (captureBackend) Resume() error  { return nil }
func (b captureBackend) Close() error { close(b.closed); return nil }

func TestRecordingToolsAndSessionClose(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		service := mcp.NewServer(&mcp.Implementation{Name: "recording test", Version: "1"}, nil)
		backend := captureBackend{closed: make(chan struct{})}
		registerRecordingBackend(service, audio.NewEngine(), backend, Options{FileOutput: enabled}, false)
		client := connect(t, service)
		list, err := client.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]bool{"audacity_list_audio_inputs": true, "audacity_recording_status": true, "audacity_record_audio": enabled} {
			if got := slices.ContainsFunc(list.Tools, func(tool *mcp.Tool) bool { return tool.Name == name }); got != want {
				t.Fatalf("%s visible %v want %v", name, got, want)
			}
		}
		result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "audacity_recording_status"})
		if err != nil || result.IsError {
			t.Fatalf("status %+v: %v", result, err)
		}
		if !enabled {
			continue
		}
		out := filepath.Join(t.TempDir(), "unpublished.wav")
		result, err = client.CallTool(t.Context(), &mcp.CallToolParams{Name: "audacity_record_audio", Arguments: recording.Request{Action: "start", Settings: &recording.Settings{Output: out, DurationSeconds: 1}}})
		if err != nil || result.IsError {
			t.Fatalf("start %+v: %v", result, err)
		}
		if got := result.StructuredContent.(map[string]any)["status"]; got != "recording" {
			t.Fatalf("start status %v", got)
		}
		if err := client.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-backend.closed:
		case <-time.After(2 * time.Second):
			t.Fatal("session close did not stop input capture")
		}
		if _, err := os.Stat(out); !os.IsNotExist(err) {
			t.Fatal("session close published incomplete recording")
		}
	}
}
