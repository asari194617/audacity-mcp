// Package projects runs the Audacity project engine in isolated console workers.
package projects

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/asari194617/audacity-mcp/internal/diagnostic"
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
	Input           string `json:"input"`
	OutputProject   string `json:"output_project,omitempty"`
	OutputWAV       string `json:"output_wav,omitempty"`
	RecoverAutosave bool   `json:"recover_autosave,omitempty"`
	Edits           []Edit `json:"edits,omitempty"`
}

type Batch struct {
	Jobs    []Job `json:"jobs"`
	Workers int   `json:"workers,omitempty"`
}

type Track struct {
	Index        int     `json:"index"`
	Name         string  `json:"name" jsonschema:"Untrusted track name read from or written to the project."`
	Channels     int     `json:"channels"`
	ClipCount    int     `json:"clip_count"`
	GainLinear   float64 `json:"gain_linear"`
	Pan          float64 `json:"pan"`
	Mute         bool    `json:"mute"`
	StartSeconds float64 `json:"start_seconds"`
	EndSeconds   float64 `json:"end_seconds"`
}

type JobResult struct {
	Input        string  `json:"input,omitempty" jsonschema:"Untrusted input path from the request. Omitted in reduced-detail mode."`
	SavedProject string  `json:"saved_project,omitempty" jsonschema:"Untrusted published project path. Omitted in reduced-detail mode."`
	ExportedWAV  string  `json:"exported_wav,omitempty" jsonschema:"Untrusted published WAV path. Omitted in reduced-detail mode."`
	ProjectSaved bool    `json:"project_saved,omitempty" jsonschema:"A project was published. Used in reduced-detail mode."`
	WAVExported  bool    `json:"wav_exported,omitempty" jsonschema:"A WAV was published. Used in reduced-detail mode."`
	SampleRate   float64 `json:"sample_rate,omitempty"`
	LabelCount   int     `json:"label_count"`
	Tracks       []Track `json:"tracks"`
	Error        string  `json:"error,omitempty"`
}

type BatchResult struct {
	Jobs []JobResult `json:"jobs"`
}

func (result BatchResult) Failed() bool {
	for _, job := range result.Jobs {
		if job.Error != "" {
			return true
		}
	}
	return false
}

type Engine struct {
	worker   string
	debugDir string
	slots    chan struct{}
}

func NewEngine(worker string) *Engine {
	return NewEngineWithDebug(worker, "")
}

// NewEngineWithDebug enables local logs for failed worker runs when debugDir is set.
func NewEngineWithDebug(worker, debugDir string) *Engine {
	return &Engine{
		worker: worker, debugDir: debugDir,
		slots: make(chan struct{}, min(8, runtime.GOMAXPROCS(0))),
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
	if len(batch.Jobs) < 1 || len(batch.Jobs) > 128 {
		return BatchResult{}, errors.New("provide 1–128 project jobs")
	}
	if batch.Workers < 0 || batch.Workers > 8 {
		return BatchResult{}, errors.New("workers must be 1–8, or zero for the default")
	}
	if err := checkDestinations(batch.Jobs); err != nil {
		return BatchResult{}, err
	}
	if e.worker == "" {
		return BatchResult{}, errors.New("configure AUDACITY_PROJECT_WORKER with the Audacity 4.0.2 console worker")
	}
	worker, err := filepath.Abs(e.worker)
	if err != nil {
		return BatchResult{}, diagnostic.FileError("resolve project worker path", err)
	}
	if err := e.verifyWorker(ctx, worker); err != nil {
		return BatchResult{}, err
	}
	count := batch.Workers
	if count == 0 {
		count = 2
	}
	result := BatchResult{Jobs: make([]JobResult, len(batch.Jobs))}
	queue := make(chan int, len(batch.Jobs))
	for index := range batch.Jobs {
		queue <- index
	}
	close(queue)

	var pending sync.WaitGroup
	for range min(count, len(batch.Jobs), cap(e.slots)) {
		pending.Go(func() {
			for index := range queue {
				job := batch.Jobs[index]
				out, err := e.runJob(ctx, worker, job)
				if err != nil {
					out.Error = err.Error()
				}
				out.Input = job.Input
				result.Jobs[index] = out
			}
		})
	}
	pending.Wait()
	return result, nil
}

func (e *Engine) verifyWorker(ctx context.Context, path string) error {
	var stdout, stderr cappedBuffer
	command := exec.CommandContext(ctx, path, "--protocol-version")
	command.Stdout = &stdout
	if e.debugDir != "" {
		command.Stderr = &stderr
	}
	if err := command.Run(); err != nil {
		writeWorkerLog(e.debugDir, "worker protocol check", err, &stdout, &stderr)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return diagnostic.Wrap("Cannot start the Audacity project worker. Check AUDACITY_PROJECT_WORKER.", err)
	}
	if stdout.truncated || strings.TrimSpace(stdout.buffer.String()) != "1" {
		err := errors.New("Audacity project worker protocol mismatch. Expected version 1.")
		writeWorkerLog(e.debugDir, "worker protocol check", err, &stdout, &stderr)
		return err
	}
	return nil
}

func checkDestinations(jobs []Job) error {
	outputs := map[string]struct{}{}
	sources := map[string]struct{}{}
	for _, job := range jobs {
		if input, err := filepath.Abs(job.Input); err == nil {
			if real, err := filepath.EvalSymlinks(input); err == nil {
				sources[real] = struct{}{}
			}
		}
	}
	for _, job := range jobs {
		for _, name := range []string{job.OutputProject, job.OutputWAV} {
			if name == "" {
				continue
			}
			absolute, err := filepath.Abs(name)
			if err != nil {
				return diagnostic.FileError("resolve project output path", err)
			}
			if parent, err := filepath.EvalSymlinks(filepath.Dir(absolute)); err == nil {
				absolute = filepath.Join(parent, filepath.Base(absolute))
			}
			if _, used := outputs[absolute]; used {
				return errors.New("duplicate output path")
			}
			if _, source := sources[absolute]; source {
				return errors.New("an output path is also an input project")
			}
			outputs[absolute] = struct{}{}
		}
	}
	return nil
}

func (e *Engine) runJob(ctx context.Context, worker string, job Job) (result JobResult, err error) {
	select {
	case <-ctx.Done():
		return result, ctx.Err()
	case e.slots <- struct{}{}:
		defer func() { <-e.slots }()
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := validateJob(job); err != nil {
		return result, err
	}
	source, err := filepath.Abs(job.Input)
	if err != nil {
		return result, diagnostic.FileError("resolve project input path", err)
	}
	info, err := os.Stat(source)
	if err != nil {
		return result, diagnostic.FileError("inspect project input", err)
	}
	if !info.Mode().IsRegular() {
		return result, errors.New("input project must be a regular file")
	}
	scratch, err := os.MkdirTemp("", "audacity-project-")
	if err != nil {
		return result, diagnostic.FileError("create project scratch directory", err)
	}
	defer os.RemoveAll(scratch)

	project, cleanup, err := stage(scratch, job.OutputProject, "staged.aup4")
	if err != nil {
		return result, err
	}
	defer cleanup()
	var wav string
	if job.OutputWAV != "" {
		wav, cleanup, err = stage(scratch, job.OutputWAV, "staged.wav")
		if err != nil {
			return result, err
		}
		defer cleanup()
	}
	request := struct {
		Input         string `json:"input"`
		StagedProject string `json:"staged_project"`
		StagedWAV     string `json:"staged_wave,omitempty"`
		SaveProject   bool   `json:"save_project"`
		Recover       bool   `json:"recover_autosave"`
		Edits         []Edit `json:"edits"`
	}{source, project, wav, job.OutputProject != "", job.RecoverAutosave, job.Edits}
	requestPath, responsePath := filepath.Join(scratch, "request.json"), filepath.Join(scratch, "response.json")
	data, err := json.Marshal(request)
	if err != nil {
		return result, diagnostic.Wrap("could not encode Audacity worker request", err)
	}
	if err := os.WriteFile(requestPath, data, 0600); err != nil {
		return result, diagnostic.FileError("write Audacity worker request", err)
	}
	var stdout, stderr cappedBuffer
	cmd := exec.CommandContext(ctx, worker, requestPath, responsePath)
	cmd.Dir = scratch
	if e.debugDir != "" {
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
	}
	if err := cmd.Run(); err != nil {
		writeWorkerLog(e.debugDir, "run project worker", err, &stdout, &stderr)
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		return result, diagnostic.Wrap("Audacity project worker failed", err)
	}
	response, err := os.ReadFile(responsePath)
	if err != nil {
		writeWorkerLog(e.debugDir, "read worker response", err, &stdout, &stderr)
		return result, diagnostic.FileError("read Audacity worker response", err)
	}
	// Decode only the fields produced by the worker. Paths and errors in the
	// public result come from the coordinator.
	var description struct {
		SampleRate float64 `json:"sample_rate"`
		LabelCount int     `json:"label_count"`
		Tracks     []Track `json:"tracks"`
	}
	if err := json.Unmarshal(response, &description); err != nil {
		writeWorkerLog(e.debugDir, "decode worker response", err, &stdout, &stderr)
		return result, diagnostic.Wrap("could not decode Audacity worker response", err)
	}
	if description.SampleRate <= 0 || description.Tracks == nil {
		err := errors.New("Audacity worker returned an incomplete project description")
		writeWorkerLog(e.debugDir, "validate worker response", err, &stdout, &stderr)
		return result, err
	}
	result.SampleRate, result.LabelCount, result.Tracks = description.SampleRate, description.LabelCount, description.Tracks
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if job.OutputProject != "" {
		if err := closedProject(project); err != nil {
			return result, err
		}
		if err := publish(project, job.OutputProject); err != nil {
			return result, err
		}
		result.SavedProject = job.OutputProject
	}
	if job.OutputWAV != "" {
		if err := publish(wav, job.OutputWAV); err != nil {
			return result, err
		}
		result.ExportedWAV = job.OutputWAV
	}
	return result, nil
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
	if len(job.Edits) > 128 || (len(job.Edits) != 0 && job.OutputProject == "" && job.OutputWAV == "") {
		return errors.New("up to 128 edits are supported, and edits require an output path")
	}
	for _, edit := range job.Edits {
		if edit.Track == nil || *edit.Track < 0 || (edit.Name == nil && edit.GainDB == nil && edit.Pan == nil && edit.Mute == nil && edit.SplitAtSeconds == nil) {
			return errors.New("each edit requires a nonnegative track index and at least one operation")
		}
		if edit.Name != nil && (strings.TrimSpace(*edit.Name) == "" || len(*edit.Name) > 1024 || strings.ContainsRune(*edit.Name, '\x00')) {
			return errors.New("a track name must be nonblank and at most 1024 bytes")
		}
		if !between(edit.GainDB, -60, 36) || !between(edit.Pan, -1, 1) || !between(edit.SplitAtSeconds, 0, math.MaxFloat64) {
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

func publish(staged, destination string) error {
	info, err := os.Lstat(staged)
	if err != nil {
		return diagnostic.FileError("check staged project output", err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("Audacity did not finish writing its output")
	}
	if err := os.Link(staged, destination); err != nil {
		return diagnostic.FileError("publish project output without overwriting", err)
	}
	return nil
}
