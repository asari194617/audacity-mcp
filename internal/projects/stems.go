package projects

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"

	"github.com/asari194617/audacity-tools/internal/batchrun"
	"github.com/asari194617/audacity-tools/internal/diagnostic"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/progress"
)

type StemBatch struct {
	Input           string `json:"input"`
	Stems           []Stem `json:"stems"`
	RecoverAutosave bool   `json:"recover_autosave,omitempty"`
	Workers         int    `json:"workers,omitempty"`
}

type Stem struct {
	ID        string `json:"id,omitempty" jsonschema:"Caller-provided correlation ID echoed in the result."`
	Track     *int   `json:"track"`
	OutputWAV string `json:"output_wav"`
}

type StemBatchResult struct {
	jobs.Outcome
	SampleRate float64      `json:"sample_rate,omitempty"`
	Frames     int64        `json:"frames,omitempty" jsonschema:"Common frame count from project time zero."`
	Channels   int          `json:"channels,omitempty"`
	Jobs       []StemResult `json:"jobs"`
}

type StemResult struct {
	jobs.JobOutcome
	Track       int  `json:"track"`
	WAVExported bool `json:"wav_exported,omitempty" jsonschema:"A WAV was published. Used in reduced-detail mode."`
}

func (e *Engine) validateStems(batch StemBatch) error {
	if len(batch.Stems) < MinJobs || len(batch.Stems) > MaxJobs {
		return fmt.Errorf("provide %d–%d stems", MinJobs, MaxJobs)
	}
	if batch.Workers < 0 || batch.Workers > MaxWorkers {
		return fmt.Errorf("workers must be 1–%d, or zero for the default", MaxWorkers)
	}
	if err := validateJob(Job{Input: batch.Input}); err != nil {
		return err
	}
	seen := make(map[int]bool)
	paths := make([]Job, len(batch.Stems))
	paths[0].Input = batch.Input
	for i, stem := range batch.Stems {
		if stem.Track == nil || *stem.Track < 0 || *stem.Track > math.MaxInt32 || stem.OutputWAV == "" {
			return fmt.Errorf("stem %d requires a nonnegative audio track index and output_wav", i+1)
		}
		if seen[*stem.Track] {
			return fmt.Errorf("duplicate audio track index in stem %d", i+1)
		}
		seen[*stem.Track] = true
		paths[i].OutputWAV = stem.OutputWAV
	}
	return checkDestinations(paths, e.policy)
}

func completeStem(index int, stem Stem, result StemResult, err error) StemResult {
	return StemResult{
		JobOutcome: jobs.Complete(index, stem.ID, jobs.Artifacts{WAV: stem.OutputWAV}, result.Published, err),
		Track:      *stem.Track,
	}
}

func (e *Engine) ExportStems(ctx context.Context, batch StemBatch) (StemBatchResult, error) {
	if err := e.validateStems(batch); err != nil {
		err = jobs.WithCode(jobs.InvalidBatch, err)
		return StemBatchResult{Outcome: jobs.NewOutcome(err), Jobs: []StemResult{}}, err
	}
	fail := func(err error) (StemBatchResult, error) {
		results := make([]StemResult, len(batch.Stems))
		for i, stem := range batch.Stems {
			results[i] = completeStem(i, stem, StemResult{}, err)
		}
		return StemBatchResult{Outcome: jobs.NewOutcome(err), Jobs: results}, err
	}
	worker, err := e.readyWorker(ctx)
	if err != nil {
		return fail(err)
	}
	scratch, err := os.MkdirTemp("", "audacity-stems-")
	if err != nil {
		return fail(diagnostic.FileError("create stem scratch directory", err))
	}
	defer os.RemoveAll(scratch)

	// Freeze committed SQLite data once, including WAL pages. Each render
	// gets an independent copy of that snapshot and its own worker deadline.
	snapshot := filepath.Join(scratch, "snapshot.aup4")
	description, err := batchrun.WithSlot(ctx, e.slots, func(ctx context.Context) (JobResult, error) {
		return e.prepareStems(ctx, worker, scratch, snapshot, batch)
	})
	if err != nil {
		return fail(err)
	}
	workers := batch.Workers
	if workers == 0 {
		workers = DefaultWorkers
	}
	responseBytes := min(maxWorkerResponseBytes, batchResponseBytes/len(batch.Stems))
	results := batchrun.Run(ctx, e.slots, workers, batch.Stems, func(ctx context.Context, stem Stem) (StemResult, error) {
		if *stem.Track >= len(description.Tracks) {
			return StemResult{}, jobs.WithCode(jobs.InvalidJob, errors.New("stem track is outside the project's audio tracks"))
		}
		job := Job{Input: snapshot, RecoverAutosave: batch.RecoverAutosave, OutputWAV: stem.OutputWAV}
		return e.exportStem(ctx, worker, responseBytes, job, *stem.Track, description)
	}, completeStem)
	return StemBatchResult{
		Outcome: jobs.Summarize(results), Jobs: results,
		SampleRate: description.SampleRate, Frames: description.stem.Frames, Channels: description.stem.Channels,
	}, nil
}

func (e *Engine) prepareStems(ctx context.Context, worker, scratch, snapshot string, batch StemBatch) (JobResult, error) {
	ctx, cancel := context.WithTimeout(ctx, e.jobTimeout)
	defer cancel()
	inspection, err := os.MkdirTemp(scratch, "inspect-")
	if err != nil {
		return JobResult{}, diagnostic.FileError("create stem inspection directory", err)
	}
	defer os.RemoveAll(inspection)
	var source string
	if e.policy == nil {
		source, err = localProjectInput(batch.Input)
	} else {
		source = filepath.Join(inspection, "source"+filepath.Ext(batch.Input))
		err = copyScopedProject(ctx, e.policy, batch.Input, source)
	}
	if err != nil {
		return JobResult{}, jobs.InputError(err)
	}
	description, err := e.executeWorker(ctx, worker, inspection, maxWorkerResponseBytes, workerRequest{
		Input: source, StagedProject: filepath.Join(inspection, "inspect.aup4"),
		RecoverAutosave: batch.RecoverAutosave, StemSnapshot: snapshot,
	})
	if err != nil {
		return JobResult{}, err
	}
	format := description.stem
	if format == nil || format.Track != nil || (format.Channels != 1 && format.Channels != 2) {
		return JobResult{}, jobs.WithCode(jobs.WorkerUnavailable, errors.New("use a project worker with stem export support"))
	}
	if format.Frames <= 0 {
		return JobResult{}, jobs.WithCode(jobs.InvalidJob, errors.New("project has no positive duration to export"))
	}
	return description, nil
}

func (e *Engine) exportStem(ctx context.Context, worker string, responseBytes int, job Job, track int, description JobResult) (result StemResult, err error) {
	ctx, cancel := context.WithTimeout(ctx, e.jobTimeout)
	defer cancel()
	if err := validateJob(job); err != nil {
		return result, jobs.WithCode(jobs.InvalidJob, err)
	}
	scratch, err := os.MkdirTemp("", "audacity-stem-")
	if err != nil {
		return result, diagnostic.FileError("create stem scratch directory", err)
	}
	defer os.RemoveAll(scratch)
	wav, err := prepareOutput(e.policy, scratch, job.OutputWAV, "staged.wav", "stage scoped WAV output")
	if err != nil {
		return result, publicationError(err)
	}
	defer wav.close()
	request := makeWorkerRequest(job, job.Input, filepath.Join(scratch, "staged.aup4"), wav.path)
	request.StemTrack, request.ReportExport = &track, progress.Enabled(ctx)
	rendered, err := e.executeWorker(ctx, worker, scratch, responseBytes, request)
	if err != nil {
		return result, err
	}
	// An older protocol-1 worker can silently ignore stem_track and produce a mix.
	format := rendered.stem
	if format == nil || format.Track == nil || *format.Track != track || rendered.SampleRate != description.SampleRate ||
		format.Frames != description.stem.Frames || format.Channels != description.stem.Channels {
		return result, jobs.WithCode(jobs.WorkerFailed, errors.New("worker did not confirm the requested track and stem format"))
	}
	progress.Report(ctx, progress.Publishing, 0)
	if err := publishWorkerOutput(ctx, wav.path, job.OutputWAV, wav.scope); err != nil {
		return result, publicationError(err)
	}
	result.Published.WAV = job.OutputWAV
	return result, nil
}
