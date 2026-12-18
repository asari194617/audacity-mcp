package audio

import (
	"math"
	"path/filepath"
	"slices"
	"testing"
)

func TestNormalizedPreviewUsesWholeClipGainAndMeasuresExcerpt(t *testing.T) {
	const rate = 48000
	samples := make([]float32, 2*rate)
	for i := range samples {
		samples[i] = float32(.4 * math.Sin(2*math.Pi*1000*float64(i)/rate))
	}
	dir := t.TempDir()
	full := Job{
		Input: filepath.Join(dir, "source.wav"), Output: filepath.Join(dir, "full.wav"),
		Effects:       []Effect{{Type: lowPass, CutoffHz: ptr(1800.)}, {Type: fadeIn}},
		Normalization: &Normalization{Mode: NormalizeLUFS, Target: ptr(-16.), PeakCeilingDBFS: ptr(-1.)},
	}
	makeWave(t, full.Input, rate, 1, samples)
	preview := full
	preview.Output = filepath.Join(dir, "preview.wav")
	preview.Preview = &Preview{StartSeconds: ptr(.25), EndSeconds: ptr(.5)}
	all, _ := normalizedWAV(t, full)
	part, _ := normalizedWAV(t, preview)
	if part.AppliedGainDB != all.AppliedGainDB || *part.InputLevel != *all.InputLevel ||
		part.AchievedLevel != nil || *part.SamplePeakDBFS >= *all.SamplePeakDBFS {
		t.Fatalf("expected full-clip planning and excerpt-only measurements: %+v, %+v", all, part)
	}
	_, original := readSamples(t, full.Output)
	_, excerpt := readSamples(t, preview.Output)
	if !slices.Equal(excerpt, original[rate/4:rate/2]) {
		t.Fatal("normalization changed the preview samples")
	}
}
