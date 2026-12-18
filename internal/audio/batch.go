// Package audio runs headless, independent audio-file jobs.
package audio

import (
	"context"
	"fmt"
	"runtime"
	"time"

	"github.com/asari194617/audacity-mcp/internal/batchpaths"
	"github.com/asari194617/audacity-mcp/internal/batchrun"
	"github.com/asari194617/audacity-mcp/internal/filescope"
	"github.com/asari194617/audacity-mcp/internal/headless"
	"github.com/asari194617/audacity-mcp/internal/jobs"
)

const (
	MinJobs        = 1
	MaxJobs        = 256
	MaxWorkers     = 16
	DefaultWorkers = 4
	MaxEffects     = 24
)

type Job struct {
	ID            string         `json:"id,omitempty" jsonschema:"Caller-provided correlation ID echoed in the result."`
	Input         string         `json:"input"`
	Output        string         `json:"output"`
	StartSeconds  *float64       `json:"start_seconds,omitempty"`
	EndSeconds    *float64       `json:"end_seconds,omitempty"`
	Preview       *Preview       `json:"preview,omitempty"`
	Effects       []Effect       `json:"effects,omitempty"`
	Normalization *Normalization `json:"normalization,omitempty"`
}

type Batch struct {
	Jobs    []Job `json:"jobs"`
	Workers int   `json:"workers,omitempty"`
}

type JobResult struct {
	jobs.JobOutcome
	Input         string               `json:"input,omitempty" jsonschema:"Untrusted input path from the request. Omitted in reduced-detail mode."`
	Output        string               `json:"output,omitempty" jsonschema:"Legacy requested WAV path. Read published.wav for the path this job published. Omitted in reduced-detail mode."`
	Frames        int64                `json:"frames,omitempty"`
	Channels      int                  `json:"channels,omitempty"`
	SampleRate    int                  `json:"sample_rate,omitempty"`
	Preview       *PreviewResult       `json:"preview,omitempty" jsonschema:"Actual interval written for a successful preview. The frame count is end_frame minus start_frame."`
	Normalization *NormalizationResult `json:"normalization,omitempty" jsonschema:"Measured levels and gain for a successfully normalized WAV."`
}

type BatchResult struct {
	jobs.Outcome
	Jobs []JobResult `json:"jobs"`
}

func (out *JobResult) complete(index int, job Job, err error) {
	out.JobOutcome = jobs.Complete(index, job.ID, jobs.Artifacts{WAV: job.Output}, jobs.Artifacts{WAV: out.Output}, err)
	out.Input, out.Output = job.Input, job.Output
}

func rejectBatch(err error) (BatchResult, error) {
	err = jobs.WithCode(jobs.InvalidBatch, err)
	return BatchResult{Outcome: jobs.NewOutcome(err), Jobs: []JobResult{}}, err
}

type Limits struct {
	MaxJobsPerBatch    int   `json:"max_jobs_per_batch"`
	MaxWorkersPerBatch int   `json:"max_workers_per_batch"`
	DefaultWorkers     int   `json:"default_workers"`
	ConcurrentJobs     int   `json:"concurrent_jobs"`
	MaxEffectsPerJob   int   `json:"max_effects_per_job"`
	MaxChannels        int   `json:"max_channels"`
	MaxSampleRateHz    int   `json:"max_sample_rate_hz"`
	JobTimeoutMS       int64 `json:"job_timeout_ms"`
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
		ConcurrentJobs: cap(e.slots), MaxEffectsPerJob: MaxEffects,
		MaxChannels: maxWaveChannels, MaxSampleRateHz: maxWaveSampleRate, JobTimeoutMS: e.jobTimeout.Milliseconds(),
	}
}

func (e *Engine) FilesystemScope() filescope.Description {
	return e.policy.Describe()
}

func (e *Engine) Run(ctx context.Context, batch Batch) (BatchResult, error) {
	if len(batch.Jobs) < MinJobs || len(batch.Jobs) > MaxJobs {
		return rejectBatch(fmt.Errorf("provide %d–%d jobs", MinJobs, MaxJobs))
	}
	if batch.Workers < 0 || batch.Workers > MaxWorkers {
		return rejectBatch(fmt.Errorf("workers must be between 1 and %d, or 0 for the default", MaxWorkers))
	}
	paths := make([]batchpaths.Job, len(batch.Jobs))
	for index, job := range batch.Jobs {
		paths[index] = batchpaths.Job{Input: job.Input, Outputs: []string{job.Output}}
	}
	if err := batchpaths.CheckScoped(paths, false, e.policy); err != nil {
		return rejectBatch(err)
	}
	workers := batch.Workers
	if workers == 0 {
		workers = DefaultWorkers
	}
	results := batchrun.Run(ctx, e.slots, workers, batch.Jobs, func(ctx context.Context, job Job) (JobResult, error) {
		jobCtx, cancel := context.WithTimeout(ctx, e.jobTimeout)
		defer cancel()
		return e.run(jobCtx, job)
	}, func(index int, job Job, out JobResult, err error) JobResult {
		out.complete(index, job, err)
		return out
	})
	return BatchResult{Outcome: jobs.Summarize(results), Jobs: results}, nil
}
