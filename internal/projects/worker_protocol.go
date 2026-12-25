package projects

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

// See docs/project-worker-protocol.md for the v1 compatibility rules.
const workerProtocolVersion = "1"

type workerRequest struct {
	StemSnapshot           string            `json:"stem_snapshot,omitempty"`
	StemTrack              *int              `json:"stem_track,omitempty"`
	Input                  string            `json:"input"`
	StagedProject          string            `json:"staged_project"`
	StagedWAV              string            `json:"staged_wave,omitempty"`
	SaveProject            bool              `json:"save_project"`
	RecoverAutosave        bool              `json:"recover_autosave"`
	Edits                  []workerEdit      `json:"edits"`
	PreflightEdits         []workerEdit      `json:"preflight_edits,omitempty"`
	IncludeClipIntervals   bool              `json:"include_clip_intervals,omitempty"`
	IncludeEnvelopes       bool              `json:"include_envelopes,omitempty"`
	IncludeClipDetails     bool              `json:"include_clip_details,omitempty"`
	ReportExport           bool              `json:"report_export_progress,omitempty"`
	IncludeLabels          bool              `json:"include_labels,omitempty"`
	LabelEdits             []workerLabelEdit `json:"label_edits,omitempty"`
	StagedLabels           string            `json:"staged_labels,omitempty"`
	ExportLabelTrack       *int              `json:"export_label_track,omitempty"`
	LabelDryRun            bool              `json:"label_dry_run,omitempty"`
	IncludeRealtimeEffects bool              `json:"include_realtime_effects,omitempty"`
	CreateSampleRate       *int              `json:"create_sample_rate,omitempty"`
	Imports                []workerImport    `json:"imports,omitempty"`
	FloatWave              bool              `json:"float_wave,omitempty"`
	LabelInspection
}

type workerEdit struct {
	Track          int                 `json:"track"`
	Name           *string             `json:"name,omitempty"`
	GainDB         *float64            `json:"gain_db,omitempty"`
	Pan            *float64            `json:"pan,omitempty"`
	Mute           *bool               `json:"mute,omitempty"`
	Solo           *bool               `json:"solo,omitempty"`
	CreateChannels *int                `json:"create_channels,omitempty"`
	Delete         bool                `json:"delete,omitempty"`
	Duplicate      bool                `json:"duplicate,omitempty"`
	MoveTo         *int                `json:"move_to,omitempty"`
	SplitAtSeconds *float64            `json:"split_at_seconds,omitempty"`
	RangeEdit      *RangeEdit          `json:"range_edit,omitempty"`
	RealtimeEffect *RealtimeEffectEdit `json:"realtime_effect,omitempty"`
	ClipEdit       *ClipEdit           `json:"clip_edit,omitempty"`
	ClipPitch      *ClipPitchEdit      `json:"clip_pitch,omitempty"`
	EnvelopeEdit   *EnvelopeEdit       `json:"envelope_edit,omitempty"`
}

// makeWorkerRequest takes a Job that has passed validateJob.
func makeWorkerRequest(job Job, source, project, wav string) workerRequest {
	request := workerRequest{
		Input:                  source,
		StagedProject:          project,
		StagedWAV:              wav,
		SaveProject:            job.OutputProject != "",
		RecoverAutosave:        job.RecoverAutosave,
		IncludeClipIntervals:   job.IncludeClipIntervals || job.IncludeEnvelopes,
		IncludeEnvelopes:       job.IncludeEnvelopes,
		IncludeRealtimeEffects: job.IncludeRealtimeEffects,
		IncludeClipDetails:     job.IncludeClipDetails || job.IncludeEnvelopes,
		IncludeLabels:          job.IncludeLabels,
		LabelInspection:        job.LabelInspection,
		CreateSampleRate:       job.CreateSampleRate,
		FloatWave:              job.Export != nil && wav != "",
	}
	if job.Edits != nil {
		request.Edits = make([]workerEdit, len(job.Edits))
		for i, edit := range job.Edits {
			track := -1
			if edit.Track != nil {
				track = *edit.Track
			}
			request.Edits[i] = workerEdit{
				Track:          track,
				RealtimeEffect: edit.RealtimeEffect,
				Name:           edit.Name,
				GainDB:         edit.GainDB,
				Pan:            edit.Pan,
				Mute:           edit.Mute,
				Solo:           edit.Solo,
				CreateChannels: edit.CreateChannels,
				Delete:         edit.Delete,
				Duplicate:      edit.Duplicate,
				MoveTo:         edit.MoveTo,
				SplitAtSeconds: edit.SplitAtSeconds,
				RangeEdit:      edit.RangeEdit,
				ClipEdit:       edit.ClipEdit,
				ClipPitch:      edit.ClipPitch,
				EnvelopeEdit:   edit.EnvelopeEdit,
			}
		}
	}
	return request
}

type workerStem struct {
	Track    *int  `json:"track,omitempty"`
	Frames   int64 `json:"frames"`
	Channels int   `json:"channels"`
}

type workerResponse struct {
	SupportsRangeEdits         bool                 `json:"supports_range_edits,omitempty"`
	SupportsRangeEditLabelSync bool                 `json:"supports_range_edit_label_sync,omitempty"`
	Stem                       *workerStem          `json:"stem,omitempty"`
	SupportsPreflightEdits     bool                 `json:"supports_preflight_edits,omitempty"`
	SupportsLabelPagination    bool                 `json:"supports_label_pagination,omitempty"`
	SupportsLabels             bool                 `json:"supports_labels,omitempty"`
	LabelTracks                *[]LabelTrack        `json:"label_tracks,omitempty"`
	LabelTracksTruncated       bool                 `json:"label_tracks_truncated,omitempty"`
	SupportsTrackEdits         bool                 `json:"supports_track_edits,omitempty"`
	SupportsClipNames          bool                 `json:"supports_clip_names,omitempty"`
	SupportsClipEdits          bool                 `json:"supports_clip_edits,omitempty"`
	SupportsEnvelopeEdits      bool                 `json:"supports_envelope_edits,omitempty"`
	SupportsClipPitchSpeed     bool                 `json:"supports_clip_pitch_speed,omitempty"`
	SupportsRealtimeEffects    bool                 `json:"supports_realtime_effects,omitempty"`
	SampleRate                 float64              `json:"sample_rate"`
	Tracks                     []workerTrack        `json:"tracks"`
	LabelCount                 int                  `json:"label_count"`
	Eligibility                *Eligibility         `json:"eligibility,omitempty"`
	MasterRealtimeEffects      *RealtimeEffectChain `json:"master_realtime_effects,omitempty"`
	SupportsProjectImports     bool                 `json:"supports_project_imports,omitempty"`
	ExportSource               *audio.ExportInfo    `json:"export_source,omitempty"`
}

type workerTrack struct {
	Index                  int                  `json:"index"`
	Name                   string               `json:"name"`
	Channels               int                  `json:"channels"`
	ClipCount              int                  `json:"clip_count"`
	GainLinear             float64              `json:"gain_linear"`
	Pan                    float64              `json:"pan"`
	Mute                   bool                 `json:"mute"`
	Solo                   *bool                `json:"solo,omitempty"`
	StartSeconds           float64              `json:"start_seconds"`
	EndSeconds             float64              `json:"end_seconds"`
	ClipIntervals          *[]ClipInterval      `json:"clip_intervals,omitempty"`
	ClipIntervalsTruncated bool                 `json:"clip_intervals_truncated,omitempty"`
	RealtimeEffects        *RealtimeEffectChain `json:"realtime_effects,omitempty"`
}

func decodeWorkerResponse(data []byte) (workerResponse, error) {
	var response workerResponse
	if err := json.Unmarshal(data, &response); err != nil {
		return workerResponse{}, fmt.Errorf("decode Audacity worker response: %w", err)
	}
	if response.SampleRate <= 0 || response.Tracks == nil {
		return workerResponse{}, errors.New("Audacity worker returned an incomplete project description")
	}
	return response, nil
}

func decodeWorkerExportError(data []byte) error {
	var response struct {
		Error struct {
			Reason jobs.Code `json:"reason"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &response) != nil || response.Error.Reason != jobs.NoAudio {
		return nil
	}
	return jobs.WithCode(jobs.NoAudio, errors.New(noAudioMessage))
}

// Only recognize errors tied to an edit in this request. A nil error leaves
// the generic worker failure in place. Never forward worker-supplied messages.
func decodeWorkerEditError(data []byte, edits []workerEdit) (*int, error) {
	var response struct {
		Error struct {
			Reason    jobs.Code `json:"reason"`
			EditIndex *int      `json:"edit_index"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &response) != nil {
		return nil, nil
	}
	index := response.Error.EditIndex
	if index == nil || *index < 0 || *index >= len(edits) {
		return nil, nil
	}
	switch response.Error.Reason {
	case jobs.TrackNotFound:
		return index, jobs.WithCode(jobs.TrackNotFound, errors.New("the selected audio track does not exist in this project"))
	case jobs.InvalidTrackPosition:
		if edits[*index].MoveTo != nil {
			return index, jobs.WithCode(jobs.InvalidTrackPosition, errors.New("choose a destination index among the current audio tracks"))
		}
	case jobs.Code("invalid_realtime_effect_edit"), jobs.Code("unsupported_realtime_effect"):
		if edits[*index].RealtimeEffect != nil {
			if response.Error.Reason == "unsupported_realtime_effect" {
				return index, jobs.WithCode(response.Error.Reason, errors.New("the selected realtime effect is unavailable in the headless worker"))
			}
			return index, jobs.WithCode(response.Error.Reason, errors.New("invalid realtime effect index, parameters, or effect ID guard"))
		}
	case jobs.InvalidEnvelopePoint:
		if edits[*index].EnvelopeEdit != nil {
			return index, jobs.WithCode(jobs.InvalidEnvelopePoint, errors.New("choose an existing clip and valid envelope point times; moves must target an unoccupied time"))
		}
	case jobs.InvalidClipPitch:
		if edits[*index].ClipPitch != nil {
			return index, jobs.WithCode(jobs.InvalidClipPitch, errors.New("clip pitch or tempo change would select a missing clip, exceed its supported range, or overlap another clip"))
		}
	case jobs.ClipNotFound, jobs.InvalidClipEdit, jobs.ClipOverlap:
		if edits[*index].ClipEdit != nil {
			message := map[jobs.Code]string{
				jobs.ClipNotFound:    "the selected clip does not exist at its current index",
				jobs.InvalidClipEdit: "the clip edit is incompatible with the current project state",
				jobs.ClipOverlap:     "the clip edit overlaps another visible clip",
			}[response.Error.Reason]
			return index, jobs.WithCode(response.Error.Reason, errors.New(message))
		}
	case jobs.InvalidRangeEdit:
		if edits[*index].RangeEdit != nil {
			return index, jobs.WithCode(jobs.InvalidRangeEdit, errors.New("range edit requires valid timeline bounds and compatible, ungrouped audio tracks"))
		}
	case jobs.LabelTrackNotFound:
		if edit := edits[*index].RangeEdit; edit != nil && len(edit.SyncLabelTracks) > 0 {
			return index, jobs.WithCode(jobs.LabelTrackNotFound, errors.New("a label track selected for range synchronization does not exist in this project"))
		}
	case jobs.InvalidSplitPoint:
		if edits[*index].SplitAtSeconds != nil {
			return index, jobs.WithCode(jobs.InvalidSplitPoint, errors.New("choose a split point strictly inside a clip on the selected audio track"))
		}
	}
	return nil, nil
}

func (response workerResponse) jobResult() JobResult {
	result := JobResult{
		stem:                   response.Stem,
		supportsPreflightEdits: response.SupportsPreflightEdits,
		exportSource:           response.ExportSource,
		supportsLabels:         response.SupportsLabels,
		LabelTracks:            response.LabelTracks,
		LabelTracksTruncated:   response.LabelTracksTruncated,
		SampleRate:             response.SampleRate,
		Tracks:                 make([]Track, len(response.Tracks)),
		LabelCount:             response.LabelCount,
		Eligibility:            response.Eligibility,
		MasterRealtimeEffects:  response.MasterRealtimeEffects,
	}
	for i, track := range response.Tracks {
		result.Tracks[i] = Track{
			Index:                  track.Index,
			Name:                   track.Name,
			Channels:               track.Channels,
			ClipCount:              track.ClipCount,
			GainLinear:             track.GainLinear,
			Pan:                    track.Pan,
			Mute:                   track.Mute,
			Solo:                   track.Solo,
			StartSeconds:           track.StartSeconds,
			EndSeconds:             track.EndSeconds,
			ClipIntervals:          track.ClipIntervals,
			ClipIntervalsTruncated: track.ClipIntervalsTruncated,
			RealtimeEffects:        track.RealtimeEffects,
		}
	}
	return result
}
