package projects

import (
	"errors"
	"math"
)

func validateTrackEdit(edit Edit) error {
	indexed := 0
	if edit.Delete {
		indexed++
	}
	if edit.Duplicate {
		indexed++
	}
	if edit.MoveTo != nil {
		indexed++
		if *edit.MoveTo < 0 || *edit.MoveTo > math.MaxInt32 {
			return errors.New("move_to must be a nonnegative track index")
		}
	}
	properties := edit.Name != nil || edit.GainDB != nil || edit.Pan != nil ||
		edit.Mute != nil || edit.SplitAtSeconds != nil || edit.Solo != nil || edit.ClipEdit != nil || edit.ClipPitch != nil || edit.EnvelopeEdit != nil
	if edit.CreateChannels != nil {
		if *edit.CreateChannels < 1 || *edit.CreateChannels > 2 {
			return errors.New("create_channels must be 1 or 2")
		}
		if edit.Track != nil || indexed != 0 || edit.SplitAtSeconds != nil || edit.ClipEdit != nil || edit.ClipPitch != nil || edit.EnvelopeEdit != nil {
			return errors.New("create_channels requires no track index and only optional track properties")
		}
		return nil
	}
	if edit.Track == nil || *edit.Track < 0 || *edit.Track > math.MaxInt32 || (indexed == 0 && !properties) {
		return errors.New("each edit requires a nonnegative track index and at least one operation")
	}
	if indexed > 1 || (indexed != 0 && properties) {
		return errors.New("delete, duplicate and move_to require separate edits")
	}
	return nil
}

func requiresTrackEdits(edits []workerEdit) bool {
	for _, edit := range edits {
		if edit.CreateChannels != nil || edit.Delete || edit.Duplicate || edit.MoveTo != nil || edit.Solo != nil {
			return true
		}
	}
	return false
}
