// Package timeline defines the common range edit parameters for headless jobs.
package timeline

import (
	"errors"
	"fmt"
	"math"
)

const (
	MaxEdits      = 128
	MaxFrames     = int64(1 << 32)
	Delete        = "delete"
	SplitDelete   = "split_delete"
	Silence       = "silence"
	InsertSilence = "insert_silence"
	CopyFromRange = "copy_from_range"
	CutAndPaste   = "cut_and_paste"
)

// Edit describes a half-open region on the current timeline. Every operation
// uses seconds rounded to frames; each edit sees the result of its predecessor.
type Edit struct {
	Type            string   `json:"type" jsonschema:"delete, split_delete, silence, insert_silence, copy_from_range, or cut_and_paste."`
	StartSeconds    *float64 `json:"start_seconds,omitempty" jsonschema:"Inclusive source range start in seconds."`
	EndSeconds      *float64 `json:"end_seconds,omitempty" jsonschema:"Exclusive source range end in seconds."`
	AtSeconds       *float64 `json:"at_seconds,omitempty" jsonschema:"Insertion point in seconds. For cut_and_paste, measured after removing the source region."`
	DurationSeconds *float64 `json:"duration_seconds,omitempty" jsonschema:"Duration in seconds (insert_silence only)."`
}

func Types() []string {
	return []string{Delete, SplitDelete, Silence, InsertSilence, CopyFromRange, CutAndPaste}
}

func (e Edit) Validate() error {
	switch e.Type {
	case Delete, SplitDelete, Silence:
		if e.StartSeconds == nil || e.EndSeconds == nil || e.AtSeconds != nil || e.DurationSeconds != nil {
			return fmt.Errorf("%s requires only start_seconds and end_seconds", e.Type)
		}
	case InsertSilence:
		if e.AtSeconds == nil || e.DurationSeconds == nil || e.StartSeconds != nil || e.EndSeconds != nil {
			return errors.New("insert_silence requires only at_seconds and duration_seconds")
		}
	case CopyFromRange, CutAndPaste:
		if e.StartSeconds == nil || e.EndSeconds == nil || e.AtSeconds == nil || e.DurationSeconds != nil {
			return fmt.Errorf("%s requires start_seconds, end_seconds and at_seconds", e.Type)
		}
	default:
		return errors.New("unknown range edit type")
	}
	for _, value := range []*float64{e.StartSeconds, e.EndSeconds, e.AtSeconds, e.DurationSeconds} {
		if value != nil && (math.IsNaN(*value) || math.IsInf(*value, 0) || *value < 0) {
			return errors.New("range edit times must be finite and nonnegative")
		}
	}
	if e.StartSeconds != nil && *e.StartSeconds >= *e.EndSeconds {
		return errors.New("range start must precede end")
	}
	if e.DurationSeconds != nil && *e.DurationSeconds <= 0 {
		return errors.New("insertion duration must be positive")
	}
	return nil
}

type FrameEdit struct {
	Start, End, At, Duration int64
}

func (e Edit) Resolve(rate int, frames int64) (FrameEdit, error) {
	var result FrameEdit
	if err := e.Validate(); err != nil {
		return result, err
	}
	frame := func(seconds float64, bound int64) (int64, error) {
		if seconds > float64(bound)/float64(rate) {
			return 0, errors.New("range edit time exceeds the current timeline")
		}
		return int64(math.Round(seconds * float64(rate))), nil
	}
	if e.StartSeconds != nil {
		var err error
		result.Start, err = frame(*e.StartSeconds, frames)
		if err != nil {
			return result, err
		}
		result.End, err = frame(*e.EndSeconds, frames)
		if err != nil {
			return result, err
		}
		result.Duration = result.End - result.Start
		if result.Duration <= 0 {
			return result, errors.New("range must be at least one frame after rounding")
		}
	}
	if e.DurationSeconds != nil {
		var err error
		result.Duration, err = frame(*e.DurationSeconds, MaxFrames)
		if err != nil || result.Duration <= 0 {
			return result, errors.New("insertion duration must round to at least one frame and fit the timeline limit")
		}
	}
	if e.AtSeconds != nil {
		bound := frames
		if e.Type == CutAndPaste {
			bound -= result.Duration
		}
		var err error
		result.At, err = frame(*e.AtSeconds, bound)
		if err != nil {
			return result, err
		}
	}
	if (e.Type == InsertSilence || e.Type == CopyFromRange) && result.Duration > MaxFrames-frames {
		return result, errors.New("range edit would exceed the timeline length limit")
	}
	return result, nil
}
