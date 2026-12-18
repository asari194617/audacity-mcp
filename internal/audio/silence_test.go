package audio

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDetectSilenceAcrossBlocks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pauses.wav")
	samples := make([]float32, 4108)
	for i := range samples {
		samples[i] = 0.25
	}
	clear(samples[:3])
	clear(samples[5:7])       // Shorter than the 2.5-frame minimum.
	clear(samples[4094:4098]) // Neither half alone qualifies.
	clear(samples[4105:])
	makeWave(t, path, 1000, 1, samples)
	got, err := NewEngine().DetectSilence(t.Context(), SilenceRequest{
		Path: path, MinDurationSeconds: ptr(0.0025),
	})
	want := SilenceResult{
		Frames: 4108, SampleRate: 1000, ThresholdDBFS: -40, MinDurationSeconds: 0.0025,
		Intervals: []SilenceInterval{
			{StartFrame: 0, EndFrame: 3, StartSeconds: 0, EndSeconds: 0.003},
			{StartFrame: 4094, EndFrame: 4098, StartSeconds: 4.094, EndSeconds: 4.098},
			{StartFrame: 4105, EndFrame: 4108, StartSeconds: 4.105, EndSeconds: 4.108},
		},
		TotalIntervals: 3,
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("DetectSilence = %+v, %v, want %+v", got, err, want)
	}
}

func TestDetectSilenceLevelsAndDuration(t *testing.T) {
	for _, tc := range []struct {
		name     string
		channels int
		samples  []float32
		request  SilenceRequest
		want     []SilenceInterval
	}{
		{"all silent at default minimum", 1, make([]float32, 50), SilenceRequest{},
			[]SilenceInterval{{EndFrame: 50, EndSeconds: 0.5}}},
		{"either channel interrupts silence", 2, []float32{0, -0.011, 0, -0.009, 0.009, 0, 0.011, 0},
			SilenceRequest{MinDurationSeconds: ptr(0.01)},
			[]SilenceInterval{{StartFrame: 1, EndFrame: 3, StartSeconds: 0.01, EndSeconds: 0.03}}},
		{"equality at full scale", 1, []float32{-1, 1, -1.01},
			SilenceRequest{ThresholdDBFS: ptr(0.), MinDurationSeconds: ptr(0.02)},
			[]SilenceInterval{{EndFrame: 2, EndSeconds: 0.02}}},
		{"whole-frame minimum", 1, make([]float32, 7), SilenceRequest{MinDurationSeconds: ptr(0.07)},
			[]SilenceInterval{{EndFrame: 7, EndSeconds: 0.07}}},
		{"no matches", 1, []float32{0.5, -0.5}, SilenceRequest{MinDurationSeconds: ptr(0.01)}, []SilenceInterval{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.request.Path = filepath.Join(t.TempDir(), "source.wav")
			makeWave(t, tc.request.Path, 100, tc.channels, tc.samples)
			got, err := NewEngine().DetectSilence(t.Context(), tc.request)
			if err != nil || !reflect.DeepEqual(got.Intervals, tc.want) || got.Truncated || got.TotalIntervals != len(tc.want) {
				t.Fatalf("DetectSilence = %+v, %v, want intervals %+v", got, err, tc.want)
			}
		})
	}
}

func TestDetectSilenceTruncation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "many.wav")
	req := SilenceRequest{Path: path, MinDurationSeconds: ptr(0.001)}
	engine := NewEngine()
	for _, count := range []int{256, 2051} {
		samples := make([]float32, 2*count-1)
		for i := 1; i < len(samples); i += 2 {
			samples[i] = 1
		}
		makeWave(t, path, 1000, 1, samples)
		got, err := engine.DetectSilence(t.Context(), req)
		if err != nil || got.TotalIntervals != count || len(got.Intervals) != 256 || got.Truncated != (count > 256) {
			t.Fatalf("for %d pauses returned %d of %d, truncated %t, error %v", count, len(got.Intervals), got.TotalIntervals, got.Truncated, err)
		}
		for i, interval := range got.Intervals {
			if interval.StartFrame != int64(2*i) || interval.EndFrame != int64(2*i+1) {
				t.Fatalf("pause %d = %+v", i, interval)
			}
		}
	}
}

func TestDetectSilenceRejectsInvalidParameters(t *testing.T) {
	for _, req := range []SilenceRequest{
		{ThresholdDBFS: ptr(1.)}, {ThresholdDBFS: ptr(math.NaN())}, {ThresholdDBFS: ptr(math.Inf(-1))},
		{MinDurationSeconds: ptr(0.)}, {MinDurationSeconds: ptr(-1.)}, {MinDurationSeconds: ptr(math.Inf(1))},
	} {
		if _, err := NewEngine().DetectSilence(t.Context(), req); err == nil || !strings.Contains(err.Error(), "finite") {
			t.Errorf("invalid request %+v returned %v", req, err)
		}
	}
}

func TestDetectSilenceHonorsCancellationAndTimeout(t *testing.T) {
	req := SilenceRequest{Path: filepath.Join(t.TempDir(), "source.wav")}
	makeWave(t, req.Path, 8000, 1, make([]float32, 8000))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := NewEngine().DetectSilence(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled scan returned %v", err)
	}
	if _, err := NewEngineWithJobTimeout(time.Nanosecond).DetectSilence(t.Context(), req); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired scan returned %v", err)
	}
}
