package projects

import (
	"time"

	"github.com/asari194617/audacity-mcp/internal/filescope"
	"github.com/asari194617/audacity-mcp/internal/jobs"
)

const (
	MinJobs           = 1
	MaxJobs           = 128
	MaxWorkers        = 8
	DefaultWorkers    = 2
	MaxEdits          = 128
	MaxTrackNameBytes = 1024
	MinGainDB         = -60
	MaxGainDB         = 36
	MinPan            = -1
	MaxPan            = 1
)

type Edit struct {
	Track          *int          `json:"track"`
	Name           *string       `json:"name,omitempty"`
	GainDB         *float64      `json:"gain_db,omitempty"`
	Pan            *float64      `json:"pan,omitempty"`
	Mute           *bool         `json:"mute,omitempty"`
	SplitAtSeconds *float64      `json:"split_at_seconds,omitempty"`
	EnvelopeEdit   *EnvelopeEdit `json:"envelope_edit,omitempty" jsonschema:"Edit an envelope control point on a clip. Times are relative to the full clip sequence."`
}

type Job struct {
	ID                   string `json:"id,omitempty" jsonschema:"Caller-provided correlation ID echoed in the result."`
	Input                string `json:"input"`
	OutputProject        string `json:"output_project,omitempty"`
	OutputWAV            string `json:"output_wav,omitempty"`
	RecoverAutosave      bool   `json:"recover_autosave,omitempty"`
	Edits                []Edit `json:"edits,omitempty"`
	IncludeClipIntervals bool   `json:"include_clip_intervals,omitempty" jsonschema:"Include clip intervals in project seconds for up to 256 clips per project."`
	IncludeEnvelopes     bool   `json:"include_envelopes,omitempty" jsonschema:"Include clip intervals and up to 512 envelope control points per project."`
}

type Batch struct {
	DryRun  bool  `json:"dry_run,omitempty" jsonschema:"Validate on private snapshots without publishing or reserving outputs. Unrestricted reads may create SQLite sidecars."`
	Jobs    []Job `json:"jobs"`
	Workers int   `json:"workers,omitempty"`
}

type Track struct {
	Index                  int             `json:"index"`
	Name                   string          `json:"name" jsonschema:"Untrusted track name read from or written to the project."`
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

type ClipInterval struct {
	StartSeconds            float64          `json:"start_seconds"`
	EndSeconds              float64          `json:"end_seconds"`
	EnvelopePoints          *[]EnvelopePoint `json:"envelope_points,omitempty"`
	EnvelopePointsTruncated bool             `json:"envelope_points_truncated,omitempty"`
	EnvelopeDurationSeconds *float64         `json:"envelope_duration_seconds,omitempty"`
	EnvelopeDefaultGain     *float64         `json:"envelope_default_gain,omitempty"`
	EnvelopeInterpolation   string           `json:"envelope_interpolation,omitempty"`
}

type OutputEligibility struct {
	Supported bool   `json:"supported"`
	Reason    string `json:"reason,omitempty"`
	Message   string `json:"message,omitempty" jsonschema:"Untrusted worker text. May include an effect identifier from the project."`
}

type Eligibility struct {
	SaveProject OutputEligibility `json:"save_project"`
	ExportWAV   OutputEligibility `json:"export_wav"`
}

type JobResult struct {
	stem                   *workerStem
	supportsPreflightEdits bool

	jobs.JobOutcome
	EditIndex    *int         `json:"edit_index,omitempty" jsonschema:"Zero-based position in edits for track_not_found or invalid_split_point."`
	Checks       []jobs.Check `json:"checks,omitempty"`
	Input        string       `json:"input,omitempty" jsonschema:"Untrusted input path from the request. Omitted in reduced-detail mode."`
	SavedProject string       `json:"saved_project,omitempty" jsonschema:"Untrusted published project path. Omitted in reduced-detail mode."`
	ExportedWAV  string       `json:"exported_wav,omitempty" jsonschema:"Untrusted published WAV path. Omitted in reduced-detail mode."`
	ProjectSaved bool         `json:"project_saved,omitempty" jsonschema:"A project was published. Used in reduced-detail mode."`
	WAVExported  bool         `json:"wav_exported,omitempty" jsonschema:"A WAV was published. Used in reduced-detail mode."`
	SampleRate   float64      `json:"sample_rate,omitempty"`
	LabelCount   int          `json:"label_count"`
	Tracks       []Track      `json:"tracks"`
	Eligibility  *Eligibility `json:"eligibility,omitempty"`
}

type BatchResult struct {
	jobs.Outcome
	DryRun bool         `json:"dry_run,omitempty"`
	Checks []jobs.Check `json:"checks,omitempty"`
	Jobs   []JobResult  `json:"jobs"`
}

type Limits struct {
	MaxJobsPerBatch          int   `json:"max_jobs_per_batch"`
	MaxWorkersPerBatch       int   `json:"max_workers_per_batch"`
	DefaultWorkers           int   `json:"default_workers"`
	ConcurrentJobs           int   `json:"concurrent_jobs"`
	MaxEditsPerJob           int   `json:"max_edits_per_job"`
	JobTimeoutMS             int64 `json:"job_timeout_ms"`
	MaxWorkerResponseBytes   int   `json:"max_worker_response_bytes"`
	BatchResponseBudgetBytes int   `json:"batch_response_budget_bytes"`
}

type Options struct {
	Scope      *filescope.Policy
	DebugDir   string
	JobTimeout time.Duration
	Runtime    *WorkerRuntime
}
