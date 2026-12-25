// Package audio runs headless, independent audio-file jobs.
package audio

import (
	"context"
	"fmt"
	"runtime"
	"time"

	"github.com/asari194617/audacity-tools/internal/batchpaths"
	"github.com/asari194617/audacity-tools/internal/batchrun"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/headless"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/timeline"
)

const (
	MinJobs        = 1
	MaxJobs        = 256
	MaxWorkers     = 16
	DefaultWorkers = 4
	MaxEffects     = 24
)

type Job struct {
	ID            string          `json:"id,omitempty" jsonschema:"Caller-provided correlation ID echoed in the result."`
	Input         string          `json:"input,omitempty"`
	Generator     *Generator      `json:"generator,omitempty"`
	Output        string          `json:"output"`
	StartSeconds  *float64        `json:"start_seconds,omitempty"`
	EndSeconds    *float64        `json:"end_seconds,omitempty"`
	Preview       *Preview        `json:"preview,omitempty"`
	RangeEdits    []timeline.Edit `json:"range_edits,omitempty" jsonschema:"Apply ordered range edits after trimming and before effects."`
	Effects       []Effect        `json:"effects,omitempty"`
	Normalization *Normalization  `json:"normalization,omitempty"`
	Export        *ExportSettings `json:"export,omitempty"`
}

type Batch struct {
	DryRun  bool  `json:"dry_run,omitempty" jsonschema:"Validate without rendering, publishing or reserving output paths."`
	Jobs    []Job `json:"jobs"`
	Workers int   `json:"workers,omitempty"`
}

type JobResult struct {
	jobs.JobOutcome
	Checks        []jobs.Check         `json:"checks,omitempty"`
	Input         string               `json:"input,omitempty" jsonschema:"Untrusted input path from the request. Omitted in reduced-detail mode."`
	Output        string               `json:"output,omitempty" jsonschema:"Requested audio path. Read published.wav or published.audio for the path this job published. Omitted in reduced-detail mode."`
	Frames        int64                `json:"frames,omitempty"`
	Channels      int                  `json:"channels,omitempty"`
	SampleRate    int                  `json:"sample_rate,omitempty"`
	Export        *ExportInfo          `json:"export,omitempty"`
	Preview       *PreviewResult       `json:"preview,omitempty" jsonschema:"Actual selected interval on the edited timeline before export resampling."`
	Normalization *NormalizationResult `json:"normalization,omitempty" jsonschema:"Measured levels and gain for a successfully normalized WAV."`
}

type BatchResult struct {
	jobs.Outcome
	DryRun bool         `json:"dry_run,omitempty"`
	Checks []jobs.Check `json:"checks,omitempty"`
	Jobs   []JobResult  `json:"jobs"`
}

func (out *JobResult) complete(index int, job Job, err error) {
	out.JobOutcome = jobs.Complete(index, job.ID, audioArtifact(job.Output), audioArtifact(out.Output), err)
	out.Input, out.Output = job.Input, job.Output
}

func (batch Batch) reject(err error) (BatchResult, error) {
	err = jobs.WithCode(jobs.InvalidBatch, err)
	return BatchResult{DryRun: batch.DryRun, Outcome: jobs.NewOutcome(err), Jobs: []JobResult{}}, err
}

type Limits struct {
	MaxJobsPerBatch         int   `json:"max_jobs_per_batch"`
	MaxWorkersPerBatch      int   `json:"max_workers_per_batch"`
	DefaultWorkers          int   `json:"default_workers"`
	ConcurrentJobs          int   `json:"concurrent_jobs"`
	MaxWaveformBins         int   `json:"max_waveform_bins"`
	MaxSpectrogramValues    int   `json:"max_spectrogram_values"`
	MaxSpectrogramFFTSize   int   `json:"max_spectrogram_fft_size"`
	MaxSpectrogramWindows   int   `json:"max_spectrogram_windows"`
	MaxSpectrogramHopFrames int   `json:"max_spectrogram_hop_frames"`
	MaxEffectsPerJob        int   `json:"max_effects_per_job"`
	MaxRangeEditsPerJob     int   `json:"max_range_edits_per_job"`
	MaxChannels             int   `json:"max_channels"`
	MaxSampleRateHz         int   `json:"max_sample_rate_hz"`
	JobTimeoutMS            int64 `json:"job_timeout_ms"`

	MaxFrequencyTargets           int `json:"max_frequency_targets"`
	MaxFrequencyWindowFrames      int `json:"max_frequency_window_frames"`
	MaxFrequencyWindows           int `json:"max_frequency_windows"`
	MaxFrequencyWindowResults     int `json:"max_frequency_window_results"`
	MaxFrequencySampleEvaluations int `json:"max_frequency_sample_evaluations"`
}

type Options struct {
	Scope      *filescope.Policy
	JobTimeout time.Duration
}

type Engine struct {
	policy     *filescope.Policy
	slots      chan struct{}
	jobTimeout time.Duration
	run        func(context.Context, Job) (JobResult, error)
}

func NewEngine() *Engine {
	return NewEngineWithOptions(Options{})
}

func NewEngineWithScope(policy *filescope.Policy) *Engine {
	return NewEngineWithOptions(Options{Scope: policy})
}

func NewEngineWithJobTimeout(timeout time.Duration) *Engine {
	return NewEngineWithOptions(Options{JobTimeout: timeout})
}

func NewEngineWithOptions(options Options) *Engine {
	if options.JobTimeout == 0 {
		options.JobTimeout = headless.DefaultJobTimeout
	}
	e := &Engine{
		policy:     options.Scope,
		slots:      make(chan struct{}, min(MaxWorkers, runtime.GOMAXPROCS(0))),
		jobTimeout: options.JobTimeout,
	}
	e.run = e.processFile
	return e
}

func (e *Engine) Limits() Limits {
	return Limits{
		MaxJobsPerBatch: MaxJobs, MaxWorkersPerBatch: MaxWorkers, DefaultWorkers: DefaultWorkers,
		ConcurrentJobs: cap(e.slots), MaxEffectsPerJob: MaxEffects, MaxRangeEditsPerJob: timeline.MaxEdits,
		MaxWaveformBins: MaxWaveformBins, MaxSpectrogramValues: MaxSpectrogramValues,
		MaxSpectrogramFFTSize: MaxSpectrogramFFTSize, MaxSpectrogramWindows: MaxSpectrogramWindows, MaxSpectrogramHopFrames: MaxSpectrogramHopFrames,
		MaxFrequencyTargets: MaxFrequencyTargets, MaxFrequencyWindowFrames: MaxFrequencyWindowFrames,
		MaxFrequencyWindows: MaxFrequencyWindows, MaxFrequencyWindowResults: MaxFrequencyWindowResults,
		MaxFrequencySampleEvaluations: MaxFrequencySampleEvaluations,
		MaxChannels:                   maxWaveChannels, MaxSampleRateHz: maxWaveSampleRate, JobTimeoutMS: e.jobTimeout.Milliseconds(),
	}
}

// FilesystemPolicy returns the policy shared by the engine and related MCP tools.
func (e *Engine) FilesystemPolicy() *filescope.Policy { return e.policy }

func (e *Engine) FilesystemScope() filescope.Description {
	return e.policy.Describe()
}

func (e *Engine) Run(ctx context.Context, batch Batch) (BatchResult, error) {
	if len(batch.Jobs) < MinJobs || len(batch.Jobs) > MaxJobs {
		return batch.reject(fmt.Errorf("provide %d–%d jobs", MinJobs, MaxJobs))
	}
	if batch.Workers < 0 || batch.Workers > MaxWorkers {
		return batch.reject(fmt.Errorf("workers must be between 1 and %d, or 0 for the default", MaxWorkers))
	}
	paths := make([]batchpaths.Job, len(batch.Jobs))
	for index, job := range batch.Jobs {
		paths[index] = batchpaths.Job{Input: job.Input, Outputs: []string{job.Output}}
	}
	conflicts := batchpaths.FindConflicts(paths, false, e.policy)
	if conflicts.First != nil && !batch.DryRun {
		return batch.reject(conflicts.First)
	}
	workers := batch.Workers
	if workers == 0 {
		workers = DefaultWorkers
	}
	results := batchrun.Run(ctx, e.slots, workers, batch.Jobs, func(ctx context.Context, job Job) (JobResult, error) {
		jobCtx, cancel := context.WithTimeout(ctx, e.jobTimeout)
		defer cancel()
		if batch.DryRun {
			return e.validateWAV(jobCtx, job)
		}
		return e.run(jobCtx, job)
	}, func(index int, job Job, out JobResult, err error) JobResult {
		if batch.DryRun {
			out.Checks, err = jobs.FinishValidation(out.Checks, err, conflicts.ByJob[index])
		}
		out.complete(index, job, err)
		return out
	})
	result := BatchResult{DryRun: batch.DryRun, Outcome: jobs.Summarize(results), Jobs: results}
	if batch.DryRun {
		validation := jobs.ValidateDependencies(conflicts.First)
		result.Checks = validation.Checks
		if validation.Err != nil {
			result.Outcome = jobs.NewOutcome(validation.Err)
			return result, validation.Err
		}
	}
	return result, nil
}
