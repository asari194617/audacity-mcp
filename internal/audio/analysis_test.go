package audio

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/asari194617/audacity-tools/internal/filescope"
)

func analysisSine(rate, frames, hz int, amplitudes ...float64) []float32 {
	samples := make([]float32, frames*len(amplitudes))
	for frame := range frames {
		value := math.Sin(2 * math.Pi * float64(frame*hz) / float64(rate))
		for i, amplitude := range amplitudes {
			samples[frame*len(amplitudes)+i] = float32(amplitude * value)
		}
	}
	return samples
}

func checkLevel(t *testing.T, got *float64, want, tolerance float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("missing measurement, want %g", want)
	}
	if !finite(*got) || math.Abs(*got-want) > tolerance {
		t.Errorf("got %g, want %g ± %g", *got, want, tolerance)
	}
}

func TestAnalyzeWAVReferenceTones(t *testing.T) {
	// Integrated reference values are the final lavfi.r128.I readings from
	// FFmpeg 9.1 with -af ebur128=metadata=1,ametadata=print:key=lavfi.r128.I.
	for _, tc := range []struct {
		name       string
		rate, hz   int
		amplitudes []float64
		lufs       float64
	}{
		{"mono", 48000, 1000, []float64{.5}, -9.030},
		{"stereo imbalance", 48000, 1000, []float64{.5, .125}, -8.770},
		{"silent right", 48000, 1000, []float64{.5, 0}, -9.030},
		{"low frequency", 44100, 100, []float64{.5}, -10.861},
		{"high rate", 96000, 30, []float64{.5}, -18.054},
		{"low rate", 8000, 1000, []float64{.5}, -9.020},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "tone.wav")
			channels := len(tc.amplitudes)
			makeWave(t, path, tc.rate, channels, analysisSine(tc.rate, 2*tc.rate, tc.hz, tc.amplitudes...))
			got, err := NewEngine().AnalyzeWAV(t.Context(), path)
			if err != nil || got.Frames != int64(2*tc.rate) || got.SampleRate != tc.rate ||
				got.Channels != channels || len(got.PerChannel) != channels || got.ClippedSamples != 0 {
				t.Fatalf("AnalyzeWAV returned %+v, %v", got, err)
			}
			checkLevel(t, got.IntegratedLUFS, tc.lufs, .02)
			var meanSquares float64
			for i, amp := range tc.amplitudes {
				meanSquares += amp * amp / 2
				checkLevel(t, &got.PerChannel[i].RMS, amp/math.Sqrt2, 1e-7)
				checkLevel(t, &got.PerChannel[i].SamplePeak, amp, 1e-5)
			}
			rms := math.Sqrt(meanSquares / float64(channels))
			checkLevel(t, &got.RMS, rms, 1e-7)
			checkLevel(t, got.RMSDBFS, 20*math.Log10(rms), 1e-5)
			checkLevel(t, got.SamplePeakDBFS, -6.0206, .001)
		})
	}
}

func TestAnalysisGatesAndWindows(t *testing.T) {
	const rate = 48000
	samples := analysisSine(rate, 4*rate, 1000, .5)
	// One second each at the original level, -40 dB, silent, original.
	for i := rate; i < 2*rate; i++ {
		samples[i] *= .01
	}
	clear(samples[2*rate : 3*rate])
	meter := newLevelMeter(wave{channels: 1, rate: rate})
	first := rate * 4 / 10
	meter.add(samples[:first-1])
	if meter.result().IntegratedLUFS != nil {
		t.Fatal("measured an incomplete 400 ms block")
	}
	meter.add(samples[first-1 : first])
	checkLevel(t, meter.result().IntegratedLUFS, -9.030, .02)
	meter.add(samples[first:])
	checkLevel(t, meter.result().IntegratedLUFS, -9.736, .02) // FFmpeg ebur128
}

func TestAnalysisRelativeGateSeparatesNearbyLevels(t *testing.T) {
	const rate = 48000
	meter := newLevelMeter(wave{channels: 1, rate: rate})
	meter.add(analysisSine(rate, rate, 1000, .5))
	meter.add(analysisSine(rate, 2*rate, 1000, .06381934))
	meter.add(analysisSine(rate, 3*rate, 1000, .06384874))
	// The quiet sections at -26.90455 and -26.90055 LUFS straddle the
	// -26.90245 relative gate. Comparing individual powers keeps 39 of 57
	// blocks. Grouping both sections into one 0.01 LU bin keeps all 57.
	checkLevel(t, meter.result().IntegratedLUFS, -15.39364, .001)
}

func TestAnalysisRelativeGateAcrossChunks(t *testing.T) {
	const rate = 8000
	const quietPower = 1e-6
	meter := newLoudnessMeter(wave{channels: 1, rate: rate})
	// Fill one chunk with quiet blocks above the absolute gate. A loud
	// final 100 ms pushes the relative gate above every preceding block.
	const quietFrames = (powersPerChunk + 3) * (rate / 10)
	for frame := int64(1); frame <= quietFrames; frame++ {
		meter.addFrame(frame, quietPower)
	}
	for frame := int64(quietFrames + 1); frame <= quietFrames+rate/10; frame++ {
		meter.addFrame(frame, 1)
	}
	want := -0.691 + 10*math.Log10((1+3*quietPower)/4)
	checkLevel(t, meter.integrated(), want, 1e-9)
}

func TestAnalyzeWAVSilenceAndOverloads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input.wav")
	e := NewEngine()
	makeWave(t, path, 8000, 1, make([]float32, 8000))
	silent, err := e.AnalyzeWAV(t.Context(), path)
	if err != nil || silent.IntegratedLUFS != nil || silent.SampleLevels != (SampleLevels{}) || silent.PerChannel[0] != (SampleLevels{}) {
		t.Fatalf("silence = %+v, %v", silent, err)
	}
	if _, err := json.Marshal(silent); err != nil {
		t.Fatal(err)
	}

	makeWave(t, path, 8000, 2, []float32{1, -1, -1.5, .5, 1.25, 0})
	got, err := e.AnalyzeWAV(t.Context(), path)
	if err != nil || got.IntegratedLUFS != nil || got.ClippedSamples != 4 || got.SamplePeak != 1.5 ||
		got.PerChannel[0].ClippedSamples != 3 || got.PerChannel[1].ClippedSamples != 1 || got.PerChannel[1].SamplePeak != 1 {
		t.Fatalf("overloads = %+v, %v", got, err)
	}
	checkLevel(t, got.SamplePeakDBFS, 3.521825, .00001)
	checkLevel(t, &got.RMS, math.Sqrt((1+1+2.25+.25+1.5625)/6), 1e-10)
}

func TestAnalyzePCM32PreservesFullScaleBoundary(t *testing.T) {
	data := probeFixture(1, 2, 48000, 32, 2, false, 0)
	for i, sample := range []uint32{0x80000000, 0x7fffffff, 0x80000001, 0} {
		le.PutUint32(data[44+4*i:], sample)
	}
	path := filepath.Join(t.TempDir(), "pcm.wav")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := NewEngine().AnalyzeWAV(t.Context(), path)
	if err != nil || got.ClippedSamples != 1 || got.SamplePeak != 1 || got.PerChannel[1].SamplePeak != 2147483647./2147483648 {
		t.Fatalf("PCM32 = %+v, %v", got, err)
	}
}

func TestAnalysisChannelWeightsAndUnavailableLoudness(t *testing.T) {
	const rate = 48000
	// A full-scale LFE contributes to peak and RMS but only the half-scale
	// left surround contributes to integrated loudness.
	samples := analysisSine(rate, rate, 1000, 0, 0, 0, 1, .5, 0)
	for _, mask := range []uint32{0x60f, 0x3f} {
		m := newLevelMeter(wave{channels: 6, rate: rate, channelMask: mask})
		m.add(samples)
		out := m.result()
		checkLevel(t, out.IntegratedLUFS, -9.030+10*math.Log10(1.41), .02)
		checkLevel(t, &out.SamplePeak, 1, 0)
		checkLevel(t, &out.RMS, math.Sqrt(1.25/12), 1e-7)
	}
	for _, tc := range []struct {
		w       wave
		samples []float32
	}{
		{wave{channels: 6, rate: rate}, samples}, // unknown layout
		{wave{channels: 1, rate: 4000}, analysisSine(4000, 4000, 1000, .5)},
		{wave{channels: 1, rate: rate}, analysisSine(rate, rate, 1000, .0001)}, // below gate
	} {
		m := newLevelMeter(tc.w)
		m.add(tc.samples)
		if got := m.result(); got.IntegratedLUFS != nil || got.RMSDBFS == nil || got.SamplePeakDBFS == nil {
			t.Fatalf("unexpected result %+v", got)
		}
	}
}

func TestAnalysisRejectsNonFiniteSamplesWhileProbeSkipsAudio(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nonfinite.wav")
	samples := make([]float32, scanBlockFrames+1)
	samples[scanBlockFrames] = float32(math.NaN())
	makeWave(t, path, 8000, 1, samples)
	e := NewEngine()
	if _, err := e.ProbeWAV(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	if got, err := e.AnalyzeWAV(t.Context(), path); err == nil || !strings.Contains(err.Error(), "non-finite") || got.Frames != 0 {
		t.Fatalf("partial or valid result on non-finite input: %+v, %v", got, err)
	}
}

func TestAnalysisScopeSlotsAndCancellation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input.wav")
	makeWave(t, path, 8000, 1, make([]float32, 2*scanBlockFrames))
	policy, err := filescope.New([]string{dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	e := NewEngineWithScope(policy)
	outside := filepath.Join(t.TempDir(), "denied.wav")
	makeWave(t, outside, 8000, 1, []float32{1})
	if _, err := e.AnalyzeWAV(t.Context(), outside); err == nil || strings.Contains(err.Error(), outside) {
		t.Fatalf("unexpected read scope error: %v", err)
	}

	e.slots = make(chan struct{}, 1)
	e.slots <- struct{}{}
	wait, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	if _, err := e.AnalyzeWAV(wait, path); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting for slot: %v", err)
	}
	<-e.slots

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	err = e.scanAudio(ctx, path, func(_ wave, _ int64, _ []float64) error {
		calls++
		cancel()
		return nil
	})
	if calls != 1 || !errors.Is(err, context.Canceled) || len(e.slots) != 0 {
		t.Fatalf("canceled scan visited %d blocks, held %d slots, returned %v", calls, len(e.slots), err)
	}
	e.jobTimeout = time.Nanosecond
	if _, err := e.AnalyzeWAV(t.Context(), path); !errors.Is(err, context.DeadlineExceeded) || len(e.slots) != 0 {
		t.Fatalf("deadline: %v, held %d slots", err, len(e.slots))
	}
}
