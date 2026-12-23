package projects

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/asari194617/audacity-mcp/internal/jobs"
)

// See docs/project-worker-protocol.md for the v1 compatibility rules.
const workerProtocolVersion = "1"

type workerRequest struct {
	StemSnapshot         string       `json:"stem_snapshot,omitempty"`
	StemTrack            *int         `json:"stem_track,omitempty"`
	Input                string       `json:"input"`
	StagedProject        string       `json:"staged_project"`
	StagedWAV            string       `json:"staged_wave,omitempty"`
	SaveProject          bool         `json:"save_project"`
	RecoverAutosave      bool         `json:"recover_autosave"`
	Edits                []workerEdit `json:"edits"`
	PreflightEdits       []workerEdit `json:"preflight_edits,omitempty"`
	IncludeClipIntervals bool         `json:"include_clip_intervals,omitempty"`
	IncludeClipDetails   bool         `json:"include_clip_details,omitempty"`
	ReportExport         bool         `json:"report_export_progress,omitempty"`
}

type workerEdit struct {
	Track          int       `json:"track"`
	Name           *string   `json:"name,omitempty"`
	GainDB         *float64  `json:"gain_db,omitempty"`
	Pan            *float64  `json:"pan,omitempty"`
	Mute           *bool     `json:"mute,omitempty"`
	SplitAtSeconds *float64  `json:"split_at_seconds,omitempty"`
	ClipEdit       *ClipEdit `json:"clip_edit,omitempty"`
}

// makeWorkerRequest takes a Job that has passed validateJob.
func makeWorkerRequest(job Job, source, project, wav string) workerRequest {
	request := workerRequest{
		Input:                source,
		StagedProject:        project,
		StagedWAV:            wav,
		SaveProject:          job.OutputProject != "",
		RecoverAutosave:      job.RecoverAutosave,
		IncludeClipIntervals: job.IncludeClipIntervals,
		IncludeClipDetails:   job.IncludeClipDetails,
	}
	if job.Edits != nil {
		request.Edits = make([]workerEdit, len(job.Edits))
		for i, edit := range job.Edits {
			request.Edits[i] = workerEdit{
				Track:          *edit.Track,
				Name:           edit.Name,
				GainDB:         edit.GainDB,
				Pan:            edit.Pan,
				Mute:           edit.Mute,
				SplitAtSeconds: edit.SplitAtSeconds,
				ClipEdit:       edit.ClipEdit,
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
	Stem                   *workerStem   `json:"stem,omitempty"`
	SupportsPreflightEdits bool          `json:"supports_preflight_edits,omitempty"`
	SupportsClipEdits      bool          `json:"supports_clip_edits,omitempty"`
	SampleRate             float64       `json:"sample_rate"`
	Tracks                 []workerTrack `json:"tracks"`
	LabelCount             int           `json:"label_count"`
	Eligibility            *Eligibility  `json:"eligibility,omitempty"`
}

type workerTrack struct {
	Index                  int             `json:"index"`
	Name                   string          `json:"name"`
	Channels               int             `json:"channels"`
	ClipCount              int             `json:"clip_count"`
	GainLinear             float64         `json:"gain_linear"`
	Pan                    float64         `json:"pan"`
	Mute                   bool            `json:"mute"`
	StartSeconds           float64         `json:"start_seconds"`
	EndSeconds             float64         `json:"end_seconds"`
	ClipIntervals          *[]ClipInterval `json:"clip_intervals,omitempty"`
	ClipIntervalsTruncated bool            `json:"clip_intervals_truncated,omitempty"`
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
	case jobs.ClipNotFound, jobs.InvalidClipEdit, jobs.ClipOverlap:
		if edits[*index].ClipEdit != nil {
			message := map[jobs.Code]string{
				jobs.ClipNotFound:    "the selected clip does not exist at its current index",
				jobs.InvalidClipEdit: "the clip edit is incompatible with the current project state",
				jobs.ClipOverlap:     "the clip edit overlaps another visible clip",
			}[response.Error.Reason]
			return index, jobs.WithCode(response.Error.Reason, errors.New(message))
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
		SampleRate:             response.SampleRate,
		Tracks:                 make([]Track, len(response.Tracks)),
		LabelCount:             response.LabelCount,
		Eligibility:            response.Eligibility,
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
			StartSeconds:           track.StartSeconds,
			EndSeconds:             track.EndSeconds,
			ClipIntervals:          track.ClipIntervals,
			ClipIntervalsTruncated: track.ClipIntervalsTruncated,
		}
	}
	return result
}
