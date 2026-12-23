package audio

import (
	"context"
	"io"

	"github.com/asari194617/audacity-mcp/internal/jobs"
)

// validateWAV uses the same header scan, frame rounding, effect constructors and
// RIFF size limit as processing. No samples are decoded and no file is staged.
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
	input, w, err := e.openWAV(ctx, job.Input)
	validation.Record("wav_header", err)
	if err != nil {
		validation.Skip("trim", "prerequisite_failed")
		if len(job.RangeEdits) > 0 {
			validation.Skip("range_edits", "prerequisite_failed")
		}
		validation.Skip("effects", "prerequisite_failed")
		skipWAVOutput(&validation, job.Preview)
	} else {
		input.Close()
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
			skipWAVOutput(&validation, job.Preview)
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
				skipWAVOutput(&validation, job.Preview)
			} else {
				result.Frames = validateWAVOutput(&validation, w, effectFrames, job.Preview)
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

func skipWAVOutput(validation *jobs.Validation, preview *Preview) {
	if preview != nil {
		validation.Skip("preview", "prerequisite_failed")
	}
	validation.Skip("wav_size", "prerequisite_failed")
}

// Effects use the full trimmed clip. Only the excerpt must fit the output RIFF.
func validateWAVOutput(validation *jobs.Validation, w wave, trimmedFrames int64, preview *Preview) int64 {
	start, end, err := previewRange(w.rate, trimmedFrames, preview)
	if err != nil {
		validation.Record("preview", jobs.WithCode(jobs.InvalidJob, err))
		validation.Skip("wav_size", "prerequisite_failed")
		return 0
	}
	if preview != nil {
		validation.Record("preview", nil)
	}
	validation.Record("wav_size", writeWaveHeader(io.Discard, w, end-start))
	return end - start
}
