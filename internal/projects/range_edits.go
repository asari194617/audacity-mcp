package projects

import (
	"errors"
	"math"

	"github.com/asari194617/audacity-tools/internal/timeline"
)

// RangeEdit applies an operation to the selected audio track and optionally
// additional audio tracks. Ripple operations can also synchronize labels.
type RangeEdit struct {
	timeline.Edit
	AdditionalTracks []int  `json:"additional_tracks,omitempty" jsonschema:"Additional audio track indices to edit in sync. All selected tracks must have the same sample rate."`
	SourceTrack      *int   `json:"source_track,omitempty" jsonschema:"Optional source audio track index for copy_from_range. Its rate and channel count must match each target."`
	SyncLabelTracks  []*int `json:"sync_label_tracks,omitempty" jsonschema:"Distinct zero-based indices among label tracks to move with delete, insert_silence, copy_from_range or cut_and_paste. Omit to keep labels at their current times."`
}

func canSyncLabelTracks(kind string) bool {
	switch kind {
	case timeline.Delete, timeline.InsertSilence, timeline.CopyFromRange, timeline.CutAndPaste:
		return true
	default:
		return false
	}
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
	if len(op.SyncLabelTracks) > MaxEdits {
		return errors.New("too many synchronized label tracks")
	}
	if len(op.SyncLabelTracks) != 0 && !canSyncLabelTracks(op.Type) {
		return errors.New("sync_label_tracks requires a ripple deletion or insertion")
	}
	clear(seen)
	for _, index := range op.SyncLabelTracks {
		if index == nil || *index < 0 || *index > math.MaxInt32 || seen[*index] {
			return errors.New("sync_label_tracks must contain distinct nonnegative label track indices")
		}
		seen[*index] = true
	}
	return nil
}

func (request workerRequest) requiresRangeEditLabelSync() bool {
	for _, edits := range [][]workerEdit{request.Edits, request.PreflightEdits} {
		for _, edit := range edits {
			if edit.RangeEdit != nil && len(edit.RangeEdit.SyncLabelTracks) > 0 {
				return true
			}
		}
	}
	return false
}
