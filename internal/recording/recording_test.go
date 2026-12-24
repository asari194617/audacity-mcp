package recording

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/filescope"
)

type controlledInput struct {
	mu             sync.Mutex
	consume        func([]byte)
	fail           func(error)
	paused, closed bool
	openErr        error
	initial        []byte
	opens          int
}

func (b *controlledInput) Discover() Inventory {
	return Inventory{Available: true, MicrophonePermission: "authorized", Devices: []Device{{ID: "controlled", Name: "Synthetic input", InputChannels: 3, NominalSampleRate: 8000, Default: true}}}
}
func (b *controlledInput) Open(_ context.Context, _ Device, _ int, consume func([]byte), fail func(error)) (Source, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.opens++
	if b.openErr != nil {
		return nil, b.openErr
	}
	b.consume, b.fail, b.closed, b.paused = consume, fail, false, false
	if len(b.initial) > 0 {
		b.consume(b.initial)
	}
	return b, nil
}
func (b *controlledInput) Pause() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.paused = true
	return nil
}
func (b *controlledInput) Resume() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.paused = false
	return nil
}
func (b *controlledInput) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	return nil
}
func (b *controlledInput) send(samples ...int16) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.paused || b.closed {
		return
	}
	b.consume(pcm(samples...))
}
func (b *controlledInput) disconnect() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.fail(errors.New("input disconnected"))
}
func pcm(samples ...int16) []byte {
	data := make([]byte, len(samples)*2)
	for i, sample := range samples {
		binary.LittleEndian.PutUint16(data[i*2:], uint16(sample))
	}
	return data
}

func apply(t *testing.T, manager *Manager, request Request) State {
	t.Helper()
	state, err := manager.Apply(t.Context(), request)
	if err != nil {
		t.Fatalf("%s: %+v, %v", request.Action, state, err)
	}
	return state
}
func waitFor(t *testing.T, manager *Manager, status string) State {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		state := manager.Status()
		if state.Status == status {
			return state
		}
		select {
		case <-deadline:
			t.Fatalf("status %+v, want %s", state, status)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestCaptureChannelMappingAndPause(t *testing.T) {
	output := filepath.Join(t.TempDir(), "capture.wav")
	backend := &controlledInput{}
	engine := audio.NewEngine()
	manager := New(t.Context(), engine, backend)
	defer manager.Close()
	start := apply(t, manager, Request{Action: "start", Settings: &Settings{Channels: []int{2, 0}, DurationSeconds: 1, Output: output, TimelineStartSeconds: 3.25}})
	if start.Status != "recording" || start.SampleRate != 8000 || start.TimelineStartSeconds != 3.25 {
		t.Fatalf("start %+v", start)
	}
	backend.send(16384, 12, -32768, 0, 13, 32767)
	state := manager.Status()
	if state.Frames != 2 || state.Peak[0] != 1 || state.Peak[1] != 0.5 || math.Abs(state.RMS[1]-math.Sqrt(0.125)) > 0.00001 {
		t.Fatalf("levels %+v", state)
	}
	if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("output exists before stop: %v", err)
	}
	if _, err := manager.Apply(t.Context(), Request{Action: "pause", RecordingID: "stale"}); err == nil {
		t.Fatal("accepted stale recording ID")
	}
	apply(t, manager, Request{Action: "pause", RecordingID: start.RecordingID})
	backend.send(88, 99, 77)
	if state := manager.Status(); state.Status != "paused" || state.Frames != 2 {
		t.Fatalf("paused state %+v", state)
	}
	apply(t, manager, Request{Action: "resume", RecordingID: start.RecordingID})
	backend.send(200, 55, 300)
	stopped := apply(t, manager, Request{Action: "stop", RecordingID: start.RecordingID})
	if !stopped.Published || stopped.Frames != 3 || stopped.Status != "completed" {
		t.Fatalf("stop %+v", stopped)
	}
	probe, err := engine.ProbeWAV(t.Context(), output)
	if err != nil {
		t.Fatal(err)
	}
	if probe.Frames != 3 || probe.Channels != 2 || probe.SampleRate != 8000 {
		t.Fatalf("WAV %+v", probe)
	}
	wav, err := os.ReadFile(output)
	if err != nil || !slices.Equal(wav[44:], pcm(-32768, 16384, 32767, 0, 300, 200)) {
		t.Fatalf("mapped PCM %v, %v", wav, err)
	}
	apply(t, manager, Request{Action: "stop", RecordingID: start.RecordingID})
}

func TestCaptureExactDurationMonitorAndFailure(t *testing.T) {
	backend := &controlledInput{initial: pcm(1, 2, 3, 4, 5, 6, 7, 8, 9)}
	engine := audio.NewEngine()
	manager := New(t.Context(), engine, backend)
	defer manager.Close()
	output := filepath.Join(t.TempDir(), "exact.wav")
	state := apply(t, manager, Request{Action: "capture", Settings: &Settings{Output: output, DurationSeconds: 2.0 / 8000}})
	if state.Frames != 2 || !state.Published {
		t.Fatalf("capture %+v", state)
	}
	monitor := apply(t, manager, Request{Action: "monitor", Settings: &Settings{DurationSeconds: 1}})
	if monitor.Status != "monitoring" || !monitor.Monitoring || monitor.Frames != 3 {
		t.Fatalf("monitor %+v", monitor)
	}
	stopped := apply(t, manager, Request{Action: "stop", RecordingID: monitor.RecordingID})
	if stopped.Published || stopped.Output != "" || stopped.Status != "completed" {
		t.Fatalf("monitor stop %+v", stopped)
	}
	failedPath := filepath.Join(t.TempDir(), "failed.wav")
	apply(t, manager, Request{Action: "start", Settings: &Settings{Output: failedPath, DurationSeconds: 1}})
	backend.disconnect()
	failed := waitFor(t, manager, "failed")
	if failed.Published || failed.Message != "input disconnected" {
		t.Fatalf("failed %+v", failed)
	}
	if _, err := os.Stat(failedPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial recording published")
	}
}

func TestScopedPublicationRetryAndCancel(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	policy, err := filescope.New(nil, []string{root})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	backend := &controlledInput{initial: pcm(1, 2, 3)}
	manager := New(t.Context(), audio.NewEngineWithScope(policy), backend)
	defer manager.Close()
	for _, settings := range []Settings{
		{Output: filepath.Join(outside, "outside.wav"), DurationSeconds: 1},
		{Output: filepath.Join(root, "bad.wav"), DurationSeconds: 1, Channels: []int{3}},
		{Output: filepath.Join(root, "bad.wav"), DurationSeconds: 1, Channels: []int{0, 0}},
		{Output: filepath.Join(root, "bad.wav"), DurationSeconds: 601},
		{Output: filepath.Join(root, "bad.wav"), DurationSeconds: 600, SampleRate: 192000, Channels: []int{0, 1}},
		{Output: filepath.Join(root, "bad.wav"), DurationSeconds: 1, DeviceID: "missing"},
	} {
		if _, err := manager.Apply(t.Context(), Request{Action: "start", Settings: &settings}); err == nil {
			t.Fatalf("accepted invalid settings %+v", settings)
		}
	}
	if backend.opens != 0 {
		t.Fatal("device opened before request validation")
	}
	first := filepath.Join(root, "first.wav")
	start := apply(t, manager, Request{Action: "start", Settings: &Settings{Output: first, DurationSeconds: 1}})
	if err := os.WriteFile(first, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	state, err := manager.Apply(t.Context(), Request{Action: "stop", RecordingID: start.RecordingID})
	if err == nil || state.Status != "ready" || state.Published {
		t.Fatalf("conflicting publication %+v, %v", state, err)
	}
	if existing, _ := os.ReadFile(first); string(existing) != "existing" {
		t.Fatal("existing output overwritten")
	}
	retry := apply(t, manager, Request{Action: "retry", RecordingID: start.RecordingID, RetryOutput: filepath.Join(root, "retry.wav")})
	if retry.Frames != 1 || !retry.Published {
		t.Fatalf("retry %+v", retry)
	}
	cancelPath := filepath.Join(root, "cancel.wav")
	start = apply(t, manager, Request{Action: "start", Settings: &Settings{Output: cancelPath, DurationSeconds: 1}})
	state = apply(t, manager, Request{Action: "cancel", RecordingID: start.RecordingID})
	if state.Status != "canceled" || state.Published {
		t.Fatalf("cancel %+v", state)
	}
	if _, err := os.Stat(cancelPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("canceled capture published")
	}
}

func TestCancellationAndBackendError(t *testing.T) {
	backend := &controlledInput{openErr: errors.New("device refused")}
	manager := New(t.Context(), audio.NewEngine(), backend)
	defer manager.Close()
	output := filepath.Join(t.TempDir(), "input.wav")
	request := Request{Action: "capture", Settings: &Settings{Output: output, DurationSeconds: 1}}
	if _, err := manager.Apply(t.Context(), request); err == nil || !strings.Contains(err.Error(), "device refused") {
		t.Fatalf("open error %v", err)
	}
	backend.openErr = nil
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	state, err := manager.Apply(ctx, request)
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		t.Fatalf("capture cancellation %+v, %v", state, err)
	}
	if state.Status != "canceled" || state.Published {
		t.Fatalf("canceled %+v", state)
	}
	if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("canceled output exists")
	}
}
