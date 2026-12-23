package audio

import (
	"bytes"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

func TestConfiguredWAVExport(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input.wav")
	output := filepath.Join(dir, "export.wav")
	const rate = 48000
	samples := make([]float32, rate*2)
	for i := 0; i < rate; i++ {
		sample := float32(math.Sin(2 * math.Pi * 1000 * float64(i) / rate))
		samples[2*i], samples[2*i+1] = sample*.5, sample*.25
	}
	makeWave(t, input, rate, 2, samples)
	settings := &ExportSettings{
		SampleRate: 16000, Channels: 1, Encoding: EncodingPCM24,
		StartSeconds: ptr(.25), EndSeconds: ptr(.75),
		Tags: map[string]string{"title": "Tone", "artist": "Tester"},
	}
	plan := Batch{DryRun: true, Jobs: []Job{{Input: input, Output: output, Export: settings}}}
	for _, dryRun := range []bool{true, false} {
		plan.DryRun = dryRun
		result, err := NewEngine().Run(t.Context(), plan)
		if err != nil || result.Status != jobs.Succeeded {
			t.Fatal(result, err)
		}
		job := result.Jobs[0]
		if job.Export == nil || *job.Export != (ExportInfo{Frames: 8000, Channels: 1, SampleRate: 16000, Encoding: EncodingPCM24}) ||
			job.Frames != 8000 || job.Channels != 1 || job.SampleRate != 16000 {
			t.Fatal(job)
		}
		if dryRun {
			if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
		}
	}
	w, samples := readSamples(t, output)
	if w.rate != 16000 || w.channels != 1 || w.bits != 24 || w.format != 1 || len(samples) != 8000 {
		t.Fatal(w, len(samples))
	}
	for i := 64; i < len(samples)-64; i++ {
		want := .375 * math.Sin(2*math.Pi*1000*float64(i)/16000)
		if math.Abs(float64(samples[i])-want) > .001 {
			t.Fatalf("sample %d = %g, want %g", i, samples[i], want)
		}
	}
	data, err := os.ReadFile(output)
	if err != nil || !bytes.Contains(data, []byte("INAM\x05\x00\x00\x00Tone\x00")) || !bytes.Contains(data, []byte("IART\x07\x00\x00\x00Tester\x00")) {
		t.Fatal("missing caller metadata", err)
	}
	if int64(le.Uint32(data[4:8]))+8 != int64(len(data)) {
		t.Fatal("RIFF data length mismatch")
	}
	existing, err := NewEngine().Run(t.Context(), plan)
	unchanged, _ := os.ReadFile(output)
	if err != nil || existing.Jobs[0].ErrorCode != jobs.OutputExists || !bytes.Equal(data, unchanged) {
		t.Fatal(existing, err)
	}
}

func TestExportResamplingRejectsAlias(t *testing.T) {
	dir := t.TempDir()
	input, output := filepath.Join(dir, "source.wav"), filepath.Join(dir, "render.wav")
	samples := make([]float32, 48000)
	for i := range samples {
		samples[i] = float32(math.Sin(2 * math.Pi * 12000 * float64(i) / 48000))
	}
	makeWave(t, input, 48000, 1, samples)
	result, err := NewEngine().Run(t.Context(), Batch{Jobs: []Job{{Input: input, Output: output, Export: &ExportSettings{SampleRate: 16000}}}})
	if err != nil || result.Failed() {
		t.Fatal(result, err)
	}
	_, samples = readSamples(t, output)
	for i := 64; i < len(samples)-64; i++ {
		if math.Abs(float64(samples[i])) > .01 {
			t.Fatalf("stopband alias at %d: %g", i, samples[i])
		}
	}
}

func TestExplicitMappingAndPCMEncodings(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "source.wav")
	makeWave(t, input, 8000, 2, []float32{.25, -.5, -1, 1.5, .5, .25})
	for _, encoding := range []string{EncodingFloat32, EncodingPCM16, EncodingPCM24, EncodingPCM32} {
		t.Run(encoding, func(t *testing.T) {
			output := filepath.Join(dir, encoding+".wav")
			result, err := NewEngine().Run(t.Context(), Batch{Jobs: []Job{{Input: input, Output: output, Export: &ExportSettings{
				Encoding: encoding, ChannelMap: [][]float64{{0, 1}, {1, 0}, {.5, .5}}, ChannelMask: ptr(uint32(7)),
			}}}})
			if err != nil || result.Failed() {
				t.Fatal(result, err)
			}
			w, samples := readSamples(t, output)
			if w.channels != 3 || w.channelMask != 7 || !w.extensible || !slices.Equal(w.speakerLayout(), []string{"front_left", "front_right", "front_center"}) {
				t.Fatal(w)
			}
			if samples[0] != -.5 || samples[1] != .25 || samples[2] != -.125 {
				t.Fatal(samples)
			}
			if encoding == EncodingFloat32 && (samples[3] != 1.5 || w.format != waveFormatFloat) {
				t.Fatal(w, samples)
			}
			if encoding != EncodingFloat32 && (samples[3] > 1 || samples[3] < .9999 || samples[4] != -1 || w.format != 1) {
				t.Fatal(w, samples)
			}
		})
	}
}

func TestDitherAndOddDataPadding(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "source.wav")
	makeWave(t, input, 8000, 1, make([]float32, 1001))
	outputs := []string{filepath.Join(dir, "dither-a.wav"), filepath.Join(dir, "dither-b.wav")}
	settings := &ExportSettings{Encoding: EncodingPCM24, Dither: true}
	for _, output := range outputs {
		result, err := NewEngine().Run(t.Context(), Batch{Jobs: []Job{{Input: input, Output: output, Export: settings}}})
		if err != nil || result.Failed() {
			t.Fatal(result, err)
		}
	}
	a, _ := os.ReadFile(outputs[0])
	b, _ := os.ReadFile(outputs[1])
	w, samples := readSamples(t, outputs[0])
	if !bytes.Equal(a, b) || len(a)%2 != 0 || a[len(a)-1] != 0 || w.dataSize != 3003 {
		t.Fatal("deterministic dither or RIFF pad mismatch")
	}
	var count int
	for _, value := range samples {
		if value != 0 {
			count++
		}
		if math.Abs(float64(value)) > 1./8388608 {
			t.Fatal(value)
		}
	}
	if count < 150 || count > 350 {
		t.Fatalf("unexpected triangular dither distribution: %d nonzero", count)
	}
}

func TestExportSettingsValidation(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "source.wav")
	makeWave(t, input, 8000, 2, make([]float32, 160))
	for _, settings := range []*ExportSettings{
		{Encoding: "pcm8"}, {Encoding: EncodingFloat32, Dither: true}, {BitrateKbps: 320}, {Quality: ptr(3.)},
		{Channels: 8}, {ChannelMap: [][]float64{{1}}}, {ChannelMap: [][]float64{{1, math.NaN()}}},
		{ChannelMask: ptr(uint32(7))}, {SampleRate: 1}, {SampleRate: 768001},
		{EndSeconds: ptr(.2)}, {StartSeconds: ptr(.005), EndSeconds: ptr(.00505)},
		{Tags: map[string]string{"invalid": "value"}}, {Tags: map[string]string{"title": "bad\x00tag"}},
	} {
		output := filepath.Join(dir, "output.wav")
		for _, dryRun := range []bool{true, false} {
			res, err := NewEngine().Run(t.Context(), Batch{DryRun: dryRun, Jobs: []Job{{Input: input, Output: output, Export: settings}}})
			if err != nil || !res.Failed() || res.Jobs[0].ErrorCode != jobs.InvalidJob {
				t.Fatalf("%+v: %+v, %v", settings, res, err)
			}
			if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
		}
	}
}

func TestExportResamplingAcrossBlocks(t *testing.T) {
	dir := t.TempDir()
	input, output := filepath.Join(dir, "source.wav"), filepath.Join(dir, "output.wav")
	// Cover multiple scan blocks, a non-integer ratio and the edge flush.
	samples := make([]float32, 9005)
	for i := range samples {
		samples[i] = .25
	}
	makeWave(t, input, 44100, 1, samples)
	result, err := NewEngine().Run(t.Context(), Batch{Jobs: []Job{{Input: input, Output: output, Export: &ExportSettings{
		SampleRate: 48000, Channels: 2,
	}}}})
	if err != nil || result.Failed() {
		t.Fatal(result, err)
	}
	w, samples := readSamples(t, output)
	if w.frames() != int64(math.Round(9005*48000./44100)) || w.channels != 2 {
		t.Fatal(w)
	}
	for _, value := range samples {
		if math.Abs(float64(value)-.25) > 1e-6 {
			t.Fatal(value)
		}
	}
}
