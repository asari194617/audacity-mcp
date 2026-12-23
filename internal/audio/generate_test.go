package audio

import (
	"bytes"
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/progress"
)

func TestGenerateToneAndSilence(t *testing.T) {
	dir := t.TempDir()
	tonePath, silentPath := filepath.Join(dir, "tone.wav"), filepath.Join(dir, "silent.wav")
	result, err := NewEngine().Run(t.Context(), Batch{Jobs: []Job{
		{Output: tonePath, Generator: &Generator{Type: GenerateTone, DurationSeconds: .12345, SampleRate: 8000, Channels: 2, FrequencyHz: ptr(1000.), Waveform: ptr("sine"), Amplitude: ptr(.5)}},
		{Output: silentPath, Generator: &Generator{Type: GenerateSilence, DurationSeconds: .001, SampleRate: 44100, Channels: 3}},
	}})
	if err != nil || result.Failed() || result.Jobs[0].Published.WAV != tonePath || result.Jobs[0].Frames != 988 || result.Jobs[1].Frames != 44 {
		t.Fatal(result, err)
	}
	w, samples := readSamples(t, tonePath)
	if w.channels != 2 || w.rate != 8000 || w.frames() != 988 {
		t.Fatal(w)
	}
	for i := range w.frames() {
		expected := .5 * math.Sin(2*math.Pi*float64(i)/8)
		if math.Abs(float64(samples[i*2])-expected) > 1e-6 || samples[i*2] != samples[i*2+1] {
			t.Fatalf("tone frame %d: %v and %v, wanted %v", i, samples[i*2], samples[i*2+1], expected)
		}
	}
	w, samples = readSamples(t, silentPath)
	if w.channels != 3 || w.rate != 44100 || w.frames() != 44 {
		t.Fatal(w)
	}
	for _, sample := range samples {
		if sample != 0 {
			t.Fatal("nonzero silence sample", sample)
		}
	}
}

func TestGenerateToneWaveforms(t *testing.T) {
	for name, expected := range map[string][]float64{
		"sine": {0, 1, 0, -1}, "square": {1, 1, -1, -1},
		"triangle": {-1, 0, 1, 0}, "sawtooth": {-1, -.5, 0, .5},
	} {
		for i, want := range expected {
			if got := toneWaveform(name)(float64(i) / 4); math.Abs(got-want) > 1e-12 {
				t.Fatalf("%s phase %d/4: %v != %v", name, i, got, want)
			}
		}
	}
}

func TestNoiseSeedAndColor(t *testing.T) {
	dir := t.TempDir()
	var differences []float64
	for _, color := range []string{"white", "pink", "brownian"} {
		t.Run(color, func(t *testing.T) {
			const frames = 32768
			paths := []string{filepath.Join(dir, color+"-a.wav"), filepath.Join(dir, color+"-b.wav"), filepath.Join(dir, color+"-c.wav")}
			generator := Generator{Type: GenerateNoise, DurationSeconds: 1, SampleRate: frames, Channels: 2, NoiseColor: &color, Amplitude: ptr(.75), Seed: ptr(int64(1234))}
			other := generator
			other.Seed = ptr(int64(0))
			result, err := NewEngine().Run(t.Context(), Batch{Workers: 3, Jobs: []Job{
				{Output: paths[0], Generator: &generator}, {Output: paths[1], Generator: &generator}, {Output: paths[2], Generator: &other},
			}})
			if err != nil || result.Failed() {
				t.Fatal(result, err)
			}
			a, err := os.ReadFile(paths[0])
			if err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(paths[1])
			if err != nil {
				t.Fatal(err)
			}
			c, err := os.ReadFile(paths[2])
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(a, b) || bytes.Equal(a, c) {
				t.Fatal("noise seed did not produce repeatable/distinct data")
			}
			_, samples := readSamples(t, paths[0])
			var energy, differencesEnergy, sum float64
			var differentChannels bool
			for i := range frames {
				s := float64(samples[2*i])
				if math.Abs(s) > .75+1e-6 || math.Abs(float64(samples[2*i+1])) > .75+1e-6 {
					t.Fatal("noise exceeded amplitude")
				}
				differentChannels = differentChannels || samples[2*i] != samples[2*i+1]
				energy += s * s
				sum += s
				if i > 0 {
					delta := s - float64(samples[2*(i-1)])
					differencesEnergy += delta * delta
				}
			}
			variance := energy/frames - math.Pow(sum/frames, 2)
			if variance < 1e-6 || !differentChannels {
				t.Fatal("noise lacks variance or stereo independence")
			}
			if color == "white" && (math.Abs(sum/frames) > .01 || math.Abs(variance-.75*.75/3) > .01) {
				t.Fatalf("white noise mean %v, variance %v", sum/frames, variance)
			}
			differences = append(differences, differencesEnergy/frames/variance)
		})
	}
	if len(differences) != 3 || differences[0] < 1.9 || differences[0] > 2.1 || differences[1] >= differences[0] || differences[2] >= differences[1]/4 {
		t.Fatalf("unexpected successive difference variance ratios for white, pink, brownian: %v", differences)
	}
}

func TestGeneratorValidationAndDryRun(t *testing.T) {
	dir := t.TempDir()
	newJob := func(name string, generator Generator) Job {
		return Job{Output: filepath.Join(dir, name+".wav"), Generator: &generator}
	}
	generator := Generator{Type: GenerateTone, DurationSeconds: 1, SampleRate: 8000, Channels: 1, FrequencyHz: ptr(1000.), Waveform: ptr("sine"), Amplitude: ptr(.5)}
	badRate := generator
	badRate.SampleRate = maxWaveSampleRate + 1
	badFreq := generator
	badFreq.FrequencyHz = ptr(4000.)
	badDuration := generator
	badDuration.DurationSeconds = 1e100
	tinyDuration := generator
	tinyDuration.DurationSeconds = .00001
	badAmplitude := generator
	badAmplitude.Amplitude = ptr(-.1)
	conflict := newJob("wrong-input", generator)
	conflict.Input = "already.wav"
	preview := newJob("wrong-preview", generator)
	preview.Preview = &Preview{StartSeconds: ptr(0.), EndSeconds: ptr(.5)}
	request := Batch{DryRun: true, Jobs: []Job{
		newJob("valid", generator), newJob("rate", badRate), newJob("freq", badFreq), newJob("duration", badDuration), newJob("tiny", tinyDuration), newJob("amp", badAmplitude), conflict, preview,
	}}
	result, err := NewEngine().Run(t.Context(), request)
	if err != nil || result.Status != jobs.Partial || result.Jobs[0].Frames != 8000 || checkNamed(t, result.Jobs[0].Checks, "generator").Status != "passed" {
		t.Fatal(result, err)
	}
	for _, job := range result.Jobs[1:] {
		if job.ErrorCode != jobs.InvalidJob || job.Published != (jobs.Artifacts{}) {
			t.Fatal(job)
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestGeneratorPublicationAndCancellation(t *testing.T) {
	write, outside := t.TempDir(), t.TempDir()
	policy, err := filescope.New(nil, []string{write})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	engine := NewEngineWithScope(policy)
	generator := &Generator{Type: GenerateSilence, DurationSeconds: 1, Channels: 2, SampleRate: 48000}
	output := filepath.Join(write, "ok.wav")
	result, err := engine.Run(t.Context(), Batch{Jobs: []Job{
		{Output: output, Generator: generator}, {Output: filepath.Join(outside, "denied.wav"), Generator: generator},
	}})
	if err != nil || result.Status != jobs.Partial || result.Jobs[0].Published.WAV != output || result.Jobs[1].ErrorCode != jobs.PublicationFailed {
		t.Fatal(result, err)
	}
	existing, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	result, err = engine.Run(t.Context(), Batch{Jobs: []Job{{Output: output, Generator: generator}}})
	if err != nil || result.Jobs[0].ErrorCode != jobs.OutputExists {
		t.Fatal(result, err)
	}
	data, err := os.ReadFile(output)
	if err != nil || !bytes.Equal(data, existing) {
		t.Fatal("existing output changed", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx = progress.WithReporter(ctx, func(update progress.Update) {
		if update.Phase == progress.RenderingWAV {
			cancel()
		}
	})
	canceled := filepath.Join(write, "canceled.wav")
	result, err = engine.Run(ctx, Batch{Jobs: []Job{{Output: canceled, Generator: generator}}})
	if err != nil || result.Status != jobs.Canceled || result.Jobs[0].Published != (jobs.Artifacts{}) {
		t.Fatal(result, err)
	}
	if _, err := os.Stat(canceled); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(write); err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
}
