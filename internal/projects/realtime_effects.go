package projects

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// RealtimeEffectEdit edits one effect on the selected track or master chain.
// Indices refer to the chain immediately before this edit.
type RealtimeEffectEdit struct {
	Action     string            `json:"action" jsonschema:"add, remove, move, enable, configure or chain_enable."`
	Master     bool              `json:"master,omitempty" jsonschema:"Edit the master chain instead of a track. Omit track for master edits."`
	EffectID   string            `json:"effect_id,omitempty" jsonschema:"Native effect ID, required for add; optional guard for index-based edits."`
	Index      *int              `json:"index,omitempty" jsonschema:"Zero-based index in the current effect chain."`
	ToIndex    *int              `json:"to_index,omitempty" jsonschema:"Final index when moving an effect."`
	Enabled    *bool             `json:"enabled,omitempty" jsonschema:"Effect or chain enable state, including explicit false."`
	Parameters map[string]string `json:"parameters,omitempty" jsonschema:"Native Audacity parameter names and string values. Omitted names retain their current settings."`
}

type RealtimeEffect struct {
	ID         string            `json:"id" jsonschema:"Untrusted native effect identifier."`
	Index      int               `json:"index"`
	Enabled    bool              `json:"enabled"`
	Available  bool              `json:"available"`
	Parameters map[string]string `json:"parameters,omitempty" jsonschema:"Untrusted native effect parameter names and values."`
}

type RealtimeEffectChain struct {
	Active    bool             `json:"active"`
	Effects   []RealtimeEffect `json:"effects"`
	Truncated bool             `json:"truncated,omitempty"`
}

func validRealtimeText(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 1024 && !strings.ContainsRune(s, 0)
}

func validateRealtimeEffectEdit(edit Edit) error {
	effect := edit.RealtimeEffect
	if edit.Name != nil || edit.GainDB != nil || edit.Pan != nil || edit.Mute != nil || edit.SplitAtSeconds != nil ||
		edit.Solo != nil || edit.CreateChannels != nil || edit.Delete || edit.Duplicate || edit.MoveTo != nil || edit.ClipEdit != nil || edit.ClipPitch != nil || edit.EnvelopeEdit != nil {
		return errors.New("realtime_effect must be a separate ordered edit")
	}
	if effect.Master {
		if edit.Track != nil {
			return errors.New("omit track for master realtime effects")
		}
	} else if edit.Track == nil || *edit.Track < 0 || *edit.Track > math.MaxInt32 {
		return errors.New("track realtime effects require a nonnegative track index")
	}
	for _, index := range []*int{effect.Index, effect.ToIndex} {
		if index != nil && (*index < 0 || *index > math.MaxInt32) {
			return errors.New("realtime effect indices must be nonnegative integers")
		}
	}
	if effect.EffectID != "" && !validRealtimeText(effect.EffectID) {
		return errors.New("invalid realtime effect ID")
	}
	if len(effect.Parameters) > 64 {
		return errors.New("at most 64 realtime effect parameters are supported")
	}
	for name, value := range effect.Parameters {
		number, err := strconv.ParseFloat(value, 64)
		if !validRealtimeText(name) || !validRealtimeText(value) || err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
			return errors.New("invalid realtime effect parameter name or value")
		}
	}
	params := len(effect.Parameters) != 0
	valid := false
	switch effect.Action {
	case "add":
		valid = effect.EffectID != "" && effect.Index == nil && effect.ToIndex == nil
	case "remove":
		valid = effect.Index != nil && effect.ToIndex == nil && effect.Enabled == nil && !params
	case "move":
		valid = effect.Index != nil && effect.ToIndex != nil && effect.Enabled == nil && !params
	case "enable":
		valid = effect.Index != nil && effect.ToIndex == nil && effect.Enabled != nil && !params
	case "configure":
		valid = effect.Index != nil && effect.ToIndex == nil && effect.Enabled == nil && params
	case "chain_enable":
		valid = effect.Index == nil && effect.ToIndex == nil && effect.Enabled != nil && effect.EffectID == "" && !params
	}
	if !valid {
		return fmt.Errorf("invalid arguments for realtime effect action %q", effect.Action)
	}
	return nil
}

func requiresRealtimeEffects(request workerRequest) bool {
	if request.IncludeRealtimeEffects {
		return true
	}
	for _, edits := range [][]workerEdit{request.Edits, request.PreflightEdits} {
		for _, edit := range edits {
			if edit.RealtimeEffect != nil {
				return true
			}
		}
	}
	return false
}
