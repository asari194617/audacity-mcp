package command

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/recording"
)

type testRecordingBackend struct{}
type testRecordingSource struct{}

func (testRecordingBackend) Discover() recording.Inventory {
	return recording.Inventory{Available: true, Devices: []recording.Device{{ID: "test", InputChannels: 1, NominalSampleRate: 8000, Default: true}}}
}
func (testRecordingBackend) Open(_ context.Context, _ recording.Device, _ int, consume func([]byte), _ func(error)) (recording.Source, error) {
	consume([]byte{0, 64, 0, 128, 0, 64})
	return testRecordingSource{}, nil
}
func (testRecordingSource) Pause() error  { return nil }
func (testRecordingSource) Resume() error { return nil }
func (testRecordingSource) Close() error  { return nil }

func TestRecordingCLI(t *testing.T) {
	output := filepath.Join(t.TempDir(), "capture.wav")
	request, _ := json.Marshal(recording.Request{Action: "capture", Settings: &recording.Settings{Output: output, DurationSeconds: 2.0 / 8000}})
	app := App{Audio: audio.NewEngine()}
	var out, diagnostics bytes.Buffer
	in := strings.NewReader("{\"action\":\"status\"}\n" + string(request) + "\n")
	if exit := app.recordWithBackend(t.Context(), in, &out, &diagnostics, testRecordingBackend{}); exit != 0 {
		t.Fatalf("record exit %d: %s", exit, diagnostics.String())
	}
	decoder := json.NewDecoder(&out)
	var idle, result recordingResponse
	if err := decoder.Decode(&idle); err != nil || idle.State.Status != "idle" {
		t.Fatalf("idle %+v: %v", idle, err)
	}
	if err := decoder.Decode(&result); err != nil || !result.State.Published || result.State.Frames != 2 {
		t.Fatalf("capture %+v: %v", result, err)
	}
	if info, err := app.Audio.ProbeWAV(t.Context(), output); err != nil || info.Frames != 2 || info.BitDepth != 16 {
		t.Fatalf("WAV %+v: %v", info, err)
	}
}

func TestRecordingRequestValidation(t *testing.T) {
	for _, line := range []string{`{"action":"status","unknown":1}`, `{"action":"status"} {}`, `null`, `[]`} {
		if _, err := decodeRecordingRequest([]byte(line)); err == nil {
			t.Fatalf("accepted %s", line)
		}
	}
}
