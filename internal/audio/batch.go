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
	"sync"
)

type Job struct {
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
	Input      string `json:"input"`
	Output     string `json:"output"`
	Frames     int64  `json:"frames,omitempty"`
	Channels   int    `json:"channels,omitempty"`
	SampleRate int    `json:"sample_rate,omitempty"`
	Error      string `json:"error,omitempty"`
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

const (
	maxBatchJobs     = 256
	maxBatchWorkers  = 16
	defaultWorkers   = 4
	maxEffectsPerJob = 24
)

type Limits struct {
	MaxJobsPerBatch    int `json:"max_jobs_per_batch"`
	MaxWorkersPerBatch int `json:"max_workers_per_batch"`
	DefaultWorkers     int `json:"default_workers"`
	ConcurrentJobs     int `json:"concurrent_jobs"`
	MaxEffectsPerJob   int `json:"max_effects_per_job"`
	MaxChannels        int `json:"max_channels"`
	MaxSampleRateHz    int `json:"max_sample_rate_hz"`
}

type Engine struct {
	slots chan struct{}
	run   func(context.Context, Job) (JobResult, error)
}

func NewEngine() *Engine {
	return &Engine{slots: make(chan struct{}, min(maxBatchWorkers, runtime.GOMAXPROCS(0))), run: processFile}
}

func (e *Engine) Limits() Limits {
	return Limits{
		MaxJobsPerBatch: maxBatchJobs, MaxWorkersPerBatch: maxBatchWorkers, DefaultWorkers: defaultWorkers,
		ConcurrentJobs: cap(e.slots), MaxEffectsPerJob: maxEffectsPerJob,
		MaxChannels: maxWaveChannels, MaxSampleRateHz: maxWaveSampleRate,
	}
}

func (e *Engine) Run(ctx context.Context, batch Batch) (BatchResult, error) {
	if len(batch.Jobs) < 1 || len(batch.Jobs) > maxBatchJobs {
		return BatchResult{}, errors.New("provide 1–256 jobs")
	}
	if batch.Workers < 0 || batch.Workers > maxBatchWorkers {
		return BatchResult{}, errors.New("workers must be between 1 and 16, or 0 for the default")
	}
	if err := checkOutputs(batch.Jobs); err != nil {
		return BatchResult{}, err
	}
	workers := batch.Workers
	if workers == 0 {
		workers = defaultWorkers
	}
	workers = min(workers, cap(e.slots), len(batch.Jobs))
	result := BatchResult{Jobs: make([]JobResult, len(batch.Jobs))}
	queue := make(chan int, len(batch.Jobs))
	for index := range batch.Jobs {
		queue <- index
	}
	close(queue)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for index := range queue {
				job := batch.Jobs[index]
				out, err := e.runWithSlot(ctx, job)
				if err != nil {
					out = JobResult{Input: job.Input, Output: job.Output, Error: err.Error()}
				}
				result.Jobs[index] = out
			}
		})
	}
	wg.Wait()
	return result, nil
}

func (e *Engine) runWithSlot(ctx context.Context, job Job) (JobResult, error) {
	select {
	case <-ctx.Done():
		return JobResult{}, ctx.Err()
	case e.slots <- struct{}{}:
		defer func() { <-e.slots }()
		if err := ctx.Err(); err != nil {
			return JobResult{}, err
		}
		return e.run(ctx, job)
	}
}

func checkOutputs(jobs []Job) error {
	seen := make(map[string]struct{}, len(jobs))
	for _, job := range jobs {
		if job.Output == "" {
			continue
		}
		path, err := filepath.Abs(job.Output)
		if err != nil {
			return err
		}
		if parent, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
			path = filepath.Join(parent, filepath.Base(path))
		}
		if _, exists := seen[path]; exists {
			return fmt.Errorf("duplicate output path %q", job.Output)
		}
		seen[path] = struct{}{}
	}
	return nil
}

func processFile(ctx context.Context, job Job) (JobResult, error) {
	if job.Input == "" || !strings.EqualFold(filepath.Ext(job.Output), ".wav") {
		return JobResult{}, errors.New("supply an input file and a new .wav output path")
	}
	if len(job.Effects) > maxEffectsPerJob {
		return JobResult{}, errors.New("at most 24 effects per job are supported")
	}
	info, err := os.Stat(job.Input)
	if err != nil {
		return JobResult{}, err
	}
	if !info.Mode().IsRegular() {
		return JobResult{}, errors.New("input must be a regular file")
	}
	in, err := os.Open(job.Input)
	if err != nil {
		return JobResult{}, err
	}
	defer in.Close()
	w, err := readWave(in, info.Size())
	if err != nil {
		return JobResult{}, err
	}
	start, end, err := frameRange(w, job)
	if err != nil {
		return JobResult{}, err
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
	for _, effect := range job.Effects {
		step, err := makeStage(effect, w, frames)
		if err != nil {
			return JobResult{}, fmt.Errorf("%s: %w", effect.Type, err)
		}
		chain = append(chain, step)
	}
	if _, err := in.Seek(w.dataOffset+start*int64(w.frameBytes()), io.SeekStart); err != nil {
		return JobResult{}, err
	}
	err = publishWAV(ctx, job.Output, func(out io.Writer) error {
		return render(ctx, in, out, w, frames, chain)
	})
	if err != nil {
		return JobResult{}, err
	}
	return JobResult{Input: job.Input, Output: job.Output, Frames: frames, Channels: w.channels, SampleRate: w.rate}, nil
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
	file, err := os.CreateTemp(filepath.Dir(path), ".audacity-mcp-*.wav")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := build(file); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// The rename equivalent below atomically publishes a new path only.
	// The temporary file shares the output directory and filesystem.
	if err := os.Link(file.Name(), path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("output already exists: %s", path)
		}
		return err
	}
	return nil
}

func render(ctx context.Context, in io.Reader, out io.Writer, w wave, frames int64, chain []stage) error {
	if err := writeWaveHeader(out, w.channels, w.rate, frames); err != nil {
		return err
	}
	const blockFrames = 4096
	raw := make([]byte, blockFrames*w.frameBytes())
	samples := make([]float32, blockFrames*w.channels)
	written := make([]byte, len(samples)*4)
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
	}
	return nil
}
