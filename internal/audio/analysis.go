package audio

import (
	"context"
	"math"
)

// SampleLevels measures unweighted samples, either in one channel or across
// all channels. The dBFS fields are null when the linear value is zero.
type SampleLevels struct {
	RMS            float64  `json:"rms" jsonschema:"Root mean square in linear full-scale units."`
	RMSDBFS        *float64 `json:"rms_dbfs" jsonschema:"20 log10 of RMS, or null for silence."`
	SamplePeak     float64  `json:"sample_peak" jsonschema:"Maximum absolute sample in linear full-scale units."`
	SamplePeakDBFS *float64 `json:"sample_peak_dbfs" jsonschema:"20 log10 of sample peak, or null for silence."`
	ClippedSamples int64    `json:"clipped_samples" jsonschema:"Count of individual samples with absolute value at least 1."`
}

// Analysis contains whole-file measurements and individual channel levels.
type Analysis struct {
	Frames         int64    `json:"frames"`
	Channels       int      `json:"channels"`
	SampleRate     int      `json:"sample_rate" jsonschema:"Sample rate in Hz."`
	IntegratedLUFS *float64 `json:"integrated_lufs" jsonschema:"Gated K-weighted loudness. Null for silence, no complete 400 ms block above the gate, rates below 8 kHz or unknown multichannel layouts."`
	SampleLevels
	PerChannel []SampleLevels `json:"per_channel" jsonschema:"Measurements in interleaved decoded channel order."`
}

// AnalyzeWAV is the original name for AnalyzeAudio.
func (e *Engine) AnalyzeWAV(ctx context.Context, path string) (Analysis, error) {
	return e.AnalyzeAudio(ctx, path)
}

// AnalyzeAudio measures the samples of a WAV or a supported compressed input.
func (e *Engine) AnalyzeAudio(ctx context.Context, path string) (Analysis, error) {
	var meter *levelMeter
	var out Analysis
	err := e.scanAudio(ctx, path, func(w wave, offset int64, samples []float64) error {
		if offset == 0 {
			meter = newLevelMeter(w)
		}
		addLevels(meter, samples)
		if meter.frames == w.frames() {
			out = meter.result()
		}
		return nil
	})
	if err != nil {
		return Analysis{}, err
	}
	return out, nil
}

type sampleStats struct {
	squares float64
	peak    float64
	clipped int64
}

func (s sampleStats) levels(count int64) SampleLevels {
	rms := math.Sqrt(s.squares / float64(count))
	return SampleLevels{
		RMS: rms, RMSDBFS: linearDBFS(rms),
		SamplePeak: s.peak, SamplePeakDBFS: linearDBFS(s.peak), ClippedSamples: s.clipped,
	}
}

func linearDBFS(x float64) *float64 {
	if x == 0 {
		return nil
	}
	db := 20 * math.Log10(x)
	return &db
}

type levelMeter struct {
	rate     int
	frames   int64
	stats    []sampleStats
	loudness *loudnessMeter
}

func newSampleMeter(w wave) *levelMeter {
	return &levelMeter{rate: w.rate, stats: make([]sampleStats, w.channels)}
}

func newLevelMeter(w wave) *levelMeter {
	m := newSampleMeter(w)
	m.loudness = newLoudnessMeter(w)
	return m
}

// add accepts complete, finite, interleaved frames from the render pipeline.
func (m *levelMeter) add(samples []float32) {
	addLevels(m, samples)
}

func addLevels[T float32 | float64](m *levelMeter, samples []T) {
	for len(samples) != 0 {
		var power float64
		for i := range m.stats {
			s := &m.stats[i]
			x := float64(samples[i])
			s.squares += x * x
			s.peak = max(s.peak, math.Abs(x))
			if math.Abs(x) >= 1 {
				s.clipped++
			}
			if m.loudness != nil {
				power += m.loudness.channels[i].power(x)
			}
		}
		m.frames++
		if m.loudness != nil {
			m.loudness.addFrame(m.frames, power)
		}
		samples = samples[len(m.stats):]
	}
}

func (m *levelMeter) result() Analysis {
	out := Analysis{
		Frames: m.frames, Channels: len(m.stats), SampleRate: m.rate,
		PerChannel: make([]SampleLevels, len(m.stats)),
	}
	var all sampleStats
	for i, s := range m.stats {
		out.PerChannel[i] = s.levels(m.frames)
		all.squares += s.squares
		all.peak = max(all.peak, s.peak)
		all.clipped += s.clipped
	}
	out.SampleLevels = all.levels(m.frames * int64(len(m.stats)))
	if m.loudness != nil {
		out.IntegratedLUFS = m.loudness.integrated()
	}
	return out
}
