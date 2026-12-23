package projects

import (
	"errors"
	"math"
	"slices"
)

const (
	MinEnvelopeGain = 1e-7
	MaxEnvelopeGain = 4.0
)

// EnvelopeEdit addresses an explicit control point by its time relative to the
// untrimmed clip sequence, including any hidden audio.
type EnvelopeEdit struct {
	ClipIndex     *int     `json:"clip_index" jsonschema:"Zero-based clip index in current chronological order."`
	Operation     string   `json:"operation" jsonschema:"set adds or updates a point, remove deletes it, move changes its time."`
	TimeSeconds   *float64 `json:"time_seconds" jsonschema:"Sequence-local point time in seconds."`
	GainLinear    *float64 `json:"gain_linear,omitempty" jsonschema:"Linear amplitude multiplier, required for set."`
	ToTimeSeconds *float64 `json:"to_time_seconds,omitempty" jsonschema:"New sequence-local point time, required for move."`
}

type EnvelopePoint struct {
	TimeSeconds float64 `json:"time_seconds"`
	GainLinear  float64 `json:"gain_linear"`
}

func validateEnvelopeEdit(edit *EnvelopeEdit) error {
	if edit == nil {
		return nil
	}
	if edit.ClipIndex == nil || *edit.ClipIndex < 0 || *edit.ClipIndex > math.MaxInt32 ||
		edit.TimeSeconds == nil || !between(edit.TimeSeconds, 0, math.MaxFloat64) {
		return errors.New("envelope_edit requires a nonnegative clip_index and finite time_seconds")
	}
	switch edit.Operation {
	case "set":
		if edit.GainLinear != nil && between(edit.GainLinear, MinEnvelopeGain, MaxEnvelopeGain) && edit.ToTimeSeconds == nil {
			return nil
		}
	case "remove":
		if edit.GainLinear == nil && edit.ToTimeSeconds == nil {
			return nil
		}
	case "move":
		if edit.GainLinear == nil && edit.ToTimeSeconds != nil && between(edit.ToTimeSeconds, 0, math.MaxFloat64) {
			return nil
		}
	}
	return errors.New("invalid envelope_edit operation or parameters")
}

func (request workerRequest) requiresEnvelopeSupport() bool {
	containsEnvelope := func(edit workerEdit) bool { return edit.EnvelopeEdit != nil }
	return request.IncludeEnvelopes || slices.ContainsFunc(request.Edits, containsEnvelope) ||
		slices.ContainsFunc(request.PreflightEdits, containsEnvelope)
}
