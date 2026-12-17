// Package projects runs the Audacity project engine in isolated console workers.
package projects

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/asari194617/audacity-mcp/internal/filescope"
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
	Name         string  `json:"name"`
	Channels     int     `json:"channels"`
	ClipCount    int     `json:"clip_count"`
	GainLinear   float64 `json:"gain_linear"`
	Pan          float64 `json:"pan"`
	Mute         bool    `json:"mute"`
	StartSeconds float64 `json:"start_seconds"`
	EndSeconds   float64 `json:"end_seconds"`
}

type JobResult struct {
	Input        string  `json:"input"`
	SavedProject string  `json:"saved_project,omitempty"`
	ExportedWAV  string  `json:"exported_wav,omitempty"`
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
	policy *filescope.Policy
	worker string
	slots  chan struct{}
}

func NewEngine(worker string) *Engine {
	return NewEngineWithScope(worker, nil)
}

func NewEngineWithScope(worker string, policy *filescope.Policy) *Engine {
	return &Engine{policy: policy, worker: worker, slots: make(chan struct{}, min(8, runtime.GOMAXPROCS(0)))}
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
	if err := checkDestinations(batch.Jobs, e.policy != nil); err != nil {
		return BatchResult{}, err
	}
	worker, err := filepath.Abs(e.worker)
	if err != nil {
		return BatchResult{}, err
	}
	if err := verifyWorker(ctx, worker); err != nil {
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

func verifyWorker(ctx context.Context, path string) error {
	if path == "" {
		return errors.New("configure AUDACITY_PROJECT_WORKER with the Audacity 4.0.2 console worker")
	}
	var stdout, stderr cappedBuffer
	command := exec.CommandContext(ctx, path, "--protocol-version")
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("cannot start the Audacity project worker; set AUDACITY_PROJECT_WORKER to its executable: %w", workerFailure(ctx, err, &stderr))
	}
	if strings.TrimSpace(stdout.String()) != "1" {
		return errors.New("Audacity project worker protocol mismatch; expected version 1")
	}
	return nil
}

func checkDestinations(jobs []Job, scoped bool) error {
	outputs := map[string]struct{}{}
	sources := map[string]struct{}{}
	for _, job := range jobs {
		if input, err := filepath.Abs(job.Input); err == nil {
			if scoped {
				sources[input] = struct{}{}
			} else if real, err := filepath.EvalSymlinks(input); err == nil {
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
				return err
			}
			if !scoped {
				if parent, err := filepath.EvalSymlinks(filepath.Dir(absolute)); err == nil {
					absolute = filepath.Join(parent, filepath.Base(absolute))
				}
			}
			if _, used := outputs[absolute]; used {
				return fmt.Errorf("duplicate output path %q", name)
			}
			if _, source := sources[absolute]; source {
				return fmt.Errorf("an output path is also an input project: %q", name)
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
	var source string
	if e.policy == nil {
		source, err = localProjectInput(job.Input)
		if err != nil {
			return result, err
		}
	}
	scratch, err := os.MkdirTemp("", "audacity-project-")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(scratch)

	var project, wav string
	var projectOutput, waveOutput *filescope.Output
	if e.policy == nil {
		var cleanup func()
		project, cleanup, err = stage(scratch, job.OutputProject, "staged.aup4")
		if err != nil {
			return result, err
		}
		defer cleanup()
		if job.OutputWAV != "" {
			wav, cleanup, err = stage(scratch, job.OutputWAV, "staged.wav")
			if err != nil {
				return result, err
			}
			defer cleanup()
		}
	} else {
		if job.OutputProject != "" {
			projectOutput, err = e.policy.OpenOutput(job.OutputProject)
			if err != nil {
				return result, err
			}
			defer projectOutput.Close()
			if err := projectOutput.CheckNew(sqliteSidecars...); err != nil {
				return result, err
			}
		}
		if job.OutputWAV != "" {
			waveOutput, err = e.policy.OpenOutput(job.OutputWAV)
			if err != nil {
				return result, err
			}
			defer waveOutput.Close()
			if err := waveOutput.CheckNew(); err != nil {
				return result, err
			}
			wav = filepath.Join(scratch, "staged.wav")
		}
		source = filepath.Join(scratch, "source"+strings.ToLower(filepath.Ext(job.Input)))
		if err := copyScopedProject(ctx, e.policy, job.Input, source); err != nil {
			return result, err
		}
		project = filepath.Join(scratch, "staged.aup4")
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
		return result, err
	}
	if err := os.WriteFile(requestPath, data, 0600); err != nil {
		return result, err
	}
	var logs cappedBuffer
	cmd := exec.CommandContext(ctx, worker, requestPath, responsePath)
	cmd.Dir = scratch
	cmd.Stdout, cmd.Stderr = io.Discard, &logs
	if err := cmd.Run(); err != nil {
		return result, workerFailure(ctx, err, &logs)
	}
	response, err := os.ReadFile(responsePath)
	if err != nil {
		return result, fmt.Errorf("read Audacity worker response: %w", err)
	}
	if err := json.Unmarshal(response, &result); err != nil {
		return result, fmt.Errorf("decode Audacity worker response: %w", err)
	}
	if result.SampleRate <= 0 || result.Tracks == nil {
		return JobResult{}, errors.New("Audacity worker returned an incomplete project description")
	}
	result.SavedProject, result.ExportedWAV, result.Error = "", "", ""
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if job.OutputProject != "" {
		if err := closedProject(project); err != nil {
			return result, err
		}
		if err := publishOutput(ctx, project, job.OutputProject, projectOutput, sqliteSidecars...); err != nil {
			return result, err
		}
		result.SavedProject = job.OutputProject
	}
	if job.OutputWAV != "" {
		if err := publishOutput(ctx, wav, job.OutputWAV, waveOutput); err != nil {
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
			err = fmt.Errorf("output already exists: %s", output)
		}
		return "", nil, err
	}
	dir, err := os.MkdirTemp(filepath.Dir(output), ".audacity-project-")
	if err != nil {
		return "", nil, err
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	return filepath.Join(absolute, basename), func() { os.RemoveAll(dir) }, nil
}

func closedProject(path string) error {
	if pending, err := os.Stat(path + "-wal"); err == nil {
		if pending.Size() != 0 {
			return errors.New("Audacity did not checkpoint the saved project")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func localProjectInput(path string) (string, error) {
	source, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(source)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("input project must be a regular file")
	}
	return source, nil
}

func publishOutput(ctx context.Context, staged, destination string, output *filescope.Output, sidecars ...string) error {
	info, err := os.Lstat(staged)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("Audacity did not finish writing its output")
	}
	if output != nil {
		file, err := os.Open(staged)
		if err != nil {
			return err
		}
		defer file.Close()
		return output.Publish(ctx, func(dst io.Writer) error {
			return copyWithContext(ctx, dst, file)
		}, sidecars...)
	}
	if err := os.Link(staged, destination); err != nil {
		return fmt.Errorf("publish %q without overwriting: %w", destination, err)
	}
	return nil
}

type cappedBuffer struct{ bytes.Buffer }

func (b *cappedBuffer) Write(p []byte) (int, error) {
	remaining := 8192 - b.Len()
	if remaining > 0 {
		_, _ = b.Buffer.Write(p[:min(len(p), remaining)])
	}
	return len(p), nil
}

func workerFailure(ctx context.Context, err error, stderr *cappedBuffer) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if message := strings.TrimSpace(stderr.String()); message != "" {
		return fmt.Errorf("%w: %s", err, message)
	}
	return err
}
