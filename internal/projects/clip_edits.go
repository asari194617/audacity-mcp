package projects

import (
	"errors"
	"math"
)

const MaxClipGroupMembers = 128

// ClipReference addresses the current ordered clips of an audio track.
type ClipReference struct {
	Track *int `json:"track" jsonschema:"Zero-based current audio track index."`
	Index *int `json:"index" jsonschema:"Zero-based current clip index in play-start order."`
}

// ClipEdit applies one operation addressed by the clip's current index.
type ClipEdit struct {
	Operation        string          `json:"operation" jsonschema:"One of move, trim, duplicate, join, delete, group, or ungroup."`
	Index            *int            `json:"index" jsonschema:"Zero-based clip index in the selected audio track's current play-start order."`
	DestinationTrack *int            `json:"destination_track,omitempty" jsonschema:"Destination audio track index for move or duplicate; defaults to the source track."`
	StartSeconds     *float64        `json:"start_seconds,omitempty" jsonschema:"New play start for move or duplicate, or left play boundary for trim, in project seconds."`
	EndSeconds       *float64        `json:"end_seconds,omitempty" jsonschema:"New right play boundary for trim in project seconds."`
	LastIndex        *int            `json:"last_index,omitempty" jsonschema:"Last clip index inclusive for join (must exceed index)."`
	Overlap          string          `json:"overlap,omitempty" jsonschema:"Overlap policy for move or duplicate: reject (default) or replace."`
	Members          []ClipReference `json:"members,omitempty" jsonschema:"Additional current clip references for group; the selected clip is included automatically."`
}

func validClipIndex(index *int) bool {
	return index != nil && *index >= 0 && *index <= math.MaxInt32
}

func validateClipEdit(edit *ClipEdit) error {
	if edit == nil {
		return nil
	}
	if !validClipIndex(edit.Index) ||
		(edit.DestinationTrack != nil && !validClipIndex(edit.DestinationTrack)) ||
		(edit.LastIndex != nil && !validClipIndex(edit.LastIndex)) ||
		!between(edit.StartSeconds, 0, math.MaxFloat64) || !between(edit.EndSeconds, 0, math.MaxFloat64) {
		return errors.New("clip_edit requires valid nonnegative clip indices and finite nonnegative times")
	}
	invalid := errors.New("clip_edit has invalid fields for the selected operation")
	plain := edit.DestinationTrack == nil && edit.Overlap == ""
	noRange := edit.StartSeconds == nil && edit.EndSeconds == nil
	noJoinOrGroup := edit.LastIndex == nil && len(edit.Members) == 0
	switch edit.Operation {
	case "move", "duplicate":
		if edit.StartSeconds == nil || edit.EndSeconds != nil || !noJoinOrGroup ||
			(edit.Overlap != "" && edit.Overlap != "reject" && edit.Overlap != "replace") {
			return invalid
		}
	case "trim":
		if !plain || noRange || !noJoinOrGroup ||
			(edit.StartSeconds != nil && edit.EndSeconds != nil && *edit.StartSeconds >= *edit.EndSeconds) {
			return invalid
		}
	case "join":
		if !plain || !noRange || len(edit.Members) != 0 || edit.LastIndex == nil || *edit.LastIndex <= *edit.Index {
			return invalid
		}
	case "delete", "ungroup":
		if !plain || !noRange || !noJoinOrGroup {
			return invalid
		}
	case "group":
		if !plain || !noRange || edit.LastIndex != nil || len(edit.Members) < 1 || len(edit.Members) >= MaxClipGroupMembers {
			return invalid
		}
		for _, member := range edit.Members {
			if !validClipIndex(member.Track) || !validClipIndex(member.Index) {
				return invalid
			}
		}
	default:
		return errors.New("unsupported clip_edit operation")
	}
	return nil
}

func (request workerRequest) requiresClipEdits() bool {
	if request.IncludeClipDetails {
		return true
	}
	for _, edits := range [][]workerEdit{request.Edits, request.PreflightEdits} {
		for _, edit := range edits {
			if edit.ClipEdit != nil {
				return true
			}
		}
	}
	return false
}
