package audio

import (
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

func TestPreviewMatchesFullRender(t *testing.T) {
	const rate, channels = 8192, 2
	input := filepath.Join(t.TempDir(), "input.wav")
	samples := make([]float32, 3*rate*channels)
	for i := range samples {
		samples[i] = float32(math.Sin(.13*float64(i))) / 2
	}
	makeWave(t, input, rate, channels, samples)
	engine := NewEngine()

	for _, tc := range []struct {
		name string
		job  Job
	}{
		{"filter", Job{Effects: []Effect{{Type: lowPass, CutoffHz: ptr(400.)}}}},
		{"fade", Job{Effects: []Effect{{Type: fadeOut}}}},
		{"trim", Job{StartSeconds: ptr(.25), EndSeconds: ptr(2.25)}},
		{"trim and ordered effects", Job{
			StartSeconds: ptr(.25), EndSeconds: ptr(2.25),
			Effects: []Effect{{Type: fadeIn, Seconds: ptr(1.2)}, {Type: highPass, CutoffHz: ptr(90.)}, {Type: fadeOut}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			full := tc.job
			full.Input, full.Output = input, filepath.Join(dir, "full.wav")
			preview := full
			preview.Output = filepath.Join(dir, "preview.wav")
			// Skip a whole block, then start and end inside different blocks.
			preview.Preview = &Preview{StartSeconds: ptr(5760.5 / rate), EndSeconds: ptr(10310.25 / rate)}
			const start, end = 5761, 10310
			batch, err := engine.Run(t.Context(), Batch{Jobs: []Job{full, preview}})
			if err != nil || batch.Failed() {
				t.Fatalf("batch = %+v, %v", batch, err)
			}
			got := batch.Jobs[1]
			if batch.Jobs[0].Preview != nil || got.Preview == nil ||
				*got.Preview != (PreviewResult{StartFrame: start, EndFrame: end}) ||
				got.Frames != end-start || got.Published.WAV != preview.Output {
				t.Fatalf("unexpected result: %+v", batch)
			}
			_, original := readSamples(t, full.Output)
			w, excerpt := readSamples(t, preview.Output)
			if w.frames() != end-start || w.channels != channels || w.rate != rate {
				t.Fatalf("preview WAV = %+v", w)
			}
			info, err := os.Stat(preview.Output)
			if err != nil || info.Size() != w.dataOffset+w.dataSize {
				t.Fatalf("unexpected preview file size: %v, %v", info, err)
			}
			for i, want := range original[start*channels : end*channels] {
				if math.Float32bits(excerpt[i]) != math.Float32bits(want) {
					t.Fatalf("sample %d = %g, want %g", i, excerpt[i], want)
				}
			}
		})
	}
}

func TestPreviewRejectsInvalidRanges(t *testing.T) {
	dir := t.TempDir()
	input, output := filepath.Join(dir, "input.wav"), filepath.Join(dir, "preview.wav")
	makeWave(t, input, 8000, 1, make([]float32, 16000))
	engine := NewEngine()
	for _, preview := range []Preview{
		{}, {StartSeconds: ptr(0.)}, {EndSeconds: ptr(1.)},
		{ptr(-.1), ptr(1.)}, {ptr(math.NaN()), ptr(1.)}, {ptr(0.), ptr(math.Inf(1))},
		{ptr(1.), ptr(.5)}, {ptr(.5), ptr(.5)}, {ptr(0.), ptr(.00001)},
		{ptr(0.), ptr(math.Nextafter(1, 2))}, // within the source but beyond the trim
	} {
		job := Job{Input: input, Output: output, StartSeconds: ptr(.25), EndSeconds: ptr(1.25), Preview: &preview}
		result, err := engine.Run(t.Context(), Batch{Jobs: []Job{job}})
		if err != nil || result.Jobs[0].ErrorCode != jobs.InvalidJob || result.Jobs[0].Published.WAV != "" || result.Jobs[0].Preview != nil {
			t.Fatalf("invalid preview %+v: %+v, %v", preview, result, err)
		}
	}
	if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid preview left an output", err)
	}
}

func TestScopedPreviewStopsAtEndAndPreservesExistingFiles(t *testing.T) {
	readDir, outDir := t.TempDir(), t.TempDir()
	policy, err := filescope.New([]string{readDir}, []string{outDir})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	engine := NewEngineWithScope(policy)
	input := filepath.Join(readDir, "input.wav")
	// The non-finite sample immediately after the preview must never be decoded.
	makeWave(t, input, 8000, 1, []float32{.25, float32(math.NaN())})
	output, occupied, denied := filepath.Join(outDir, "preview.wav"), filepath.Join(outDir, "existing.wav"), filepath.Join(readDir, "denied.wav")
	makeWave(t, occupied, 8000, 1, []float32{.75})
	preview := &Preview{StartSeconds: ptr(0.), EndSeconds: ptr(1. / 8000)}
	result, err := engine.Run(t.Context(), Batch{Jobs: []Job{
		{Input: input, Output: output, Preview: preview},
		{Input: input, Output: occupied, Preview: preview},
		{Input: input, Output: denied, Preview: preview},
	}})
	if err != nil || result.Status != jobs.Partial || result.Jobs[0].Frames != 1 ||
		result.Jobs[1].ErrorCode != jobs.OutputExists || result.Jobs[1].Published.WAV != "" ||
		result.Jobs[2].ErrorCode != jobs.PublicationFailed || result.Jobs[2].Published.WAV != "" {
		t.Fatalf("batch = %+v, %v", result, err)
	}
	for path, want := range map[string]float32{output: .25, occupied: .75} {
		if _, samples := readSamples(t, path); len(samples) != 1 || samples[0] != want {
			t.Fatalf("%s: %v", path, samples)
		}
	}
	if _, err := os.Lstat(denied); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preview escaped output scope", err)
	}
}

func TestCancelDuringPreviewFilterHistory(t *testing.T) {
	input, outputDir := filepath.Join(t.TempDir(), "input.wav"), t.TempDir()
	makeWave(t, input, 8000, 1, make([]float32, 16000))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx = progress.WithReporter(ctx, func(update progress.Update) {
		if update.Phase == progress.RenderingWAV && update.Percent > 0 && update.Percent < 50 {
			cancel()
		}
	})
	result, err := NewEngine().Run(ctx, Batch{Jobs: []Job{{
		Input: input, Output: filepath.Join(outputDir, "preview.wav"),
		Effects: []Effect{{Type: lowPass, CutoffHz: ptr(1000.)}},
		Preview: &Preview{StartSeconds: ptr(1.5), EndSeconds: ptr(2.)},
	}}})
	if err != nil || result.Status != jobs.Canceled || result.Jobs[0].Published.WAV != "" {
		t.Fatalf("batch = %+v, %v", result, err)
	}
	if entries, err := os.ReadDir(outputDir); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}
