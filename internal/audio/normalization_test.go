package audio

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/progress"
)

func normalizedWAV(t *testing.T, job Job) (*NormalizationResult, Analysis) {
	t.Helper()
	engine := NewEngine()
	batch, err := engine.Run(t.Context(), Batch{Jobs: []Job{job}})
	if err != nil || batch.Failed() || batch.Jobs[0].Normalization == nil || batch.Jobs[0].Published.WAV != job.Output {
		t.Fatalf("normalization failed: %+v, %v", batch, err)
	}
	report := batch.Jobs[0].Normalization
	check, err := engine.AnalyzeWAV(t.Context(), job.Output)
	if err != nil {
		t.Fatal(err)
	}
	level := check.SamplePeakDBFS
	if report.Mode == NormalizeLUFS {
		level = check.IntegratedLUFS
	}
	for _, pair := range [][2]*float64{{report.AchievedLevel, level}, {report.SamplePeakDBFS, check.SamplePeakDBFS}} {
		a, b := pair[0], pair[1]
		if (a == nil) != (b == nil) || (a != nil && math.Abs(*a-*b) > 1e-5) {
			t.Fatalf("report disagrees with remeasured WAV: %+v, %+v", report, check)
		}
	}
	if check.SamplePeak > math.Pow(10, report.PeakCeilingDBFS/20) {
		t.Fatalf("output peak %g exceeds ceiling %g dBFS", check.SamplePeak, report.PeakCeilingDBFS)
	}
	return report, check
}

func TestNormalizePeakAfterTrimAndEffects(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input.wav")
	makeWave(t, input, 8000, 2, []float32{1, -1, -.25, .125, .125, -.0625, -1, 1})
	double := 20 * math.Log10(2)
	job := Job{
		Input: input, Output: filepath.Join(dir, "output.wav"),
		StartSeconds: ptr(1. / 8000), EndSeconds: ptr(3. / 8000),
		Effects:       []Effect{{Type: amplify, DB: &double}},
		Normalization: &Normalization{Mode: NormalizePeak, Target: ptr(-3.)},
	}
	report, check := normalizedWAV(t, job)
	if report.CeilingLimited || report.Silent || report.PeakCeilingDBFS != 0 ||
		report.InputLevel == nil || math.Abs(*report.InputLevel+double) > 1e-5 ||
		math.Abs(report.AppliedGainDB-(double-3)) > 1e-5 ||
		check.SamplePeakDBFS == nil || math.Abs(*check.SamplePeakDBFS+3) > 1e-5 {
		t.Fatalf("unexpected gain or output level: %+v, %+v", report, check)
	}
	_, got := readSamples(t, job.Output)
	if len(got) != 4 || got[0] >= 0 || got[1] != -got[0]/2 || got[2] != got[1] || got[3] != -got[2]/2 {
		t.Fatalf("stereo balance changed: %v", got)
	}

	job.Output = filepath.Join(dir, "limited.wav")
	job.Normalization.PeakCeilingDBFS = ptr(-9.)
	report, check = normalizedWAV(t, job)
	if !report.CeilingLimited || report.AppliedGainDB >= 0 || math.Abs(*check.SamplePeakDBFS+9) > 1e-5 {
		t.Fatalf("peak ceiling did not take precedence: %+v, %+v", report, check)
	}
}

func TestNormalizeIntegratedLoudness(t *testing.T) {
	const rate = 48000
	samples := make([]float32, 2*rate)
	for frame := range samples {
		samples[frame] = float32(.1 * math.Sin(2*math.Pi*1000*float64(frame)/rate))
	}
	input := filepath.Join(t.TempDir(), "tone.wav")
	makeWave(t, input, rate, 1, samples)
	for _, tc := range []struct {
		name            string
		target, ceiling float64
		limited         bool
		want            *float64
	}{
		{"reachable", -16, -1, false, ptr(-16.)},
		{"limited", -6, -9, true, ptr(-12.)},
		{"below loudness gate", -16, -90, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, check := normalizedWAV(t, Job{
				Input: input, Output: filepath.Join(t.TempDir(), "result.wav"),
				Normalization: &Normalization{Mode: NormalizeLUFS, Target: &tc.target, PeakCeilingDBFS: &tc.ceiling},
			})
			if report.CeilingLimited != tc.limited || report.InputLevel == nil || math.Abs(*report.InputLevel+23) > .1 {
				t.Fatalf("unexpected loudness plan: %+v", report)
			}
			if tc.limited && math.Abs(*check.SamplePeakDBFS-tc.ceiling) > 1e-5 {
				t.Fatalf("expected peak at ceiling %g, got %g", tc.ceiling, *check.SamplePeakDBFS)
			}
			if tc.want == nil {
				if check.IntegratedLUFS != nil {
					t.Fatalf("expected output below gate, got %g", *check.IntegratedLUFS)
				}
			} else if check.IntegratedLUFS == nil || math.Abs(*check.IntegratedLUFS-*tc.want) > .1 ||
				math.Abs(*report.InputLevel+report.AppliedGainDB-*tc.want) > .1 {
				t.Fatalf("expected %g LUFS, got %+v, %+v", *tc.want, report, check)
			}
		})
	}
}

func TestNormalizeSilenceAndUnavailableLoudness(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input.wav")
	makeWave(t, input, 8000, 2, []float32{0, 0})
	for _, mode := range []string{NormalizePeak, NormalizeLUFS} {
		report, check := normalizedWAV(t, Job{
			Input: input, Output: filepath.Join(dir, mode+".wav"),
			Normalization: &Normalization{Mode: mode, Target: ptr(-16.)},
		})
		if !report.Silent || report.CeilingLimited || report.AppliedGainDB != 0 || report.InputLevel != nil ||
			report.AchievedLevel != nil || check.SamplePeak != 0 {
			t.Fatalf("silence changed: %+v", report)
		}
	}

	makeWave(t, input, 8000, 1, []float32{.25})
	occupied := filepath.Join(dir, "existing.wav")
	makeWave(t, occupied, 8000, 1, []float32{.75})
	short := filepath.Join(dir, "short.wav")
	batch, err := NewEngine().Run(t.Context(), Batch{Jobs: []Job{
		{Input: input, Output: short, Normalization: &Normalization{Mode: NormalizeLUFS, Target: ptr(-16.)}},
		{Input: input, Output: occupied, Normalization: &Normalization{Mode: NormalizePeak, Target: ptr(-3.)}},
	}})
	if err != nil || batch.Jobs[0].ErrorCode != jobs.InvalidJob || batch.Jobs[1].ErrorCode != jobs.OutputExists {
		t.Fatalf("unexpected errors: %+v, %v", batch, err)
	}
	for _, job := range batch.Jobs {
		if job.Published.WAV != "" || job.Normalization != nil {
			t.Fatalf("failed normalization returned output: %+v", job)
		}
	}
	if _, err := os.Lstat(short); !os.IsNotExist(err) {
		t.Fatalf("unmeasurable input created an output: %v", err)
	}
	if _, got := readSamples(t, occupied); len(got) != 1 || got[0] != .75 {
		t.Fatalf("existing output changed: %v", got)
	}
}

func TestNormalizationParameters(t *testing.T) {
	for _, n := range []Normalization{
		{Mode: "rms", Target: ptr(-3.)},
		{Mode: NormalizePeak},
		{Mode: NormalizePeak, Target: ptr(math.NaN())},
		{Mode: NormalizePeak, Target: ptr(.1)},
		{Mode: NormalizePeak, Target: ptr(-121.)},
		{Mode: NormalizeLUFS, Target: ptr(-71.)},
		{Mode: NormalizeLUFS, Target: ptr(-16.), PeakCeilingDBFS: ptr(math.Inf(-1))},
		{Mode: NormalizeLUFS, Target: ptr(-16.), PeakCeilingDBFS: ptr(1.)},
	} {
		if err := validateNormalization(&n); err == nil {
			t.Fatalf("accepted invalid normalization: %+v", n)
		}
	}
}

func TestNormalizationCancelsEitherPass(t *testing.T) {
	input := filepath.Join(t.TempDir(), "input.wav")
	makeWave(t, input, 8000, 1, make([]float32, 16000))
	for _, threshold := range []int{1, 51} {
		ctx, cancel := context.WithCancel(t.Context())
		ctx = progress.WithReporter(ctx, func(update progress.Update) {
			if update.Phase == progress.RenderingWAV && update.Percent >= threshold {
				cancel()
			}
		})
		dir := t.TempDir()
		batch, err := NewEngine().Run(ctx, Batch{Jobs: []Job{{
			Input: input, Output: filepath.Join(dir, "output.wav"),
			Effects:       []Effect{{Type: lowPass, CutoffHz: ptr(1000.)}},
			Normalization: &Normalization{Mode: NormalizePeak, Target: ptr(-1.)},
		}}})
		cancel()
		if err != nil || batch.Status != jobs.Canceled || batch.Jobs[0].Published.WAV != "" {
			t.Fatalf("cancel at %d%%: %+v, %v", threshold, batch, err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("files left after cancellation: %v, %v", entries, err)
		}
	}
}

func TestNormalizationRejectsPeakIncreaseBetweenPasses(t *testing.T) {
	input := filepath.Join(t.TempDir(), "input.wav")
	makeWave(t, input, 8000, 1, []float32{.125})
	dir := t.TempDir()
	job := Job{
		Input: input, Output: filepath.Join(dir, "output.wav"),
		Normalization: &Normalization{Mode: NormalizePeak, Target: ptr(-1.)},
	}
	ctx := progress.WithReporter(t.Context(), func(update progress.Update) {
		if update.Phase == progress.RenderingWAV && update.Percent == 50 {
			makeWave(t, input, 8000, 1, []float32{1})
		}
	})
	if result, err := NewEngine().processFile(ctx, job); err == nil || result.Normalization != nil {
		t.Fatalf("unexpected normalization after source change: %+v, %v", result, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("files left after source change: %v, %v", entries, err)
	}
}
