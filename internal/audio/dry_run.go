package audio

import (
	"context"
	"io"

	"github.com/asari194617/audacity-tools/internal/codecs"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

// validateWAV uses the same header scan, frame rounding, effect constructors and
// RIFF size limit as processing. Compressed inputs require private decoding
// to obtain an accurate frame count; no caller output is staged.
func (e *Engine) validateWAV(ctx context.Context, job Job) (JobResult, error) {
	if job.Generator != nil {
		return e.validateGeneration(ctx, job)
	}
	var result JobResult
	var validation jobs.Validation
	validation.Record("parameters", validateJob(job))
	if job.Output != "" {
		validation.Destination("wav_destination", e.policy.CheckDestination(job.Output))
	}
	if codecs.IsCompressedOutput(job.Output) {
		validation.Record("codec_output", codecs.ValidateOutputOptions(ctx, job.Output, job.Export.CodecOptions()))
	}
	_, w, closeInput, err := e.openAudio(ctx, job.Input)
	if codecs.IsCompressedInput(job.Input) {
		validation.Record("audio_decode", err)
	} else {
		validation.Record("wav_header", err)
	}
	if err != nil {
		validation.Skip("trim", "prerequisite_failed")
		if len(job.RangeEdits) > 0 {
			validation.Skip("range_edits", "prerequisite_failed")
		}
		validation.Skip("effects", "prerequisite_failed")
		skipWAVOutput(&validation, job.Preview, job.Export)
	} else {
		closeInput()
		result.SampleRate, result.Channels = w.rate, w.channels
		// Effect parameters can still be checked with the source duration
		// if the requested trim or output path is invalid.
		effectFrames := w.frames()
		start, end, trimErr := frameRange(w, job)
		if trimErr != nil {
			validation.Record("trim", jobs.WithCode(jobs.InvalidJob, trimErr))
			if len(job.RangeEdits) > 0 {
				validation.Skip("range_edits", "prerequisite_failed")
			}
			skipWAVOutput(&validation, job.Preview, job.Export)
		} else {
			effectFrames = end - start
			validation.Record("trim", nil)
			var rangeErr error
			if len(job.RangeEdits) > 0 {
				var editedFrames int64
				_, editedFrames, rangeErr = buildTimeline(w, start, end, job.RangeEdits)
				if rangeErr != nil {
					rangeErr = jobs.WithCode(jobs.InvalidJob, rangeErr)
				}
				validation.Record("range_edits", rangeErr)
				if rangeErr == nil {
					effectFrames = editedFrames
				}
			}
			if rangeErr != nil {
				skipWAVOutput(&validation, job.Preview, job.Export)
			} else {
				result.Frames = validateExportWAVOutput(&validation, w, effectFrames, job.Preview, job.Export, job.Output, &result)
			}
		}
		if len(job.Effects) > MaxEffects {
			validation.Skip("effects", "prerequisite_failed")
		} else {
			chain, err := buildEffectChain(ctx, job.Effects, w, effectFrames)
			closeEffectChain(chain)
			validation.Record("effects", err)
		}
	}
	if job.Normalization != nil {
		validation.Skip("normalization", "execution_only")
	}
	validation.Skip("render", "execution_only")
	validation.Skip("publication", "execution_only")
	result.Checks = validation.Checks
	return result, validation.Err
}

func skipWAVOutput(validation *jobs.Validation, preview *Preview, settings *ExportSettings) {
	if preview != nil {
		validation.Skip("preview", "prerequisite_failed")
	}
	if settings != nil {
		validation.Skip("export", "prerequisite_failed")
	}
	validation.Skip("wav_size", "prerequisite_failed")
}

// Effects use the full trimmed clip. Only the excerpt must fit the output RIFF.
func validateWAVOutput(validation *jobs.Validation, w wave, trimmedFrames int64, preview *Preview) int64 {
	return validateExportWAVOutput(validation, w, trimmedFrames, preview, nil, "", nil)
}

func validateExportWAVOutput(validation *jobs.Validation, w wave, trimmedFrames int64, preview *Preview, settings *ExportSettings, path string, result *JobResult) int64 {
	start, end, err := previewRange(w.rate, trimmedFrames, preview)
	if err != nil {
		validation.Record("preview", jobs.WithCode(jobs.InvalidJob, err))
		if settings != nil {
			validation.Skip("export", "prerequisite_failed")
		}
		validation.Skip("wav_size", "prerequisite_failed")
		return 0
	}
	if preview != nil {
		validation.Record("preview", nil)
	}
	if settings != nil {
		plan, err := planJobExport(w, start, end, settings, path)
		if err != nil {
			validation.Record("export", jobs.WithCode(jobs.InvalidJob, err))
			validation.Skip("wav_size", "prerequisite_failed")
			return 0
		}
		validation.Record("export", nil)
		validation.Record("wav_size", nil)
		info := plan.info().ForDestination(path)
		result.Export = &info
		result.SampleRate, result.Channels = info.SampleRate, info.Channels
		return info.Frames
	}
	validation.Record("wav_size", writeWaveHeader(io.Discard, w, end-start))
	return end - start
}
