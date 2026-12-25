package audio

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

func TestMeasureFrequencyOffBin(t *testing.T) {
	const rate, frames, hz, start = 44100, 4096, 1004, 17
	path := filepath.Join(t.TempDir(), "off-bin.wav")
	samples := analysisSine(rate, start+frames+1, hz, .5, .125)
	for i := range samples {
		samples[i] += .2 // A DC offset is removed before applying the Hann window.
	}
	samples[0], samples[len(samples)-1] = 2, -2 // Outside the selected frames.
	makeWave(t, path, rate, 2, samples)

	result, err := NewEngine().MeasureFrequencyWAV(t.Context(), FrequencyRequest{
		Path: path, FrequenciesHz: []float64{hz, 2500}, Channels: []int{1, 0},
		StartFrame: start, FrameCount: frames, RemoveMean: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Window != "hann" || !result.RemoveMean || result.HopFrames != frames || len(result.Measurements) != 4 {
		t.Fatal(result)
	}
	for i, m := range result.Measurements {
		wantChannel := 1 - i/2
		wantHz := []float64{hz, 2500}[i%2]
		if m.SampleRate != rate || m.Channel != wantChannel || m.FrequencyHz != wantHz || len(m.Windows) != 1 {
			t.Fatal(m)
		}
		w := m.Windows[0]
		if w.StartFrame != start || w.EndFrame != start+frames || w.ClippedSamples != 0 || w.ReferenceStatus != "missing" || w.Reference != nil || w.SignalToBackgroundDB != nil {
			t.Fatal(w)
		}
		wantAmplitude := []float64{.5, .125}[m.Channel]
		if wantHz != hz {
			wantAmplitude = 0
		}
		checkLevel(t, &w.Amplitude, wantAmplitude, 1e-5)
		if m.MinAmplitude != w.Amplitude || m.MaxAmplitude != w.Amplitude || m.MeanAmplitude != w.Amplitude || m.RelativeAmplitudeRange != 0 {
			t.Fatal(m)
		}
	}
}

func TestMeasureFrequencyDCNyquistAndMean(t *testing.T) {
	path := filepath.Join(t.TempDir(), "alternating.wav")
	makeWave(t, path, 8, 1, []float32{.75, .25, .75, .25, .75, .25, .75, .25})
	e := NewEngine()
	for _, window := range []string{"hann", "rectangular"} {
		req := FrequencyRequest{Path: path, FrequenciesHz: []float64{0, 4}, FrameCount: 8, Window: window}
		result, err := e.MeasureFrequencyWAV(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		checkLevel(t, &result.Measurements[0].MeanAmplitude, .5, 1e-12)
		checkLevel(t, &result.Measurements[1].MeanAmplitude, .25, 1e-12)
		req.RemoveMean = true
		result, err = e.MeasureFrequencyWAV(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		checkLevel(t, &result.Measurements[0].MeanAmplitude, 0, 1e-12)
		checkLevel(t, &result.Measurements[1].MeanAmplitude, .25, 1e-12)
	}
}

func TestMeasureFrequencyQuality(t *testing.T) {
	const rate, frames, hz, signalStart, referenceStart, hop = 8192, 128, 512, 3, 8, 192
	dir := t.TempDir()
	signal, reference := filepath.Join(dir, "signal.wav"), filepath.Join(dir, "background.wav")
	samples := make([]float32, signalStart+hop+frames)
	samples[0] = -1
	copy(samples[signalStart:], analysisSine(rate, frames, hz, .125))
	copy(samples[signalStart+hop:], analysisSine(rate, frames, hz, .25))
	samples[signalStart+hop] = 1 // The first Hann weight is zero, but raw clipping still counts.
	makeWave(t, signal, rate, 1, samples)
	makeWave(t, reference, rate, 1, analysisSine(rate, referenceStart+hop+frames, hz, .125))
	req := FrequencyRequest{
		Path: signal, FrequenciesHz: []float64{hz}, StartFrame: signalStart,
		FrameCount: frames, WindowCount: ptr(2), HopFrames: ptr(int64(hop)),
		ReferencePath: reference, ReferenceStartFrame: referenceStart,
		Thresholds: &FrequencyThresholds{
			MinSignalToBackgroundDB: ptr(5.0), MaxClippedSamples: ptr(int64(0)), MaxRelativeAmplitudeRange: ptr(.6),
		},
	}
	result, err := NewEngine().MeasureFrequencyWAV(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	m := result.Measurements[0]
	checkLevel(t, &m.MinAmplitude, .125, 1e-7)
	checkLevel(t, &m.MaxAmplitude, .25, 1e-7)
	checkLevel(t, &m.MeanAmplitude, .1875, 1e-7)
	checkLevel(t, &m.RelativeAmplitudeRange, 2.0/3, 1e-7)
	lowRatio, clipping := "signal_to_background_below_minimum", "clipped_samples_above_maximum"
	if !slices.Equal(m.QualityReasons, []string{lowRatio, clipping, "relative_amplitude_range_above_maximum"}) {
		t.Fatal(m)
	}
	for i, w := range m.Windows {
		if w.StartFrame != int64(signalStart+i*hop) || w.EndFrame-w.StartFrame != frames || w.ClippedSamples != int64(i) {
			t.Fatal(w)
		}
		if w.ReferenceStatus != "measured" || w.Reference == nil || w.Reference.StartFrame != int64(referenceStart+i*hop) ||
			w.Reference.EndFrame-w.Reference.StartFrame != frames || w.Reference.ClippedSamples != 0 {
			t.Fatal(w)
		}
		checkLevel(t, &w.Reference.Amplitude, .125, 1e-7)
		checkLevel(t, w.SignalToBackgroundDB, float64(i)*20*math.Log10(2), 1e-6)
		if !slices.Equal(w.QualityReasons, []string{[]string{lowRatio, clipping}[i]}) {
			t.Fatal(w)
		}
	}
}

func TestMeasureFrequencyUnavailableRatios(t *testing.T) {
	const rate, frames, hz = 8192, 128, 512
	dir := t.TempDir()
	audible, quiet := filepath.Join(dir, "audible.wav"), filepath.Join(dir, "quiet.wav")
	makeWave(t, audible, rate, 1, analysisSine(rate, frames, hz, .125))
	makeWave(t, quiet, rate, 1, make([]float32, frames))
	e := NewEngine()
	for _, tc := range []struct {
		status, source, reference string
		flagged                   bool
	}{
		{"missing", audible, "", false},
		{"silent", audible, quiet, false},
		{"measured", quiet, audible, true},
	} {
		t.Run(tc.status, func(t *testing.T) {
			result, err := e.MeasureFrequencyWAV(t.Context(), FrequencyRequest{
				Path: tc.source, FrequenciesHz: []float64{hz}, FrameCount: frames, ReferencePath: tc.reference,
				Thresholds: &FrequencyThresholds{MinSignalToBackgroundDB: ptr(0.0)},
			})
			if err != nil {
				t.Fatal(err)
			}
			w := result.Measurements[0].Windows[0]
			if w.ReferenceStatus != tc.status || (w.Reference != nil) != (tc.reference != "") ||
				w.SignalToBackgroundDB != nil || (len(w.QualityReasons) > 0) != tc.flagged {
				t.Fatal(w)
			}
		})
	}
}

func TestMeasureFrequencyValidation(t *testing.T) {
	dir := t.TempDir()
	path, reference := filepath.Join(dir, "source.wav"), filepath.Join(dir, "reference.wav")
	makeWave(t, path, 48000, 8, make([]float32, 8200*8))
	makeWave(t, reference, 44100, 1, make([]float32, 128))
	e := NewEngine()
	valid := FrequencyRequest{Path: path, FrequenciesHz: []float64{1004}, FrameCount: 4096}
	for _, tc := range []struct {
		field  string
		change func(*FrequencyRequest)
	}{
		{"frequencies_hz", func(req *FrequencyRequest) { req.FrequenciesHz = []float64{math.NaN()} }},
		{"frequencies_hz", func(req *FrequencyRequest) { req.FrequenciesHz = []float64{1, 1} }},
		{"Nyquist", func(req *FrequencyRequest) { req.FrequenciesHz = []float64{24001} }},
		{"channels", func(req *FrequencyRequest) { req.Channels = []int{1, 1} }},
		{"frame_count", func(req *FrequencyRequest) { req.FrameCount = 1 }},
		{"frame_count", func(req *FrequencyRequest) { req.FrameCount = MaxFrequencyWindowFrames + 1 }},
		{"window_count", func(req *FrequencyRequest) { req.WindowCount = ptr(0) }},
		{"hop_frames", func(req *FrequencyRequest) { req.HopFrames = ptr(int64(0)) }},
		{"window", func(req *FrequencyRequest) { req.Window = "hamming" }},
		{"WAV frame count", func(req *FrequencyRequest) { req.StartFrame = math.MaxInt64 }},
		{"WAV frame count", func(req *FrequencyRequest) { req.StartFrame = 4105 }},
		{"WAV frame count", func(req *FrequencyRequest) { req.WindowCount, req.HopFrames = ptr(2), ptr(int64(math.MaxInt64)) }},
		{"reference_start_frame", func(req *FrequencyRequest) { req.ReferenceStartFrame = 1 }},
		{"sample rate", func(req *FrequencyRequest) { req.ReferencePath = reference }},
		{"max_clipped_samples", func(req *FrequencyRequest) { req.Thresholds = &FrequencyThresholds{MaxClippedSamples: ptr(int64(-1))} }},
		{"min_signal_to_background_db", func(req *FrequencyRequest) {
			req.Thresholds = &FrequencyThresholds{MinSignalToBackgroundDB: ptr(math.Inf(1))}
		}},
		{"max_relative_amplitude_range", func(req *FrequencyRequest) {
			req.Thresholds = &FrequencyThresholds{MaxRelativeAmplitudeRange: ptr(-1.0)}
		}},
	} {
		req := valid
		tc.change(&req)
		if _, err := e.MeasureFrequencyWAV(t.Context(), req); jobs.NewOutcome(err).ErrorCode != jobs.InvalidJob || !strings.Contains(err.Error(), tc.field) {
			t.Errorf("expected %q error for %+v, got %v", tc.field, req, err)
		}
	}
	for _, tc := range []struct {
		file    string
		message string
	}{
		{"short", "reference windows exceed"},
		{"mono", "outside the reference WAV"},
	} {
		req := valid
		req.ReferencePath = filepath.Join(dir, tc.file+".wav")
		if tc.file == "short" {
			makeWave(t, req.ReferencePath, 48000, 8, make([]float32, 128*8))
		} else {
			makeWave(t, req.ReferencePath, 48000, 1, make([]float32, valid.FrameCount))
		}
		if _, err := e.MeasureFrequencyWAV(t.Context(), req); jobs.NewOutcome(err).ErrorCode != jobs.InvalidJob || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("expected %q error, got %v", tc.message, err)
		}
	}
	req := valid
	req.FrequenciesHz = make([]float64, MaxFrequencyTargets)
	for i := range req.FrequenciesHz {
		req.FrequenciesHz[i] = float64(i)
	}
	req.HopFrames = ptr(int64(1))
	for _, tc := range []struct {
		count, frames int
		message       string
	}{
		{MaxFrequencyWindows, 2, "window results"},
		{8, 8192, "sample evaluations"},
	} {
		req.WindowCount, req.FrameCount = &tc.count, tc.frames
		if _, err := e.MeasureFrequencyWAV(t.Context(), req); jobs.NewOutcome(err).ErrorCode != jobs.InvalidJob || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("expected %q error, got %v", tc.message, err)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := e.MeasureFrequencyWAV(ctx, valid); !errors.Is(err, context.Canceled) {
		t.Fatal("measurement cancellation", err)
	}
}
