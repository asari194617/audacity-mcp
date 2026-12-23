package audio

import (
	"math"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/codecs"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

func TestGeneratedConfiguredExport(t *testing.T) {
	dir := t.TempDir()
	job := Job{
		Output: filepath.Join(dir, "generated.wav"),
		Generator: &Generator{Type: GenerateTone, DurationSeconds: 1, SampleRate: 48000,
			Channels: 1, FrequencyHz: ptr(1000.), Amplitude: ptr(.5), Waveform: ptr("sine")},
		Export: &ExportSettings{SampleRate: 16000, Channels: 2, Encoding: EncodingPCM24,
			StartSeconds: ptr(.1), EndSeconds: ptr(.6)},
	}
	for _, dry := range []bool{true, false} {
		result, err := NewEngine().Run(t.Context(), Batch{DryRun: dry, Jobs: []Job{job}})
		if err != nil || result.Failed() || result.Jobs[0].Export == nil || result.Jobs[0].Export.Frames != 8000 ||
			result.Jobs[0].Export.SampleRate != 16000 || result.Jobs[0].Export.Channels != 2 {
			t.Fatal(result, err)
		}
	}
	_, samples := readSamples(t, job.Output)
	for i := 64; i < len(samples)/2-64; i++ {
		if math.Abs(float64(samples[2*i])-.5*math.Sin(2*math.Pi*1000*float64(i)/16000)) > .001 ||
			samples[2*i] != samples[2*i+1] {
			t.Fatal(i, samples[2*i], samples[2*i+1])
		}
	}
}

func TestConfiguredCodecExport(t *testing.T) {
	dir := t.TempDir()
	encoded := filepath.Join(dir, "generated.flac")
	if err := codecs.ValidateOutput(t.Context(), encoded); err != nil {
		t.Skip(err)
	}
	job := Job{
		Output: encoded,
		Generator: &Generator{Type: GenerateTone, DurationSeconds: 1, SampleRate: 48000,
			Channels: 2, FrequencyHz: ptr(1000.), Amplitude: ptr(.5), Waveform: ptr("sine")},
		Export: &ExportSettings{SampleRate: 16000, Channels: 1, Tags: map[string]string{"title": "Generated tone"}},
	}
	for _, dry := range []bool{true, false} {
		result, err := NewEngine().Run(t.Context(), Batch{DryRun: dry, Jobs: []Job{job}})
		if err != nil || result.Failed() || result.Jobs[0].Export == nil || result.Jobs[0].Export.Frames != 16000 ||
			result.Jobs[0].Export.SampleRate != 16000 || result.Jobs[0].Export.Channels != 1 || result.Jobs[0].Export.Encoding != "flac" {
			t.Fatal(result, err)
		}
	}
	output := filepath.Join(dir, "decoded.wav")
	result, err := NewEngine().Run(t.Context(), Batch{Jobs: []Job{{Input: job.Output, Output: output}}})
	if err != nil || result.Failed() {
		t.Fatal(result, err)
	}
	w, samples := readSamples(t, output)
	if w.rate != 16000 || w.channels != 1 || len(samples) != 16000 {
		t.Fatal(w)
	}
	for i := 64; i < len(samples)-64; i++ {
		if math.Abs(float64(samples[i])-.5*math.Sin(2*math.Pi*1000*float64(i)/16000)) > .001 {
			t.Fatal(i, samples[i])
		}
	}
	job.Output = filepath.Join(dir, "invalid.flac")
	job.Export.BitrateKbps = 128
	result, err = NewEngine().Run(t.Context(), Batch{DryRun: true, Jobs: []Job{job}})
	if err != nil || !result.Failed() || result.Jobs[0].ErrorCode != jobs.InvalidJob {
		t.Fatal(result, err)
	}
}
