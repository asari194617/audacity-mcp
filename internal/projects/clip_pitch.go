package projects

import (
	"errors"
	"math"
)

const (
	MinPitchSemitones = -12
	MaxPitchSemitones = 12
	MinTempoRatio     = 0.5
	MaxTempoRatio     = 2.0
)

// ClipPitchEdit changes non-destructive Audacity clip playback properties.
// The chronological index is resolved after earlier edits in the same job.
type ClipPitchEdit struct {
	Index          *int     `json:"index" jsonschema:"Zero-based chronological clip index in the audio track after previous edits."`
	PitchSemitones *float64 `json:"pitch_semitones,omitempty" jsonschema:"Absolute pitch shift in semitones, rounded to the nearest cent; -12 to 12."`
	TempoRatio     *float64 `json:"tempo_ratio,omitempty" jsonschema:"Relative pitch-preserving playback rate multiplier from 0.5 to 2."`
	SpeedRatio     *float64 `json:"speed_ratio,omitempty" jsonschema:"Relative playback rate multiplier from 0.5 to 2 that also changes pitch; exclusive with pitch_semitones and tempo_ratio."`
}

func (edit ClipPitchEdit) validate() error {
	if edit.Index == nil || *edit.Index < 0 || *edit.Index > math.MaxInt32 {
		return errors.New("clip_pitch requires a nonnegative integer index")
	}
	if edit.PitchSemitones == nil && edit.TempoRatio == nil && edit.SpeedRatio == nil {
		return errors.New("clip_pitch requires at least one pitch or playback rate setting")
	}
	if edit.SpeedRatio != nil && (edit.PitchSemitones != nil || edit.TempoRatio != nil) {
		return errors.New("speed_ratio cannot be combined with pitch_semitones or tempo_ratio")
	}
	if !between(edit.PitchSemitones, MinPitchSemitones, MaxPitchSemitones) || !between(edit.TempoRatio, MinTempoRatio, MaxTempoRatio) || !between(edit.SpeedRatio, MinTempoRatio, MaxTempoRatio) {
		return errors.New("clip_pitch pitch_semitones must be between -12 and 12 and rate ratios between 0.5 and 2")
	}
	return nil
}

func containsClipPitchEdit(edits []workerEdit) bool {
	for _, edit := range edits {
		if edit.ClipPitch != nil {
			return true
		}
	}
	return false
}
