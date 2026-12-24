package audio

import (
	"context"
	"errors"
	"io"
	"math"
	"path/filepath"
	"strings"

	"github.com/asari194617/audacity-tools/internal/batchrun"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/plugins"
)

type AudioUnitJob struct {
	Input        string                    `json:"input"`
	Output       string                    `json:"output"`
	Settings     plugins.AudioUnitSettings `json:"settings"`
	StartSeconds *float64                  `json:"start_seconds,omitempty"`
	EndSeconds   *float64                  `json:"end_seconds,omitempty"`
	DryRun       bool                      `json:"dry_run,omitempty"`
}

type AudioUnitResult struct {
	jobs.Outcome
	Requested    jobs.Artifacts `json:"requested"`
	Published    jobs.Artifacts `json:"published"`
	WAVExported  bool           `json:"wav_exported,omitempty"`
	Subtype      string         `json:"subtype,omitempty"`
	Manufacturer string         `json:"manufacturer,omitempty"`
	Frames       int64          `json:"frames,omitempty"`
	SampleRate   int            `json:"sample_rate,omitempty"`
	Channels     int            `json:"channels,omitempty"`
	DryRun       bool           `json:"dry_run,omitempty"`
}

// PluginInventory applies the same read policy as WAV and project file tools.
func (e *Engine) PluginInventory(ctx context.Context, request plugins.Request) (plugins.Inventory, error) {
	return plugins.Read(ctx, e.policy, request)
}

// ApplyAudioUnit renders a single system Audio Unit without opening an audio
// device. The result is a new float32 WAV and never modifies the source or a
// saved Audacity effect chain.
func (e *Engine) ApplyAudioUnit(ctx context.Context, job AudioUnitJob) (AudioUnitResult, error) {
	result, err := batchrun.WithSlot(ctx, e.slots, func(ctx context.Context) (AudioUnitResult, error) {
		ctx, cancel := context.WithTimeout(ctx, e.jobTimeout)
		defer cancel()
		return e.applyAudioUnit(ctx, job)
	})
	result.Outcome = jobs.NewOutcome(err)
	result.Requested.WAV = job.Output
	result.DryRun = job.DryRun
	result.Subtype = job.Settings.Subtype
	result.Manufacturer = job.Settings.Manufacturer
	if result.Manufacturer == "" {
		result.Manufacturer = "appl"
	}
	return result, err
}

func (e *Engine) applyAudioUnit(ctx context.Context, job AudioUnitJob) (AudioUnitResult, error) {
	var result AudioUnitResult
	if job.Input == "" || !strings.EqualFold(filepath.Ext(job.Output), ".wav") {
		return result, jobs.WithCode(jobs.InvalidJob, errors.New("supply a WAV input and a new .wav output path"))
	}
	input, w, err := e.openWAV(ctx, job.Input)
	if err != nil {
		return result, err
	}
	defer input.Close()
	start, end, err := frameRange(w, Job{StartSeconds: job.StartSeconds, EndSeconds: job.EndSeconds})
	if err != nil {
		return result, jobs.WithCode(jobs.InvalidJob, err)
	}
	result.SampleRate, result.Channels, result.Frames = w.rate, w.channels, end-start
	// Validate the destination and WAV dimensions before instantiating an effect.
	if err := e.policy.CheckDestination(job.Output); err != nil {
		return result, wavPublicationError(err)
	}
	if err := writeWaveHeader(io.Discard, w, result.Frames); err != nil {
		return result, jobs.WithCode(jobs.InvalidJob, err)
	}
	host, err := plugins.OpenAudioUnit(ctx, job.Settings, w.rate, w.channels)
	if err != nil {
		return result, err
	}
	defer host.Close()
	if job.DryRun {
		return result, ctx.Err()
	}
	w.dataOffset += start * int64(w.frameBytes())
	w.dataSize = result.Frames * int64(w.frameBytes())
	build := func(out io.Writer) error {
		if err := writeWaveHeader(out, w, result.Frames); err != nil {
			return err
		}
		data := io.NewSectionReader(input, w.dataOffset, w.dataSize)
		written := make([]byte, scanBlockFrames*w.channels*4)
		return scanSamples(ctx, data, w, func(_ wave, _ int64, block []float32) error {
			if err := host.Process(block); err != nil {
				return err
			}
			for i, sample := range block {
				if !finite(float64(sample)) {
					return errors.New("Audio Unit produced a non-finite sample")
				}
				le.PutUint32(written[i*4:], math.Float32bits(sample))
			}
			_, err := out.Write(written[:len(block)*4])
			return err
		})
	}
	if e.policy == nil {
		err = publishWAV(ctx, job.Output, build)
	} else {
		var output *filescope.Output
		output, err = e.policy.OpenOutput(job.Output)
		if err != nil {
			return result, wavPublicationError(err)
		}
		defer output.Close()
		err = publishScopedWAV(ctx, output, build)
	}
	if err != nil {
		return result, wavReadWriteError(err)
	}
	result.Published.WAV = job.Output
	result.WAVExported = true
	return result, nil
}
