package audio

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/plugins"
)

func TestAudioUnitJobPermissionsAndUnavailableEffect(t *testing.T) {
	dir := t.TempDir()
	input, output := filepath.Join(dir, "input.wav"), filepath.Join(dir, "output.wav")
	makeWave(t, input, 44100, 1, []float32{.2, .4, .1})
	job := AudioUnitJob{Input: input, Output: output, Settings: plugins.AudioUnitSettings{Subtype: "bad!"}}
	engine := NewEngine()
	result, err := engine.ApplyAudioUnit(t.Context(), job)
	if err == nil || result.ErrorCode != plugins.AudioUnitUnavailable || result.Published.WAV != "" {
		t.Fatal(result, err)
	}
	if _, err = os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("unavailable effect created output", err)
	}
	if err = os.WriteFile(output, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err = engine.ApplyAudioUnit(t.Context(), job)
	if err == nil || result.ErrorCode != jobs.OutputExists {
		t.Fatal(result, err)
	}
	if content, _ := os.ReadFile(output); string(content) != "existing" {
		t.Fatal("existing output was modified")
	}
	policy, err := filescope.New([]string{dir}, []string{t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	result, err = NewEngineWithScope(policy).ApplyAudioUnit(t.Context(), job)
	if err == nil || result.ErrorCode != jobs.PublicationFailed {
		t.Fatal(result, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result, err = engine.ApplyAudioUnit(ctx, job)
	if err == nil || result.ErrorCode != jobs.RequestCanceled {
		t.Fatal(result, err)
	}
}

func TestAudioUnitJobDryRunAndRender(t *testing.T) {
	if _, err := plugins.DiscoverAudioUnit(t.Context(), plugins.AudioUnitQuery{Subtype: "lpas", SampleRate: 48000, Channels: 1}); err != nil {
		t.Skipf("Apple low-pass Audio Unit unavailable: %v", err)
	}
	dir := t.TempDir()
	input, output := filepath.Join(dir, "input.wav"), filepath.Join(dir, "output.wav")
	const rate = 48000
	samples := make([]float32, rate)
	for frame := range samples {
		samples[frame] = float32(.5 * math.Sin(2*math.Pi*8000*float64(frame)/rate))
	}
	makeWave(t, input, rate, 1, samples)
	policy, err := filescope.New([]string{dir}, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	engine := NewEngineWithScope(policy)
	job := AudioUnitJob{
		Input: input, Output: output, StartSeconds: ptr(.125), EndSeconds: ptr(.625), DryRun: true,
		Settings: plugins.AudioUnitSettings{Subtype: "lpas", Parameters: []plugins.AudioUnitValue{{ID: 0, Value: 200}}},
	}
	result, err := engine.ApplyAudioUnit(t.Context(), job)
	if err != nil || result.Published.WAV != "" || result.Frames != 24000 {
		t.Fatal(result, err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("dry-run created output", err)
	}
	job.DryRun = false
	result, err = engine.ApplyAudioUnit(t.Context(), job)
	if err != nil || result.Published.WAV != job.Output || !result.WAVExported {
		t.Fatal(result, err)
	}
	w, render := readSamples(t, output)
	if w.rate != rate || w.channels != 1 || w.frames() != 24000 {
		t.Fatal(w)
	}
	for _, sample := range render[rate/4:] {
		if math.Abs(float64(sample)) > .02 {
			t.Fatal("high-frequency tone was not attenuated", sample)
		}
	}
}
