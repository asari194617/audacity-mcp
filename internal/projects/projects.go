// Package projects runs the Audacity project engine in isolated console workers.
package projects

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"time"

	"github.com/asari194617/audacity-tools/internal/batchpaths"
	"github.com/asari194617/audacity-tools/internal/batchrun"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/headless"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

type Engine struct {
	worker       string
	runtime      *WorkerRuntime
	slots        chan struct{}
	policy       *filescope.Policy
	debugDir     string
	jobTimeout   time.Duration
	probeTimeout time.Duration
}

func NewEngine(worker string) *Engine {
	return NewEngineWithOptions(worker, Options{})
}

func NewEngineWithJobTimeout(worker string, timeout time.Duration) *Engine {
	return NewEngineWithOptions(worker, Options{JobTimeout: timeout})
}

func NewEngineWithScope(worker string, policy *filescope.Policy) *Engine {
	return NewEngineWithOptions(worker, Options{Scope: policy})
}

func NewEngineWithDebug(worker, debugDir string) *Engine {
	return NewEngineWithOptions(worker, Options{DebugDir: debugDir})
}

func NewEngineWithOptions(worker string, options Options) *Engine {
	timeout := options.JobTimeout
	if timeout == 0 {
		timeout = headless.DefaultJobTimeout
	}
	return &Engine{
		worker: worker, slots: make(chan struct{}, min(MaxWorkers, runtime.GOMAXPROCS(0))),
		runtime: options.Runtime, policy: options.Scope, debugDir: options.DebugDir, jobTimeout: timeout, probeTimeout: workerProbeTimeout,
	}
}

func (e *Engine) Limits() Limits {
	return Limits{
		MaxJobsPerBatch: MaxJobs, MaxWorkersPerBatch: MaxWorkers, DefaultWorkers: DefaultWorkers,
		ConcurrentJobs: cap(e.slots), MaxEditsPerJob: MaxEdits, JobTimeoutMS: e.jobTimeout.Milliseconds(),
		MaxLabelEditsPerJob: MaxLabelEdits, MaxLabelImportBytes: MaxLabelImportBytes,
		MaxLabelImportRecords: MaxLabelImportRecords, MaxLabelTextBytes: MaxLabelTextBytes,
		MaxLabelInspectionTracks: MaxLabelInspectionTracks, MaxLabelInspectionRecords: MaxLabelInspectionRecords,
		MaxLabelInspectionBytes: MaxLabelInspectionBytes,
		MaxWorkerResponseBytes:  maxWorkerResponseBytes, BatchResponseBudgetBytes: batchResponseBytes,
	}
}

func (batch Batch) reject(err error) (BatchResult, error) {
	err = jobs.WithCode(jobs.InvalidBatch, err)
	return BatchResult{DryRun: batch.DryRun, Outcome: jobs.NewOutcome(err), Jobs: []JobResult{}}, err
}

func (out *JobResult) complete(index int, job Job, err error) {
	out.Input = job.Input
	requested := jobs.Artifacts{Project: job.OutputProject, WAV: job.OutputWAV, Audio: job.OutputAudio, Labels: job.OutputLabels}
	published := jobs.Artifacts{Project: out.SavedProject, WAV: out.ExportedWAV, Audio: out.ExportedAudio, Labels: out.ExportedLabels}
	out.JobOutcome = jobs.Complete(index, job.ID, requested, published, err)
}

func (e *Engine) Run(ctx context.Context, batch Batch) (BatchResult, error) {
	if len(batch.Jobs) < MinJobs || len(batch.Jobs) > MaxJobs {
		return batch.reject(fmt.Errorf("provide %d–%d project jobs", MinJobs, MaxJobs))
	}
	if batch.Workers < 0 || batch.Workers > MaxWorkers {
		return batch.reject(fmt.Errorf("workers must be 1–%d, or zero for the default", MaxWorkers))
	}
	conflicts := destinationConflicts(batch.Jobs, e.policy)
	if conflicts.First != nil && !batch.DryRun {
		return batch.reject(conflicts.First)
	}

	worker, workerErr := e.readyWorker(ctx)
	if workerErr != nil && !batch.DryRun {
		result := BatchResult{Outcome: jobs.NewOutcome(workerErr), Jobs: make([]JobResult, len(batch.Jobs))}
		for index, job := range batch.Jobs {
			result.Jobs[index].complete(index, job, workerErr)
		}
		return result, workerErr
	}
	workers := batch.Workers
	if workers == 0 {
		workers = DefaultWorkers
	}
	responseBytes := min(maxWorkerResponseBytes, batchResponseBytes/len(batch.Jobs))
	slots := e.slots
	if workerErr != nil {
		// Only local dry-run checks remain. Run them serially without
		// queuing again for a worker slot after a failed probe.
		slots = make(chan struct{}, 1)
	}
	results := batchrun.Run(ctx, slots, workers, batch.Jobs, func(ctx context.Context, job Job) (JobResult, error) {
		if batch.DryRun {
			return e.validateProject(ctx, worker, job, responseBytes, workerErr)
		}
		return e.runJob(ctx, worker, job, responseBytes, false)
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
		validation.Record("worker", workerErr)
		result.Checks = validation.Checks
		if validation.Err != nil {
			result.Outcome = jobs.NewOutcome(validation.Err)
			return result, validation.Err
		}
	}
	return result, nil
}

func checkDestinations(batchJobs []Job, policy *filescope.Policy) error {
	return destinationConflicts(batchJobs, policy).First
}

func destinationConflicts(batchJobs []Job, policy *filescope.Policy) batchpaths.Conflicts {
	paths := make([]batchpaths.Job, len(batchJobs))
	for index, job := range batchJobs {
		input := job.Input
		if input != "" && policy == nil {
			input = filepath.Clean(input)
		}
		paths[index] = batchpaths.Job{Input: input, AdditionalInputs: job.labelInputs(), Outputs: []string{job.OutputProject, job.OutputWAV, job.OutputAudio, job.OutputLabels}}
		for _, spec := range job.Imports {
			paths[index].AdditionalInputs = append(paths[index].AdditionalInputs, spec.Input)
		}
	}
	return batchpaths.FindConflicts(paths, true, policy)
}
