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
	Track          *int     `json:"track"`
	Name           *string  `json:"name,omitempty"`
	GainDB         *float64 `json:"gain_db,omitempty"`
	Pan            *float64 `json:"pan,omitempty"`
	Mute           *bool    `json:"mute,omitempty"`
	SplitAtSeconds *float64 `json:"split_at_seconds,omitempty"`
}

type Job struct {
	ID                   string      `json:"id,omitempty" jsonschema:"Caller-provided correlation ID echoed in the result."`
	Input                string      `json:"input"`
	OutputProject        string      `json:"output_project,omitempty"`
	OutputWAV            string      `json:"output_wav,omitempty"`
	RecoverAutosave      bool        `json:"recover_autosave,omitempty"`
	Edits                []Edit      `json:"edits,omitempty"`
	IncludeClipIntervals bool        `json:"include_clip_intervals,omitempty" jsonschema:"Include clip intervals in project seconds for up to 256 clips per project."`
	IncludeLabels        bool        `json:"include_labels,omitempty" jsonschema:"Include bounded label tracks and their point and range labels."`
	LabelEdits           []LabelEdit `json:"label_edits,omitempty" jsonschema:"Apply edits to label tracks after audio edits, in listed order. Requires output_project or output_labels."`
	OutputLabels         string      `json:"output_labels,omitempty" jsonschema:"New UTF-8 Audacity label text file path with .txt extension."`
	ExportLabelTrack     *int        `json:"export_label_track,omitempty" jsonschema:"Zero-based label-track index to export after edits. Defaults to zero when output_labels is set."`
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
	StartSeconds float64 `json:"start_seconds"`
	EndSeconds   float64 `json:"end_seconds"`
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
	supportsLabels         bool

	jobs.JobOutcome
	EditIndex            *int          `json:"edit_index,omitempty" jsonschema:"Zero-based position in edits for track_not_found or invalid_split_point."`
	LabelEditIndex       *int          `json:"label_edit_index,omitempty" jsonschema:"Zero-based position of a rejected label edit."`
	Checks               []jobs.Check  `json:"checks,omitempty"`
	Input                string        `json:"input,omitempty" jsonschema:"Untrusted input path from the request. Omitted in reduced-detail mode."`
	SavedProject         string        `json:"saved_project,omitempty" jsonschema:"Untrusted published project path. Omitted in reduced-detail mode."`
	ExportedWAV          string        `json:"exported_wav,omitempty" jsonschema:"Untrusted published WAV path. Omitted in reduced-detail mode."`
	ProjectSaved         bool          `json:"project_saved,omitempty" jsonschema:"A project was published. Used in reduced-detail mode."`
	WAVExported          bool          `json:"wav_exported,omitempty" jsonschema:"A WAV was published. Used in reduced-detail mode."`
	SampleRate           float64       `json:"sample_rate,omitempty"`
	LabelCount           int           `json:"label_count"`
	LabelTracks          *[]LabelTrack `json:"label_tracks,omitempty"`
	LabelTracksTruncated bool          `json:"label_tracks_truncated,omitempty"`
	ExportedLabels       string        `json:"exported_labels,omitempty" jsonschema:"Untrusted published label text path. Omitted in reduced-detail mode."`
	LabelsExported       bool          `json:"labels_exported,omitempty" jsonschema:"A label text file was published. Used in reduced-detail mode."`
	Tracks               []Track       `json:"tracks"`
	Eligibility          *Eligibility  `json:"eligibility,omitempty"`
}

type BatchResult struct {
	jobs.Outcome
	DryRun bool         `json:"dry_run,omitempty"`
	Checks []jobs.Check `json:"checks,omitempty"`
	Jobs   []JobResult  `json:"jobs"`
}

type Limits struct {
	MaxJobsPerBatch           int   `json:"max_jobs_per_batch"`
	MaxWorkersPerBatch        int   `json:"max_workers_per_batch"`
	DefaultWorkers            int   `json:"default_workers"`
	ConcurrentJobs            int   `json:"concurrent_jobs"`
	MaxEditsPerJob            int   `json:"max_edits_per_job"`
	MaxLabelEditsPerJob       int   `json:"max_label_edits_per_job"`
	MaxLabelImportBytes       int   `json:"max_label_import_bytes"`
	MaxLabelImportRecords     int   `json:"max_label_import_records"`
	MaxLabelTextBytes         int   `json:"max_label_text_bytes"`
	MaxLabelInspectionTracks  int   `json:"max_label_inspection_tracks"`
	MaxLabelInspectionRecords int   `json:"max_label_inspection_records"`
	MaxLabelInspectionBytes   int   `json:"max_label_inspection_bytes"`
	JobTimeoutMS              int64 `json:"job_timeout_ms"`
	MaxWorkerResponseBytes    int   `json:"max_worker_response_bytes"`
	BatchResponseBudgetBytes  int   `json:"batch_response_budget_bytes"`
}

type Options struct {
	Scope      *filescope.Policy
	DebugDir   string
	JobTimeout time.Duration
	Runtime    *WorkerRuntime
}
