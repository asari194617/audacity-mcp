package projects

import (
	"errors"
	"math"

	"github.com/asari194617/audacity-tools/internal/timeline"
)

// RangeEdit applies an operation to the selected audio track and optionally
// additional tracks. Copy can take the region from a different source track.
type RangeEdit struct {
	timeline.Edit
	AdditionalTracks []int `json:"additional_tracks,omitempty" jsonschema:"Additional audio track indices to edit in sync. All selected tracks must have the same sample rate."`
	SourceTrack      *int  `json:"source_track,omitempty" jsonschema:"Optional source audio track index for copy_from_range. Its rate and channel count must match each target."`
}

func validateRangeEdit(track *int, op *RangeEdit) error {
	if err := op.Edit.Validate(); err != nil {
		return err
	}
	if track == nil || *track < 0 || *track > math.MaxInt32 {
		return errors.New("range_edit requires a valid track index")
	}
	if len(op.AdditionalTracks) >= MaxEdits {
		return errors.New("too many synchronized tracks")
	}
	seen := map[int]bool{*track: true}
	for _, index := range op.AdditionalTracks {
		if index < 0 || index > math.MaxInt32 || seen[index] {
			return errors.New("additional_tracks must contain distinct nonnegative indices different from track")
		}
		seen[index] = true
	}
	if op.SourceTrack != nil && (op.Type != timeline.CopyFromRange || *op.SourceTrack < 0 || *op.SourceTrack > math.MaxInt32) {
		return errors.New("source_track is only accepted by copy_from_range and must be a nonnegative index")
	}
	return nil
}
