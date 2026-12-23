package audio

import (
	"errors"
	"fmt"
	"math"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

const (
	NormalizePeak = "peak"
	NormalizeLUFS = "lufs"
	MinPeakDBFS   = -120
	MinTargetLUFS = -70
)

// Normalization adjusts the trimmed, processed clip with one gain for all channels.
type Normalization struct {
	Mode            string   `json:"mode,omitempty"`
	Target          *float64 `json:"target,omitempty"`
	PeakCeilingDBFS *float64 `json:"peak_ceiling_dbfs,omitempty"`
}

type NormalizationResult struct {
	Mode            string   `json:"mode" jsonschema:"Level unit is dBFS for peak and LUFS for lufs."`
	Target          float64  `json:"target"`
	PeakCeilingDBFS float64  `json:"peak_ceiling_dbfs"`
	InputLevel      *float64 `json:"input_level" jsonschema:"Level of the edited clip after effects, or null for silence."`
	AppliedGainDB   float64  `json:"applied_gain_db" jsonschema:"Common gain applied to all channels in dB."`
	CeilingLimited  bool     `json:"ceiling_limited" jsonschema:"The requested gain would have exceeded the sample peak ceiling."`
	Silent          bool     `json:"silent" jsonschema:"All samples after trimming and effects were zero. No gain was applied."`
	AchievedLevel   *float64 `json:"achieved_level" jsonschema:"Measured output level in the selected unit, or null when unavailable."`
	SamplePeakDBFS  *float64 `json:"sample_peak_dbfs" jsonschema:"Measured sample peak of the output in dBFS, or null for silence."`
}

func validateNormalization(n *Normalization) error {
	if n == nil {
		return nil
	}
	var minimum int
	switch n.Mode {
	case NormalizePeak:
		minimum = MinPeakDBFS
	case NormalizeLUFS:
		minimum = MinTargetLUFS
	default:
		return errors.New("normalization mode must be peak or lufs")
	}
	if n.Target == nil || !finite(*n.Target) || *n.Target < float64(minimum) || *n.Target > 0 {
		return fmt.Errorf("%s normalization requires a target between %d and 0", n.Mode, minimum)
	}
	if ceiling := n.PeakCeilingDBFS; ceiling != nil && (!finite(*ceiling) || *ceiling < MinPeakDBFS || *ceiling > 0) {
		return fmt.Errorf("normalization peak_ceiling_dbfs must be between %d and 0", MinPeakDBFS)
	}
	return nil
}

type normalizer struct {
	report    NormalizationResult
	inputPeak float64
	gain      float64
	output    *levelMeter
}

func (n *Normalization) meter(w wave) *levelMeter {
	if n.Mode == NormalizePeak {
		return newSampleMeter(w)
	}
	return newLevelMeter(w)
}

func (n *Normalization) plan(w wave, before Analysis) (*normalizer, error) {
	r := NormalizationResult{Mode: n.Mode, Target: *n.Target, Silent: before.SamplePeak == 0}
	if n.PeakCeilingDBFS != nil {
		r.PeakCeilingDBFS = *n.PeakCeilingDBFS
	}
	r.InputLevel = before.SamplePeakDBFS
	if n.Mode == NormalizeLUFS {
		r.InputLevel = before.IntegratedLUFS
	}
	gain := 1.0
	if !r.Silent {
		if r.InputLevel == nil {
			return nil, jobs.WithCode(jobs.InvalidJob, errors.New("integrated loudness is unavailable for the processed clip (try peak normalization)"))
		}
		wantedDB := r.Target - *r.InputLevel
		r.CeilingLimited = wantedDB > r.PeakCeilingDBFS-*before.SamplePeakDBFS

		// Round the ceiling down to a representable float WAV sample. Limit
		// the common gain, never individual samples, even at this boundary.
		ceiling := math.Pow(10, r.PeakCeilingDBFS/20)
		limit := float32(ceiling)
		if float64(limit) > ceiling {
			limit = math.Nextafter32(limit, 0)
		}
		gain = min(math.Pow(10, wantedDB/20), float64(limit)/before.SamplePeak)
		r.AppliedGainDB = 20 * math.Log10(gain)
	}
	return &normalizer{report: r, inputPeak: before.SamplePeak, gain: gain, output: n.meter(w)}, nil
}

func (n *normalizer) apply(samples []float32) error {
	for i, sample := range samples {
		// The same open file can still be modified in place between passes.
		if math.Abs(float64(sample)) > n.inputPeak {
			return errors.New("processed peak changed during normalization")
		}
		samples[i] = float32(float64(sample) * n.gain)
	}
	n.output.add(samples)
	return nil
}

func (n *normalizer) result() *NormalizationResult {
	if n == nil {
		return nil
	}
	after := n.output.result()
	n.report.AchievedLevel = after.SamplePeakDBFS
	if n.report.Mode == NormalizeLUFS {
		n.report.AchievedLevel = after.IntegratedLUFS
	}
	n.report.SamplePeakDBFS = after.SamplePeakDBFS
	return &n.report
}
