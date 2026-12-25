package audio

import (
	"context"
	"errors"
	"math"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

const (
	DefaultSilenceThresholdDBFS   = -40
	DefaultSilenceDurationSeconds = 0.5
	maxSilenceIntervals           = 256
)

type SilenceRequest struct {
	Path               string   `json:"path" jsonschema:"Absolute path to an existing WAV or supported compressed audio file."`
	ThresholdDBFS      *float64 `json:"threshold_dbfs,omitempty" jsonschema:"Peak threshold in dBFS, at most 0 (default -40). Every channel must be at or below this level."`
	MinDurationSeconds *float64 `json:"min_duration_seconds,omitempty" jsonschema:"Positive minimum pause length in seconds, rounded up to whole frames (default 0.5)."`
}

type SilenceInterval struct {
	StartFrame   int64   `json:"start_frame" jsonschema:"First silent frame, indexed from zero."`
	EndFrame     int64   `json:"end_frame" jsonschema:"Exclusive end frame, possibly the file's frame count."`
	StartSeconds float64 `json:"start_seconds"`
	EndSeconds   float64 `json:"end_seconds"`
}

type SilenceResult struct {
	Frames             int64             `json:"frames"`
	SampleRate         int               `json:"sample_rate"`
	ThresholdDBFS      float64           `json:"threshold_dbfs"`
	MinDurationSeconds float64           `json:"min_duration_seconds"`
	Intervals          []SilenceInterval `json:"intervals" jsonschema:"Up to the first 256 qualifying pauses in chronological order."`
	TotalIntervals     int               `json:"total_intervals" jsonschema:"Number of qualifying pauses in the whole file."`
	Truncated          bool              `json:"truncated" jsonschema:"True if additional pauses were omitted."`
}

// DetectSilence finds contiguous quiet frames without modifying the source.
func (e *Engine) DetectSilence(ctx context.Context, req SilenceRequest) (SilenceResult, error) {
	result := SilenceResult{
		ThresholdDBFS:      DefaultSilenceThresholdDBFS,
		MinDurationSeconds: DefaultSilenceDurationSeconds,
		Intervals:          []SilenceInterval{},
	}
	if req.ThresholdDBFS != nil {
		result.ThresholdDBFS = *req.ThresholdDBFS
	}
	if req.MinDurationSeconds != nil {
		result.MinDurationSeconds = *req.MinDurationSeconds
	}
	if !finite(result.ThresholdDBFS) || result.ThresholdDBFS > 0 {
		return SilenceResult{}, jobs.WithCode(jobs.InvalidJob, errors.New("threshold_dbfs must be finite and at most 0"))
	}
	if !finite(result.MinDurationSeconds) || result.MinDurationSeconds <= 0 {
		return SilenceResult{}, jobs.WithCode(jobs.InvalidJob, errors.New("min_duration_seconds must be finite and positive"))
	}

	limit := math.Pow(10, result.ThresholdDBFS/20)
	// A run starts just after the last loud frame, even across block boundaries.
	var start int64
	err := e.scanAudio(ctx, req.Path, func(w wave, offset int64, samples []float64) error {
		result.Frames, result.SampleRate = w.frames(), w.rate
		for len(samples) > 0 {
			for _, sample := range samples[:w.channels] {
				if math.Abs(sample) > limit {
					result.recordSilence(start, offset)
					start = offset + 1
					break
				}
			}
			samples = samples[w.channels:]
			offset++
		}
		return nil
	})
	if err != nil {
		return SilenceResult{}, err
	}
	result.recordSilence(start, result.Frames)
	return result, nil
}

func (r *SilenceResult) recordSilence(start, end int64) {
	// Compare in seconds to avoid rounding a whole-frame minimum up by an
	// extra frame when multiplying by the sample rate (e.g. 0.07 * 100).
	rate := float64(r.SampleRate)
	if start == end || float64(end-start)/rate < r.MinDurationSeconds {
		return
	}
	r.TotalIntervals++
	if len(r.Intervals) == maxSilenceIntervals {
		r.Truncated = true
		return
	}
	r.Intervals = append(r.Intervals, SilenceInterval{
		StartFrame: start, EndFrame: end,
		StartSeconds: float64(start) / rate, EndSeconds: float64(end) / rate,
	})
}
