package audio

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/codecs"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

func TestAudioCodecBatch(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "tone.wav")
	const rate, frames, channels = 48000, 12000, 2
	samples := make([]float32, frames*channels)
	for frame := 0; frame < frames; frame++ {
		value := float32(0.5 * math.Sin(2*math.Pi*440*float64(frame)/rate))
		samples[frame*channels], samples[frame*channels+1] = value, value/2
	}
	makeWave(t, source, rate, channels, samples)
	policy, err := filescope.New([]string{dir}, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	engine := NewEngineWithScope(policy)
	for _, format := range codecs.Discover(t.Context()) {
		if !format.Encode || !format.Decode || format.Codec == "aac" {
			continue
		}
		t.Run(format.Name, func(t *testing.T) {
			compressed := filepath.Join(dir, format.Codec+format.OutputExtensions[0])
			encoded, err := engine.Run(t.Context(), Batch{Jobs: []Job{{Input: source, Output: compressed}}})
			if err != nil || encoded.Failed() || encoded.Jobs[0].Published.Audio != compressed || encoded.Jobs[0].Published.WAV != "" {
				t.Fatalf("encode failed: %+v (%v)", encoded, err)
			}
			retry, err := engine.Run(t.Context(), Batch{Jobs: []Job{{Input: source, Output: compressed}}})
			if err != nil || retry.Jobs[0].ErrorCode != jobs.OutputExists || retry.Jobs[0].Published != (jobs.Artifacts{}) {
				t.Fatalf("overwriting codec output not rejected: %+v (%v)", retry, err)
			}
			output := filepath.Join(dir, format.Codec+".wav")
			job := Job{Input: compressed, Output: output}
			plan, err := engine.Run(t.Context(), Batch{DryRun: true, Jobs: []Job{job}})
			if err != nil || plan.Failed() || plan.Jobs[0].Published != (jobs.Artifacts{}) {
				t.Fatalf("dry run failed: %+v (%v)", plan, err)
			}
			if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("dry run created output: %v", err)
			}
			decoded, err := engine.Run(t.Context(), Batch{Jobs: []Job{job}})
			if err != nil || decoded.Failed() || decoded.Jobs[0].Published.WAV != output {
				t.Fatalf("decode failed: %+v (%v)", decoded, err)
			}
			w, got := readSamples(t, output)
			if w.rate != rate || w.channels != channels {
				t.Fatalf("unexpected decoded layout: %+v", w)
			}
			// Lossy encoders can include codec delay and padding. FLAC
			// must preserve the complete sample count and PCM24 accuracy.
			if format.Codec == "flac" {
				if len(got) != len(samples) {
					t.Fatalf("FLAC length %d, want %d", len(got), len(samples))
				}
				for i := range got {
					if math.Abs(float64(got[i]-samples[i])) > 1.0/8388608 {
						t.Fatalf("FLAC sample %d: got %g, want %g", i, got[i], samples[i])
					}
				}
			} else {
				if math.Abs(float64(w.frames()-frames)) > 2304 {
					t.Fatalf("unexpected lossy padding: %d", w.frames())
				}
				var sum float64
				for _, value := range got {
					sum += float64(value * value)
				}
				rms := math.Sqrt(sum / float64(len(got)))
				if rms < 0.20 || rms > 0.33 {
					t.Fatalf("unexpected lossy decoded RMS: %g", rms)
				}
			}
		})
	}
}

func TestAudioCodecFailuresDoNotPublish(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "broken.flac")
	if err := os.WriteFile(input, []byte("this is not encoded audio"), 0600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "target.wav")
	engine := NewEngine()
	result, err := engine.Run(t.Context(), Batch{Jobs: []Job{{Input: input, Output: output}}})
	if err != nil || !result.Failed() || (result.Jobs[0].ErrorCode != "invalid_audio" && result.Jobs[0].ErrorCode != "codec_unavailable") {
		t.Fatalf("invalid compressed input: %+v (%v)", result, err)
	}
	if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid decode published an output: %v", err)
	}
	t.Setenv("PATH", dir)
	wav := filepath.Join(dir, "source.wav")
	makeWave(t, wav, 8000, 1, []float32{0.25, 0.5})
	compressed := filepath.Join(dir, "unavailable.mp3")
	result, err = engine.Run(t.Context(), Batch{Jobs: []Job{{Input: wav, Output: compressed}}})
	if err != nil || result.Jobs[0].ErrorCode != "codec_unavailable" || result.Jobs[0].Published.Audio != "" {
		t.Fatalf("missing codec result: %+v (%v)", result, err)
	}
	result, err = engine.Run(t.Context(), Batch{Jobs: []Job{{Input: wav, Output: output}}})
	if err != nil || result.Failed() || result.Jobs[0].Published.WAV != output {
		t.Fatalf("native WAV must work without codecs: %+v (%v)", result, err)
	}
}

func TestGeneratedCodecEffectsToWaveform(t *testing.T) {
	flac := false
	for _, format := range codecs.Discover(t.Context()) {
		if format.Codec == "flac" && format.Encode && format.Decode {
			flac = true
			break
		}
	}
	if !flac {
		t.Skip("FLAC codec unavailable")
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "generated.wav")
	encoded := filepath.Join(dir, "encoded.flac")
	output := filepath.Join(dir, "processed.wav")
	engine := NewEngine()
	for _, job := range []Job{
		{Output: source, Generator: &Generator{Type: GenerateTone, DurationSeconds: 1,
			SampleRate: 16000, Channels: 2, Amplitude: ptr(.8), FrequencyHz: ptr(500.), Waveform: ptr("sine")}},
		{Input: source, Output: encoded, Effects: []Effect{{Type: equalizer, FrequencyHz: ptr(500.), DB: ptr(-3.)}}},
		{Input: encoded, Output: output, Effects: []Effect{
			{Type: noiseReduction, ProfileStartSeconds: ptr(0.), ProfileEndSeconds: ptr(.25), ReductionDB: ptr(2.)},
			{Type: limiter, ThresholdDB: ptr(-12.)},
		}},
	} {
		result, err := engine.Run(t.Context(), Batch{Jobs: []Job{job}})
		if err != nil || result.Failed() {
			t.Fatalf("processing %s: %+v, %v", job.Output, result, err)
		}
	}
	waveform, err := engine.WaveformWAV(t.Context(), WaveformRequest{
		VisualizationRangeRequest: VisualizationRangeRequest{Path: output}, Bins: ptr(16),
	})
	if err != nil || waveform.TotalFrames != 16000 || waveform.Channels != 2 || len(waveform.Bins) != 16 {
		t.Fatalf("waveform: %+v, %v", waveform, err)
	}
	ceiling := gainFromDB(-12)
	for _, bin := range waveform.Bins {
		for _, peak := range bin.PerChannel {
			if math.Abs(peak.Min) > ceiling+1e-7 || math.Abs(peak.Max) > ceiling+1e-7 {
				t.Fatalf("waveform exceeded limiter ceiling: %+v", peak)
			}
		}
	}
}
