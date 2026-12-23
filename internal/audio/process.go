package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"

	"github.com/asari194617/audacity-tools/internal/codecs"
	"github.com/asari194617/audacity-tools/internal/diagnostic"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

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

func validateJob(job Job) error {
	if job.Input == "" || (!isWAVOutput(job.Output) && !codecs.IsCompressedOutput(job.Output)) {
		return jobs.WithCode(jobs.InvalidJob, errors.New("supply an input file and a supported new audio output path (.wav, .mp3, .flac, .ogg, .oga, .opus, .aac or .m4a)"))
	}
	if len(job.Effects) > MaxEffects {
		return jobs.WithCode(jobs.InvalidJob, fmt.Errorf("at most %d effects per job are supported", MaxEffects))
	}
	if err := ValidateExport(job.Export, EncodingFloat32, codecs.IsCompressedOutput(job.Output)); err != nil {
		return jobs.WithCode(jobs.InvalidJob, err)
	}
	if err := validateNormalization(job.Normalization); err != nil {
		return jobs.WithCode(jobs.InvalidJob, err)
	}
	return nil
}

func (e *Engine) processFile(ctx context.Context, job Job) (JobResult, error) {
	if err := ctx.Err(); err != nil {
		return JobResult{}, err
	}
	if job.Generator != nil {
		return e.generateWAV(ctx, job)
	}
	if err := validateJob(job); err != nil {
		return JobResult{}, err
	}
	if codecs.IsCompressedOutput(job.Output) {
		if err := codecs.ValidateOutputOptions(ctx, job.Output, job.Export.CodecOptions()); err != nil {
			return JobResult{}, err
		}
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
	in, w, closeInput, err := e.openAudio(ctx, job.Input)
	if err != nil {
		return JobResult{}, err
	}
	defer closeInput()
	start, end, err := frameRange(w, job)
	if err != nil {
		return JobResult{}, jobs.WithCode(jobs.InvalidJob, err)
	}
	var source io.ReaderAt = in
	if len(job.RangeEdits) != 0 {
		pieces, frames, planErr := buildTimeline(w, start, end, job.RangeEdits)
		if planErr != nil {
			return JobResult{}, jobs.WithCode(jobs.InvalidJob, planErr)
		}
		source = newTimelineReader(in, pieces)
		w.dataOffset = 0
		w.dataSize = frames * int64(w.frameBytes())
		start, end = 0, frames
	}
	frames := end - start
	previewStart, previewEnd, err := previewRange(w.rate, frames, job.Preview)
	if err != nil {
		return JobResult{}, jobs.WithCode(jobs.InvalidJob, err)
	}
	var export *exportPlan
	if job.Export != nil {
		plan, err := planJobExport(w, previewStart, previewEnd, job.Export, job.Output)
		if err != nil {
			return JobResult{}, jobs.WithCode(jobs.InvalidJob, err)
		}
		export = &plan
	}
	clip := wavClip{source: source, format: w, start: start, frames: frames, effects: job.Effects}
	var normalization *NormalizationResult
	build := func(out io.Writer) error {
		var err error
		normalization, err = clip.render(ctx, out, previewStart, previewEnd, job.Normalization, export)
		return wavReadWriteError(err)
	}
	build = audioOutputBuilder(ctx, job.Output, job.Export, build)
	if output == nil {
		err = publishWAV(ctx, job.Output, build)
	} else {
		err = publishScopedWAV(ctx, output, build)
	}
	if err != nil {
		return JobResult{}, err
	}
	result := JobResult{
		Input: job.Input, Output: job.Output, Frames: previewEnd - previewStart, Channels: w.channels, SampleRate: w.rate,
		Normalization: normalization,
	}
	if export != nil {
		info := export.info().ForDestination(job.Output)
		result.Export = &info
		result.Frames, result.Channels, result.SampleRate = info.Frames, info.Channels, info.SampleRate
		previewStart, previewEnd = export.start, export.end
	}
	if job.Preview != nil {
		result.Preview = &PreviewResult{StartFrame: previewStart, EndFrame: previewEnd}
	}
	return result, nil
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
