package audio

import (
	"errors"
	"math"
)

// Preview selects an interval relative to the start of the trimmed clip.
type Preview struct {
	StartSeconds *float64 `json:"start_seconds,omitempty"`
	EndSeconds   *float64 `json:"end_seconds,omitempty"`
}

type PreviewResult struct {
	StartFrame int64 `json:"start_frame" jsonschema:"First included frame, counting from zero on the trimmed and range-edited timeline."`
	EndFrame   int64 `json:"end_frame" jsonschema:"First excluded frame on the trimmed and range-edited timeline."`
}

func previewRange(rate int, frames int64, preview *Preview) (int64, int64, error) {
	if preview == nil {
		return 0, frames, nil
	}
	if preview.StartSeconds == nil || preview.EndSeconds == nil {
		return 0, 0, errors.New("preview requires start_seconds and end_seconds")
	}
	start, end := *preview.StartSeconds, *preview.EndSeconds
	duration := float64(frames) / float64(rate)
	if !finite(start) || !finite(end) || start < 0 || start > duration || end < 0 || end > duration {
		return 0, 0, errors.New("preview bounds must be finite and within the trimmed clip")
	}
	first, last := int64(math.Round(start*float64(rate))), int64(math.Round(end*float64(rate)))
	if first >= last {
		return 0, 0, errors.New("preview start must precede end by at least one frame")
	}
	return first, last, nil
}
