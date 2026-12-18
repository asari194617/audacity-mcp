// Package projects runs the Audacity project engine in isolated console workers.
package projects

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"time"

	"github.com/asari194617/audacity-mcp/internal/batchpaths"
	"github.com/asari194617/audacity-mcp/internal/batchrun"
	"github.com/asari194617/audacity-mcp/internal/filescope"
	"github.com/asari194617/audacity-mcp/internal/headless"
	"github.com/asari194617/audacity-mcp/internal/jobs"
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
		MaxWorkerResponseBytes: maxWorkerResponseBytes, BatchResponseBudgetBytes: batchResponseBytes,
	}
}

func rejectBatch(err error) (BatchResult, error) {
	err = jobs.WithCode(jobs.InvalidBatch, err)
	return BatchResult{Outcome: jobs.NewOutcome(err), Jobs: []JobResult{}}, err
}

func (out *JobResult) complete(index int, job Job, err error) {
	out.Input = job.Input
	requested := jobs.Artifacts{Project: job.OutputProject, WAV: job.OutputWAV}
	published := jobs.Artifacts{Project: out.SavedProject, WAV: out.ExportedWAV}
	out.JobOutcome = jobs.Complete(index, job.ID, requested, published, err)
}

func (e *Engine) Run(ctx context.Context, batch Batch) (BatchResult, error) {
	if len(batch.Jobs) < MinJobs || len(batch.Jobs) > MaxJobs {
		return rejectBatch(fmt.Errorf("provide %d–%d project jobs", MinJobs, MaxJobs))
	}
	if batch.Workers < 0 || batch.Workers > MaxWorkers {
		return rejectBatch(fmt.Errorf("workers must be 1–%d, or zero for the default", MaxWorkers))
	}
	if err := checkDestinations(batch.Jobs, e.policy); err != nil {
		return rejectBatch(err)
	}

	worker, err := e.readyWorker(ctx)
	if err != nil {
		result := BatchResult{Outcome: jobs.NewOutcome(err), Jobs: make([]JobResult, len(batch.Jobs))}
		for index, job := range batch.Jobs {
			result.Jobs[index].complete(index, job, err)
		}
		return result, err
	}
	workers := batch.Workers
	if workers == 0 {
		workers = DefaultWorkers
	}
	responseBytes := min(maxWorkerResponseBytes, batchResponseBytes/len(batch.Jobs))
	results := batchrun.Run(ctx, e.slots, workers, batch.Jobs, func(ctx context.Context, job Job) (JobResult, error) {
		return e.runJob(ctx, worker, job, responseBytes)
	}, func(index int, job Job, out JobResult, err error) JobResult {
		out.complete(index, job, err)
		return out
	})
	return BatchResult{Outcome: jobs.Summarize(results), Jobs: results}, nil
}

func checkDestinations(batchJobs []Job, policy *filescope.Policy) error {
	paths := make([]batchpaths.Job, len(batchJobs))
	for index, job := range batchJobs {
		input := job.Input
		if input != "" && policy == nil {
			input = filepath.Clean(input)
		}
		paths[index] = batchpaths.Job{Input: input, Outputs: []string{job.OutputProject, job.OutputWAV}}
	}
	return batchpaths.CheckScoped(paths, true, policy)
}
