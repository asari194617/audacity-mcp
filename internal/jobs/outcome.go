// Package jobs defines the results shared by the headless batch tools.
package jobs

import (
	"context"
	"errors"
	"os"
)

type Status string

const (
	Succeeded Status = "succeeded"
	Partial   Status = "partial"
	Failed    Status = "failed"
	Canceled  Status = "canceled"
	Invalid   Status = "invalid"
)

type Code string

const (
	InvalidBatch           Code = "invalid_batch"
	ManifestUnreadable     Code = "manifest_unreadable"
	InvalidJob             Code = "invalid_job"
	InputNotFound          Code = "input_not_found"
	InputUnreadable        Code = "input_unreadable"
	InvalidWAV             Code = "invalid_wav"
	OutputExists           Code = "output_exists"
	PublicationFailed      Code = "publication_failed"
	ProcessingFailed       Code = "processing_failed"
	WorkerUnavailable      Code = "worker_unavailable"
	WorkerFailed           Code = "worker_failed"
	NoAudio                Code = "no_audio"
	TrackNotFound          Code = "track_not_found"
	InvalidTrackPosition   Code = "invalid_track_position"
	InvalidEnvelopePoint   Code = "invalid_envelope_point"
	InvalidRangeEdit       Code = "invalid_range_edit"
	InvalidSplitPoint      Code = "invalid_split_point"
	LabelTrackNotFound     Code = "label_track_not_found"
	LabelNotFound          Code = "label_not_found"
	LabelTextNotExportable Code = "label_text_not_exportable"
	ClipNotFound           Code = "clip_not_found"
	InvalidClipEdit        Code = "invalid_clip_edit"
	InvalidClipPitch       Code = "invalid_clip_pitch"
	ClipOverlap            Code = "clip_overlap"
	RequestCanceled        Code = "canceled"
	DeadlineExceeded       Code = "deadline_exceeded"
)

type Outcome struct {
	Status    Status `json:"status"`
	ErrorCode Code   `json:"error_code,omitempty"`
	Error     string `json:"error,omitempty"`
}

func (out Outcome) ResultStatus() Status { return out.Status }

func (out Outcome) Failed() bool { return out.Status != "" && out.Status != Succeeded }

type Artifacts struct {
	Project string `json:"project,omitempty"`
	WAV     string `json:"wav,omitempty"`
	Audio   string `json:"audio,omitempty"`
	Labels  string `json:"labels,omitempty"`
}

type JobOutcome struct {
	Outcome
	Index     int       `json:"index"`
	ID        string    `json:"id,omitempty"`
	Requested Artifacts `json:"requested"`
	Published Artifacts `json:"published"`
}

type codedError struct {
	error
	code Code
}

func (err codedError) Unwrap() error { return err.error }

func WithCode(code Code, err error) error { return codedError{error: err, code: code} }

func InputError(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return WithCode(InputNotFound, err)
	}
	return WithCode(InputUnreadable, err)
}

func NewOutcome(err error) Outcome {
	if err == nil {
		return Outcome{Status: Succeeded}
	}
	result := Outcome{Status: Failed, ErrorCode: ProcessingFailed, Error: err.Error()}
	var coded codedError
	switch {
	case errors.Is(err, context.Canceled):
		result.Status, result.ErrorCode = Canceled, RequestCanceled
	case errors.Is(err, context.DeadlineExceeded):
		result.Status, result.ErrorCode = Canceled, DeadlineExceeded
	case errors.As(err, &coded):
		result.ErrorCode = coded.code
		if coded.code == InvalidBatch {
			result.Status = Invalid
		}
	}
	return result
}

func Complete(index int, id string, requested, published Artifacts, err error) JobOutcome {
	outcome := NewOutcome(err)
	if err != nil && published != (Artifacts{}) {
		outcome.Status = Partial
	}
	return JobOutcome{Outcome: outcome, Index: index, ID: id, Requested: requested, Published: published}
}

func Summarize[J interface{ ResultStatus() Status }](results []J) Outcome {
	var succeeded, canceled int
	var partial bool
	for _, result := range results {
		switch result.ResultStatus() {
		case Succeeded:
			succeeded++
		case Canceled:
			canceled++
		case Partial:
			partial = true
		}
	}
	switch {
	case succeeded == len(results):
		return Outcome{Status: Succeeded}
	case partial || succeeded > 0:
		return Outcome{Status: Partial}
	case canceled == len(results):
		return Outcome{Status: Canceled}
	default:
		return Outcome{Status: Failed}
	}
}
