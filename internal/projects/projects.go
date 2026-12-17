// Package projects runs the Audacity project engine in isolated console workers.
package projects

import (
	"context"
	"encoding/json"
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
	ID                   string `json:"id,omitempty" jsonschema:"Caller-provided correlation ID echoed in the result."`
	Input                string `json:"input"`
	OutputProject        string `json:"output_project,omitempty"`
	OutputWAV            string `json:"output_wav,omitempty"`
	RecoverAutosave      bool   `json:"recover_autosave,omitempty"`
	Edits                []Edit `json:"edits,omitempty"`
	IncludeClipIntervals bool   `json:"include_clip_intervals,omitempty" jsonschema:"Include clip intervals in project seconds for up to 256 clips per project."`
}

type Batch struct {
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
	jobs.JobOutcome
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
	Jobs []JobResult `json:"jobs"`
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

func DefaultWorker() string {
	if worker := os.Getenv("AUDACITY_PROJECT_WORKER"); worker != "" {
		return worker
	}
	if executable, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(executable), "audacity-project-worker")
	}
	return "audacity-project-worker"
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

func (e *Engine) readyWorker(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	worker, err := e.workerPath()
	if err != nil {
		return "", jobs.WithCode(jobs.WorkerUnavailable, diagnostic.Wrap("Cannot prepare the bundled Audacity project worker.", err))
	}
	if worker == "" {
		return "", jobs.WithCode(jobs.WorkerUnavailable, errors.New("configure AUDACITY_PROJECT_WORKER with the Audacity 4.0.2 console worker"))
	}
	path, err := filepath.Abs(worker)
	if err != nil {
		return "", jobs.WithCode(jobs.WorkerUnavailable, diagnostic.FileError("resolve project worker path", err))
	}
	if err := e.probeWorker(ctx, path); err != nil {
		return "", jobs.WithCode(jobs.WorkerUnavailable, err)
	}
	return path, nil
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

func (e *Engine) runJob(ctx context.Context, worker string, job Job, responseBytes int) (result JobResult, err error) {
	ctx, cancel := context.WithTimeout(ctx, e.jobTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := validateJob(job); err != nil {
		return result, jobs.WithCode(jobs.InvalidJob, err)
	}
	var source string
	if e.policy == nil {
		source, err = localProjectInput(job.Input)
		if err != nil {
			return result, jobs.InputError(err)
		}
	}
	scratch, err := os.MkdirTemp("", "audacity-project-")
	if err != nil {
		return result, diagnostic.FileError("create project scratch directory", err)
	}
	defer os.RemoveAll(scratch)

	var project, wav string
	var projectOutput, waveOutput *filescope.Output
	if e.policy == nil {
		var cleanup func()
		project, cleanup, err = stage(scratch, job.OutputProject, "staged.aup4")
		if err != nil {
			return result, publicationError(err)
		}
		defer cleanup()
		if job.OutputWAV != "" {
			wav, cleanup, err = stage(scratch, job.OutputWAV, "staged.wav")
			if err != nil {
				return result, publicationError(err)
			}
			defer cleanup()
		}
	} else {
		if job.OutputProject != "" {
			projectOutput, err = e.policy.OpenOutput(job.OutputProject)
			if err != nil {
				return result, publicationError(err)
			}
			defer projectOutput.Close()
			if err := projectOutput.CheckNew(sqliteSidecars...); err != nil {
				return result, publicationError(diagnostic.FileError("stage scoped project output", err))
			}
		}
		if job.OutputWAV != "" {
			waveOutput, err = e.policy.OpenOutput(job.OutputWAV)
			if err != nil {
				return result, publicationError(err)
			}
			defer waveOutput.Close()
			if err := waveOutput.CheckNew(); err != nil {
				return result, publicationError(diagnostic.FileError("stage scoped WAV output", err))
			}
			wav = filepath.Join(scratch, "staged.wav")
		}
		source = filepath.Join(scratch, "source"+strings.ToLower(filepath.Ext(job.Input)))
		if err := copyScopedProject(ctx, e.policy, job.Input, source); err != nil {
			return result, jobs.InputError(err)
		}
		project = filepath.Join(scratch, "staged.aup4")
	}
	request := makeWorkerRequest(job, source, project, wav)
	request.ReportExport = job.OutputWAV != "" && progress.Enabled(ctx)
	result, err = e.executeWorker(ctx, worker, scratch, responseBytes, request)
	if err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if job.OutputProject != "" || job.OutputWAV != "" {
		progress.Report(ctx, progress.Publishing, 0)
	}
	if job.OutputProject != "" {
		if err := closedProject(project); err != nil {
			return result, publicationError(err)
		}
		if err := publishWorkerOutput(ctx, project, job.OutputProject, projectOutput, sqliteSidecars...); err != nil {
			return result, publicationError(err)
		}
		// Report the visible project even if WAV publication fails.
		result.SavedProject = job.OutputProject
	}
	if job.OutputWAV != "" {
		if err := publishWorkerOutput(ctx, wav, job.OutputWAV, waveOutput); err != nil {
			return result, publicationError(err)
		}
		result.ExportedWAV = job.OutputWAV
	}
	return result, nil
}

func (e *Engine) executeWorker(ctx context.Context, worker, scratch string, responseBytes int, request workerRequest) (JobResult, error) {
	requestPath, responsePath := filepath.Join(scratch, "request.json"), filepath.Join(scratch, "response.json")
	data, err := json.Marshal(request)
	if err != nil {
		return JobResult{}, diagnostic.Wrap("could not encode Audacity worker request", err)
	}
	if err := os.WriteFile(requestPath, data, 0600); err != nil {
		return JobResult{}, diagnostic.FileError("write Audacity worker request", err)
	}
	var stdout, stderr cappedBuffer
	cmd := newWorkerCommand(ctx, worker, requestPath, responsePath)
	cmd.Dir = scratch
	if e.debugDir != "" {
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
	}
	if request.ReportExport {
		writer := &exportProgress{ctx: ctx}
		if cmd.Stdout != nil {
			cmd.Stdout = io.MultiWriter(cmd.Stdout, writer)
		} else {
			cmd.Stdout = writer
		}
	}
	if err := cmd.Run(); err != nil {
		writeWorkerLog(e.debugDir, "run project worker", err, &stdout, &stderr)
		if ctx.Err() != nil {
			return JobResult{}, ctx.Err()
		}
		return JobResult{}, jobs.WithCode(jobs.WorkerFailed, diagnostic.Wrap("Audacity project worker failed", err))
	}
	response, err := readWorkerResponse(responsePath, responseBytes)
	if err != nil {
		writeWorkerLog(e.debugDir, "read worker response", err, &stdout, &stderr)
		return JobResult{}, jobs.WithCode(jobs.WorkerFailed, err)
	}
	decoded, err := decodeWorkerResponse(response)
	if err != nil {
		writeWorkerLog(e.debugDir, "decode worker response", err, &stdout, &stderr)
		return JobResult{}, jobs.WithCode(jobs.WorkerFailed, diagnostic.Wrap("could not decode Audacity worker response", err))
	}
	return decoded.jobResult(), nil
}

func validateJob(job Job) error {
	extension := strings.ToLower(filepath.Ext(job.Input))
	if extension != ".aup3" && extension != ".aup4" {
		return errors.New("input must be an .aup3 or .aup4 project")
	}
	if job.OutputProject != "" && !strings.EqualFold(filepath.Ext(job.OutputProject), ".aup4") {
		return errors.New("Audacity 4 saves edited projects with the .aup4 extension")
	}
	if job.OutputWAV != "" && !strings.EqualFold(filepath.Ext(job.OutputWAV), ".wav") {
		return errors.New("audio output must have a .wav extension")
	}
	if len(job.Edits) > MaxEdits || (len(job.Edits) != 0 && job.OutputProject == "" && job.OutputWAV == "") {
		return fmt.Errorf("up to %d edits are supported, and edits require an output path", MaxEdits)
	}
	for _, edit := range job.Edits {
		if edit.Track == nil || *edit.Track < 0 || *edit.Track > math.MaxInt32 ||
			(edit.Name == nil && edit.GainDB == nil && edit.Pan == nil && edit.Mute == nil && edit.SplitAtSeconds == nil) {
			return errors.New("each edit requires a nonnegative track index and at least one operation")
		}
		if edit.Name != nil && (strings.TrimSpace(*edit.Name) == "" || len(*edit.Name) > MaxTrackNameBytes || strings.ContainsRune(*edit.Name, '\x00')) {
			return fmt.Errorf("a track name must be nonblank and at most %d bytes", MaxTrackNameBytes)
		}
		if !between(edit.GainDB, MinGainDB, MaxGainDB) || !between(edit.Pan, MinPan, MaxPan) || !between(edit.SplitAtSeconds, 0, math.MaxFloat64) {
			return errors.New("project edit has invalid gain, pan or split values")
		}
	}
	return nil
}

func between(value *float64, lo, hi float64) bool {
	return value == nil || (*value >= lo && *value <= hi)
}

func stage(scratch, output, basename string) (string, func(), error) {
	if output == "" {
		return filepath.Join(scratch, basename), func() {}, nil
	}
	if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			err = os.ErrExist
		}
		return "", nil, diagnostic.FileError("stage project output", err)
	}
	dir, err := os.MkdirTemp(filepath.Dir(output), ".audacity-project-")
	if err != nil {
		return "", nil, diagnostic.FileError("create project staging directory", err)
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		os.RemoveAll(dir)
		return "", nil, diagnostic.FileError("resolve project staging path", err)
	}
	return filepath.Join(absolute, basename), func() { os.RemoveAll(dir) }, nil
}

func localProjectInput(path string) (string, error) {
	source, err := filepath.Abs(path)
	if err != nil {
		return "", diagnostic.FileError("resolve project input path", err)
	}
	info, err := os.Stat(source)
	if err != nil {
		return "", diagnostic.FileError("inspect project input", err)
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("input project must be a regular file")
	}
	return source, nil
}

func closedProject(path string) error {
	if pending, err := os.Stat(path + "-wal"); err == nil {
		if pending.Size() != 0 {
			return errors.New("Audacity did not checkpoint the saved project")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return diagnostic.FileError("check saved project journal", err)
	}
	return nil
}

func publishWorkerOutput(ctx context.Context, staged, destination string, output *filescope.Output, sidecars ...string) error {
	info, err := os.Lstat(staged)
	if err != nil {
		return diagnostic.FileError("check staged project output", err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("Audacity did not finish writing its output")
	}
	if output != nil {
		file, err := os.Open(staged)
		if err != nil {
			return diagnostic.FileError("open staged project output", err)
		}
		defer file.Close()
		if err := output.Publish(ctx, func(dst io.Writer) error {
			return copyWithContext(ctx, dst, file)
		}, sidecars...); err != nil {
			return diagnostic.FileError("publish scoped project output without overwriting", err)
		}
		return nil
	}
	if err := batchrun.PublishNewFile(ctx, staged, destination); err != nil {
		return diagnostic.FileError("publish project output without overwriting", err)
	}
	return nil
}

func publicationError(err error) error {
	if errors.Is(err, os.ErrExist) {
		return jobs.WithCode(jobs.OutputExists, err)
	}
	return jobs.WithCode(jobs.PublicationFailed, err)
}
