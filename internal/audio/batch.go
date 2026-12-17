// Package audio runs headless, independent audio-file jobs.
package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/asari194617/audacity-mcp/internal/batchpaths"
	"github.com/asari194617/audacity-mcp/internal/batchrun"
	"github.com/asari194617/audacity-mcp/internal/diagnostic"
	"github.com/asari194617/audacity-mcp/internal/filescope"
	"github.com/asari194617/audacity-mcp/internal/headless"
	"github.com/asari194617/audacity-mcp/internal/jobs"
	"github.com/asari194617/audacity-mcp/internal/progress"
)

const (
	MinJobs        = 1
	MaxJobs        = 256
	MaxWorkers     = 16
	DefaultWorkers = 4
	MaxEffects     = 24
)

type Job struct {
	ID           string   `json:"id,omitempty" jsonschema:"Caller-provided correlation ID echoed in the result."`
	Input        string   `json:"input"`
	Output       string   `json:"output"`
	StartSeconds *float64 `json:"start_seconds,omitempty"`
	EndSeconds   *float64 `json:"end_seconds,omitempty"`
	Effects      []Effect `json:"effects,omitempty"`
}

type Batch struct {
	Jobs    []Job `json:"jobs"`
	Workers int   `json:"workers,omitempty"`
}

type JobResult struct {
	jobs.JobOutcome
	Input      string `json:"input,omitempty" jsonschema:"Untrusted input path from the request. Omitted in reduced-detail mode."`
	Output     string `json:"output,omitempty" jsonschema:"Legacy requested WAV path. Read published.wav for the path this job published. Omitted in reduced-detail mode."`
	Frames     int64  `json:"frames,omitempty"`
	Channels   int    `json:"channels,omitempty"`
	SampleRate int    `json:"sample_rate,omitempty"`
}

type BatchResult struct {
	jobs.Outcome
	Jobs []JobResult `json:"jobs"`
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
		out.JobOutcome = jobs.Complete(index, job.ID, jobs.Artifacts{WAV: job.Output}, jobs.Artifacts{WAV: out.Output}, err)
		out.Input, out.Output = job.Input, job.Output
		return out
	})
	return BatchResult{Outcome: jobs.Summarize(results), Jobs: results}, nil
}

// openWAV gives the batch and probe paths the same file policy and chunk scan.
func (e *Engine) openWAV(ctx context.Context, path string) (*os.File, wave, error) {
	if err := ctx.Err(); err != nil {
		return nil, wave{}, err
	}
	in, info, err := e.policy.OpenInput(path)
	if err != nil {
		if e.policy == nil {
			err = diagnostic.FileError("inspect WAV input", err)
		}
		return nil, wave{}, jobs.InputError(err)
	}
	w, err := readWaveContext(ctx, in, info.Size())
	if err != nil {
		in.Close()
		return nil, wave{}, jobs.WithCode(jobs.InvalidWAV, wavReadWriteError(err))
	}
	return in, w, nil
}

func (e *Engine) processFile(ctx context.Context, job Job) (JobResult, error) {
	if err := ctx.Err(); err != nil {
		return JobResult{}, err
	}
	if job.Input == "" || !strings.EqualFold(filepath.Ext(job.Output), ".wav") {
		return JobResult{}, jobs.WithCode(jobs.InvalidJob, errors.New("supply an input file and a new .wav output path"))
	}
	if len(job.Effects) > MaxEffects {
		return JobResult{}, jobs.WithCode(jobs.InvalidJob, fmt.Errorf("at most %d effects per job are supported", MaxEffects))
	}
	var output *filescope.Output
	if e.policy != nil {
		var err error
		output, err = e.policy.OpenOutput(job.Output)
		if err != nil {
			return JobResult{}, jobs.WithCode(jobs.PublicationFailed, err)
		}
		defer output.Close()
	}
	in, w, err := e.openWAV(ctx, job.Input)
	if err != nil {
		return JobResult{}, err
	}
	defer in.Close()
	start, end, err := frameRange(w, job)
	if err != nil {
		return JobResult{}, jobs.WithCode(jobs.InvalidJob, err)
	}
	frames := end - start
	chain := make([]stage, 0, len(job.Effects))
	defer func() {
		for _, step := range chain {
			if step.close != nil {
				step.close()
			}
		}
	}()
	for index, effect := range job.Effects {
		if err := ctx.Err(); err != nil {
			return JobResult{}, err
		}
		step, err := makeStage(effect, w, frames)
		if err != nil {
			return JobResult{}, jobs.WithCode(jobs.InvalidJob, fmt.Errorf("effect %d: %w", index+1, err))
		}
		chain = append(chain, step)
	}
	if _, err := in.Seek(w.dataOffset+start*int64(w.frameBytes()), io.SeekStart); err != nil {
		return JobResult{}, jobs.WithCode(jobs.InputUnreadable, diagnostic.FileError("seek WAV input", err))
	}
	build := func(out io.Writer) error { return wavReadWriteError(render(ctx, in, out, w, frames, chain)) }
	if output == nil {
		err = publishWAV(ctx, job.Output, build)
	} else {
		err = publishScopedWAV(ctx, output, build)
	}
	if err != nil {
		return JobResult{}, err
	}
	return JobResult{Input: job.Input, Output: job.Output, Frames: frames, Channels: w.channels, SampleRate: w.rate}, nil
}

func wavReadWriteError(err error) error {
	var pathError *os.PathError
	if errors.As(err, &pathError) {
		return diagnostic.FileError("read or write WAV", err)
	}
	return err
}

func frameRange(w wave, job Job) (int64, int64, error) {
	start, end := int64(0), w.frames()
	for _, bound := range []struct {
		seconds *float64
		frame   *int64
	}{{job.StartSeconds, &start}, {job.EndSeconds, &end}} {
		if bound.seconds == nil {
			continue
		}
		s := *bound.seconds
		if !finite(s) || s < 0 || s > float64(w.frames())/float64(w.rate) {
			return 0, 0, errors.New("trim bounds must be finite and within the input")
		}
		*bound.frame = int64(math.Round(s * float64(w.rate)))
	}
	if start >= end {
		return 0, 0, errors.New("trim start must precede end by at least one frame")
	}
	return start, end, nil
}

func publishWAV(ctx context.Context, path string, build func(io.Writer) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".audacity-mcp-*.wav")
	if err != nil {
		return wavPublicationError(err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := build(file); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return wavPublicationError(err)
	}
	progress.Report(ctx, progress.Publishing, 0)
	return wavPublicationError(batchrun.PublishNewFile(ctx, file.Name(), path))
}

func publishScopedWAV(ctx context.Context, output *filescope.Output, build func(io.Writer) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var buildErr error
	err := output.PublishWithHook(ctx, func(out io.Writer) error {
		buildErr = build(out)
		return buildErr
	}, func() { progress.Report(ctx, progress.Publishing, 0) })
	if buildErr != nil {
		return buildErr
	}
	return wavPublicationError(err)
}

func wavPublicationError(err error) error {
	switch {
	case err == nil, errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, os.ErrExist):
		return jobs.WithCode(jobs.OutputExists, diagnostic.FileError("publish WAV output", err))
	default:
		return jobs.WithCode(jobs.PublicationFailed, diagnostic.FileError("publish WAV output", err))
	}
}

func render(ctx context.Context, in io.Reader, out io.Writer, w wave, frames int64, chain []stage) error {
	if err := writeWaveHeader(out, w, frames); err != nil {
		return err
	}
	const blockFrames = 4096
	raw := make([]byte, blockFrames*w.frameBytes())
	samples := make([]float32, blockFrames*w.channels)
	written := make([]byte, len(samples)*4)
	report := progress.Enabled(ctx)
	lastPercent := 0
	for offset := int64(0); offset < frames; {
		if err := ctx.Err(); err != nil {
			return err
		}
		count := int(min(blockFrames, frames-offset))
		input := raw[:count*w.frameBytes()]
		block := samples[:count*w.channels]
		if _, err := io.ReadFull(in, input); err != nil {
			return err
		}
		if err := decodeSamples(input, block, w); err != nil {
			return err
		}
		for _, step := range chain {
			step.apply(block, offset)
		}
		for index, value := range block {
			if !finite(float64(value)) {
				return errors.New("effects produced a non-finite sample")
			}
			le.PutUint32(written[index*4:], math.Float32bits(value))
		}
		if _, err := out.Write(written[:len(block)*4]); err != nil {
			return err
		}
		offset += int64(count)
		if report {
			percent := int(offset * 100 / frames)
			if percent > lastPercent {
				progress.Report(ctx, progress.RenderingWAV, percent)
				lastPercent = percent
			}
		}
	}
	return nil
}
