package audio

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

func renderEffects(t *testing.T, rate, channels int, samples []float32, effects []Effect) []float32 {
	t.Helper()
	dir := t.TempDir()
	input, output := filepath.Join(dir, "input.wav"), filepath.Join(dir, "output.wav")
	makeWave(t, input, rate, channels, samples)
	result, err := NewEngine().Run(t.Context(), Batch{Jobs: []Job{{Input: input, Output: output, Effects: effects}}})
	if err != nil || result.Failed() {
		t.Fatalf("effects render: %+v, %v", result, err)
	}
	w, rendered := readSamples(t, output)
	if w.rate != rate || w.channels != channels || len(rendered) != len(samples) {
		t.Fatalf("effect changed sample layout: %+v (%d samples)", w, len(rendered))
	}
	return rendered
}

func TestNotchAndPeakingEQ(t *testing.T) {
	const rate = 16000
	samples := make([]float32, 2*rate)
	for i := range rate {
		samples[2*i] = float32(.2*math.Sin(2*math.Pi*200*float64(i)/rate) + .2*math.Sin(2*math.Pi*2000*float64(i)/rate))
	}
	for _, tc := range []struct {
		effect Effect
		wanted float64
	}{
		{Effect{Type: notch, FrequencyHz: ptr(2000.), Q: ptr(4.)}, 0},
		{Effect{Type: equalizer, FrequencyHz: ptr(2000.), Q: ptr(4.), DB: ptr(6.)}, .2 * gainFromDB(6)},
	} {
		t.Run(tc.effect.Type, func(t *testing.T) {
			rendered := renderEffects(t, rate, 2, samples, []Effect{tc.effect})
			if got := tone(rendered, rate, 2000); math.Abs(got-tc.wanted) > .002 {
				t.Fatalf("center tone amplitude: got %.5f want %.5f", got, tc.wanted)
			}
			if got := tone(rendered, rate, 200); math.Abs(got-.2) > .002 {
				t.Fatalf("outside band tone changed to %.5f", got)
			}
			for i := 1; i < len(rendered); i += 2 {
				if rendered[i] != 0 {
					t.Fatal("filter leaked into silent channel")
				}
			}
		})
	}
}

func TestCompressorAndLimiterDynamics(t *testing.T) {
	const rate = 8000
	samples := make([]float32, 3*rate*2)
	for i := range 3 * rate {
		level := []float32{.05, .8, .05}[i/rate]
		samples[2*i], samples[2*i+1] = level, -level/2
	}
	compressed := renderEffects(t, rate, 2, samples, []Effect{{
		Type: compressor, ThresholdDB: ptr(-20.), Ratio: ptr(4.), AttackMS: ptr(0.), ReleaseMS: ptr(50.),
	}})
	want := .1 * math.Pow(8, .25)
	if math.Abs(float64(compressed[rate*2])-want) > .00001 {
		t.Fatalf("above-threshold amplitude = %g, want %g", compressed[rate*2], want)
	}
	if compressed[0] != .05 || compressed[4*rate] >= .05 || math.Abs(float64(compressed[len(compressed)-2]-.05)) > .00001 {
		t.Fatal("compressor failed below-threshold or release behavior")
	}
	for i := 0; i < len(compressed); i += 2 {
		if compressed[i+1] != -compressed[i]/2 {
			t.Fatal("compressor changed stereo balance")
		}
	}
	limited := renderEffects(t, rate, 2, samples, []Effect{{
		Type: limiter, ThresholdDB: ptr(-6.),
	}})
	ceiling := gainFromDB(-6)
	for i := 0; i < len(limited); i += 2 {
		if math.Abs(float64(limited[i])) > ceiling+1e-7 || limited[i+1] != -limited[i]/2 {
			t.Fatal("limiter violated peak ceiling or stereo balance")
		}
	}
	if math.Abs(float64(limited[rate*2])-ceiling) > .00001 {
		t.Fatal("limiter did not react to first loud sample")
	}
}

func TestRangedEffectsAndReverbTail(t *testing.T) {
	const rate = 8000
	samples := make([]float32, rate)
	samples[rate/8], samples[rate/4], samples[7*rate/8] = .5, .5, .5
	rendered := renderEffects(t, rate, 1, samples, []Effect{
		{Type: reverb, Mix: ptr(.5), StartSeconds: ptr(.25), EndSeconds: ptr(.75)},
		{Type: invert, StartSeconds: ptr(.25), EndSeconds: ptr(.75)},
	})
	if rendered[rate/8] != .5 || rendered[rate/4] != -.25 || rendered[7*rate/8] != .5 {
		t.Fatal("ordered effect range did not preserve samples outside the range")
	}
	var energy float64
	for _, sample := range rendered[rate/4+1 : rate*3/4] {
		energy += float64(sample) * float64(sample)
	}
	if energy == 0 || !slices.Equal(rendered[rate*3/4:], samples[rate*3/4:]) {
		t.Fatal("reverb tail missing or leaked past the range")
	}
}

func TestNoiseProfileAndReduction(t *testing.T) {
	const rate = 16000
	samples := make([]float32, 3*rate*2)
	random := rand.New(rand.NewSource(29))
	for i := range len(samples) / 2 {
		noise := .08 * (random.Float64()*2 - 1)
		voice := 0.0
		if i >= 2*rate {
			voice = .4 * math.Sin(2*math.Pi*500*float64(i)/rate)
		}
		samples[2*i] = float32(noise + voice)
	}
	effect := Effect{Type: noiseReduction, ProfileStartSeconds: ptr(0.), ProfileEndSeconds: ptr(.5), ReductionDB: ptr(20.)}
	rendered := renderEffects(t, rate, 2, samples, []Effect{effect})
	power := func(values []float32) float64 {
		var result float64
		for i := rate * 2; i < rate*4; i += 2 {
			result += float64(values[i]) * float64(values[i])
		}
		return result
	}
	if ratio := power(rendered) / power(samples); ratio > .2 {
		t.Fatalf("noise-only power ratio %g, want <= 0.2", ratio)
	}
	if got := tone(rendered[4*rate:], rate, 500); got < .34 || got > .42 {
		t.Fatalf("tone after noise reduction = %g, want near 0.4", got)
	}
	for i := 1; i < len(rendered); i += 2 {
		if rendered[i] != 0 {
			t.Fatal("noise reduction leaked into silent channel")
		}
	}
	effect.ReductionDB = ptr(0.)
	if bypassed := renderEffects(t, rate, 2, samples, []Effect{effect}); !slices.Equal(bypassed, samples) {
		t.Fatal("zero attenuation should preserve samples")
	}
}

func TestAdvancedEffectPreviewMatchesNormalizedFullRender(t *testing.T) {
	const rate, channels = 8192, 2
	dir := t.TempDir()
	input := filepath.Join(dir, "input.wav")
	samples := make([]float32, 3*rate*channels)
	for i := range samples {
		samples[i] = float32(.3 * math.Sin(.13*float64(i)))
	}
	makeWave(t, input, rate, channels, samples)
	full := Job{Input: input, Output: filepath.Join(dir, "full.wav"),
		StartSeconds: ptr(.25), EndSeconds: ptr(2.75),
		Effects: []Effect{
			{Type: noiseReduction, ProfileStartSeconds: ptr(0.), ProfileEndSeconds: ptr(.125)},
			{Type: notch, FrequencyHz: ptr(1000.), StartSeconds: ptr(.125), EndSeconds: ptr(1.25)},
			{Type: equalizer, FrequencyHz: ptr(200.), DB: ptr(3.)},
			{Type: compressor}, {Type: reverb}, {Type: limiter},
		},
		Normalization: &Normalization{Mode: NormalizePeak, Target: ptr(-1.)},
	}
	preview := full
	preview.Output = filepath.Join(dir, "preview.wav")
	const start, end = 5741, 13003
	preview.Preview = &Preview{StartSeconds: ptr(float64(start) / rate), EndSeconds: ptr(float64(end) / rate)}
	result, err := NewEngine().Run(t.Context(), Batch{Jobs: []Job{full, preview}})
	if err != nil || result.Failed() {
		t.Fatalf("full and preview: %+v, %v", result, err)
	}
	_, original := readSamples(t, full.Output)
	_, excerpt := readSamples(t, preview.Output)
	if !slices.Equal(excerpt, original[start*channels:end*channels]) {
		t.Fatal("stateful effects and normalization changed preview samples")
	}
}

func TestAdvancedEffectsInvalidParametersDoNotPublish(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "source.wav")
	makeWave(t, input, 8000, 1, make([]float32, 8000))
	engine := NewEngine()
	effects := []Effect{
		{Type: notch, FrequencyHz: ptr(4000.)},
		{Type: equalizer, FrequencyHz: ptr(100.), Q: ptr(.01), DB: ptr(3.)},
		{Type: equalizer, FrequencyHz: ptr(100.)},
		{Type: compressor, Ratio: ptr(.99)},
		{Type: compressor, AttackMS: ptr(math.NaN())},
		{Type: limiter, ThresholdDB: ptr(1.)},
		{Type: reverb, Mix: ptr(1.1)},
		{Type: reverb, StartSeconds: ptr(.8), EndSeconds: ptr(.7)},
		{Type: noiseReduction, ProfileStartSeconds: ptr(0.), ProfileEndSeconds: ptr(.001)},
		{Type: noiseReduction, ProfileStartSeconds: ptr(0.), ProfileEndSeconds: ptr(2.)},
		{Type: noiseReduction, ProfileStartSeconds: ptr(0.)},
		{Type: lowPass, CutoffHz: ptr(100.), Ratio: ptr(2.)},
	}
	for i, effect := range effects {
		output := filepath.Join(dir, fmt.Sprintf("invalid-%d.wav", i))
		job := Job{Input: input, Output: output, Effects: []Effect{effect}}
		for _, dryRun := range []bool{true, false} {
			result, err := engine.Run(t.Context(), Batch{Jobs: []Job{job}, DryRun: dryRun})
			if err != nil || result.Jobs[0].ErrorCode != jobs.InvalidJob || result.Jobs[0].Published.WAV != "" {
				t.Fatalf("effect %d (dry run %t): %+v, %v", i, dryRun, result, err)
			}
			if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("invalid effect published WAV: %v", err)
			}
		}
	}
}
