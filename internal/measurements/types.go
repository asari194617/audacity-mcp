// Package measurements stores resumable stepped-frequency measurement ledgers.
package measurements

import "time"

const (
	Version       = 1
	MaxPoints     = 50_000
	maxPlanBytes  = 16 << 20
	maxEventBytes = 4 << 20
	maxPointBytes = 64 << 10
	MaxPageBytes  = maxEventBytes + maxPointBytes + 4096
)

type Plan struct {
	Version int     `json:"version"`
	Points  []Point `json:"points"`
}

type Point struct {
	MeasurementID     string         `json:"measurement_id"`
	TargetFrequencyHz float64        `json:"target_frequency_hz"`
	Metadata          map[string]any `json:"metadata,omitempty"`
}

type Reading struct {
	Value *float64 `json:"value"`
	Unit  string   `json:"unit"`
}

type Analysis struct {
	Status  string         `json:"status" jsonschema:"Use passed, flagged, or failed."`
	Reasons []string       `json:"reasons,omitempty"`
	Result  map[string]any `json:"result,omitempty" jsonschema:"Optional analyzer output, including a measure-frequency result."`
}

type AttemptInput struct {
	MeasurementID string             `json:"measurement_id"`
	AttemptID     string             `json:"attempt_id" jsonschema:"Stable identifier within the point. Replay with the same input to retry; use a new ID for a retake."`
	CapturedAt    time.Time          `json:"captured_at" jsonschema:"Capture timestamp in RFC 3339 form."`
	WAVPath       string             `json:"wav_path,omitempty" jsonschema:"Path to the source WAV to snapshot. Required unless the analysis status is failed."`
	Readings      map[string]Reading `json:"readings,omitempty"`
	ReadingsPath  string             `json:"readings_path,omitempty" jsonschema:"JSON reading map or CSV with name,value,unit columns. Supply inline readings or a file."`
	Analysis      *Analysis          `json:"analysis,omitempty"`
	AnalysisPath  string             `json:"analysis_path,omitempty" jsonschema:"Optional JSON analyzer output to store in analysis.result. Supply analysis.status and omit inline analysis.result."`
}

type ReviewInput struct {
	MeasurementID string    `json:"measurement_id"`
	AttemptID     string    `json:"attempt_id"`
	Analysis      *Analysis `json:"analysis"`
	AnalysisPath  string    `json:"analysis_path,omitempty"`
}

type Capture struct {
	MeasurementID string             `json:"measurement_id"`
	AttemptID     string             `json:"attempt_id"`
	CapturedAt    time.Time          `json:"captured_at"`
	WAV           string             `json:"wav,omitempty" jsonschema:"WAV snapshot filename relative to the ledger directory."`
	Readings      map[string]Reading `json:"readings,omitempty"`
}

type Attempt struct {
	Capture
	Analysis *Analysis `json:"analysis,omitempty"`
}

type Page struct {
	Offset   int
	Limit    int
	MaxBytes int
}

type InitResult struct {
	Points int `json:"points"`
}

type Summary struct {
	Point
	Status       string             `json:"status"`
	AttemptCount int                `json:"attempt_count"`
	AttemptID    string             `json:"attempt_id,omitempty"`
	CapturedAt   *time.Time         `json:"captured_at,omitempty"`
	WAV          string             `json:"wav,omitempty"`
	Readings     map[string]Reading `json:"readings,omitempty"`
	Reasons      []string           `json:"reasons,omitempty"`
}

type PendingResult struct {
	TotalPoints   int       `json:"total_points"`
	PendingPoints int       `json:"pending_points"`
	NextOffset    *int      `json:"next_offset,omitempty"`
	Points        []Summary `json:"points"`
}

type HistoryResult struct {
	Point      Point     `json:"point"`
	Summary    Summary   `json:"summary"`
	NextOffset *int      `json:"next_offset,omitempty"`
	Attempts   []Attempt `json:"attempts"`
}
