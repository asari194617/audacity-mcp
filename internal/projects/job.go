package projects

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/asari194617/audacity-mcp/internal/diagnostic"
	"github.com/asari194617/audacity-mcp/internal/jobs"
	"github.com/asari194617/audacity-mcp/internal/progress"
)

func (e *Engine) runJob(ctx context.Context, worker string, job Job, responseBytes int, dryRun bool) (result JobResult, err error) {
	ctx, cancel := context.WithTimeout(ctx, e.jobTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := validateJob(job); err != nil {
		return result, jobs.WithCode(jobs.InvalidJob, err)
	}
	labelDestination := job.OutputLabels
	if dryRun {
		// Only stage a private inspection snapshot. Keep caller destinations
		// out of both output preparation and the worker request.
		job.OutputProject, job.OutputWAV, job.OutputLabels = "", "", ""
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

	project, err := prepareOutput(e.policy, scratch, job.OutputProject, "staged.aup4", "stage scoped project output", sqliteSidecars...)
	if err != nil {
		return result, publicationError(err)
	}
	defer project.close()

	var wav stagedOutput
	if job.OutputWAV != "" {
		wav, err = prepareOutput(e.policy, scratch, job.OutputWAV, "staged.wav", "stage scoped WAV output")
		if err != nil {
			return result, publicationError(err)
		}
		defer wav.close()
	}
	var labelOutput stagedOutput
	if job.OutputLabels != "" {
		labelOutput, err = prepareOutput(e.policy, scratch, job.OutputLabels, "staged-labels.txt", "stage scoped label output")
		if err != nil {
			return result, publicationError(err)
		}
		defer labelOutput.close()
	}
	if e.policy != nil || job.historyOutput || job.historyInputSHA != "" {
		source = filepath.Join(scratch, "source"+strings.ToLower(filepath.Ext(job.Input)))
		if e.policy != nil {
			err = copyScopedProject(ctx, e.policy, job.Input, source)
		} else {
			err = copyLocalHistoryProject(ctx, job.Input, source)
		}
		if err != nil {
			return result, jobs.InputError(err)
		}
		if job.historyInputSHA != "" {
			digest, err := historyFileDigest(ctx, source)
			if err != nil {
				return result, err
			}
			if digest != job.historyInputSHA {
				return result, historyChangedError()
			}
		}
	}
	request := makeWorkerRequest(job, source, project.path, wav.path)
	request.IncludeLabels = job.IncludeLabels
	request.LabelEdits, err = e.prepareLabelEdits(ctx, job.LabelEdits)
	if err != nil {
		return result, err
	}
	if labelDestination != "" {
		request.ExportLabelTrack = job.ExportLabelTrack
		if request.ExportLabelTrack == nil {
			zero := 0
			request.ExportLabelTrack = &zero
		}
		request.StagedLabels = labelOutput.path
	}
	request.LabelDryRun = dryRun && (len(job.LabelEdits) > 0 || labelDestination != "")
	if dryRun {
		request.PreflightEdits, request.Edits = request.Edits, nil
	}
	request.ReportExport = job.OutputWAV != "" && progress.Enabled(ctx)
	result, err = e.executeWorker(ctx, worker, scratch, responseBytes, request)
	if err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if (job.IncludeLabels || len(job.LabelEdits) != 0 || labelDestination != "") && !result.supportsLabels {
		return result, jobs.WithCode(jobs.WorkerUnavailable, errors.New("the configured Audacity project worker does not support labels; update it to the current version"))
	}
	if job.IncludeLabels && result.LabelTracks == nil {
		return result, jobs.WithCode(jobs.WorkerFailed, errors.New("Audacity worker omitted the requested label inspection"))
	}
	if dryRun {
		return result, nil
	}
	if job.OutputProject != "" || job.OutputWAV != "" || job.OutputLabels != "" {
		progress.Report(ctx, progress.Publishing, 0)
	}
	if job.OutputProject != "" {
		if err := closedProject(project.path); err != nil {
			return result, publicationError(err)
		}
		if job.historyOutput {
			result.historyOutputSHA, err = historyFileDigest(ctx, project.path)
			if err != nil {
				return result, publicationError(err)
			}
		}
		if err := publishWorkerOutput(ctx, project.path, job.OutputProject, project.scope, sqliteSidecars...); err != nil {
			return result, publicationError(err)
		}
		// Report the visible project even if WAV publication fails.
		result.SavedProject = job.OutputProject
	}
	if job.OutputWAV != "" {
		if err := publishWorkerOutput(ctx, wav.path, job.OutputWAV, wav.scope); err != nil {
			return result, publicationError(err)
		}
		result.ExportedWAV = job.OutputWAV
	}
	if job.OutputLabels != "" {
		if err := publishLabelOutput(ctx, labelOutput.path, job.OutputLabels, labelOutput.scope); err != nil {
			return result, publicationError(err)
		}
		result.ExportedLabels = job.OutputLabels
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
	if len(job.Edits) > MaxEdits || (len(job.Edits) != 0 && job.OutputProject == "" && job.OutputWAV == "") {
		return fmt.Errorf("up to %d edits are supported, and edits require an output path", MaxEdits)
	}
	for _, edit := range job.Edits {
		if edit.RangeEdit != nil {
			if edit.Name != nil || edit.GainDB != nil || edit.Pan != nil || edit.Mute != nil || edit.SplitAtSeconds != nil ||
				edit.Solo != nil || edit.CreateChannels != nil || edit.Delete || edit.Duplicate || edit.MoveTo != nil ||
				edit.RealtimeEffect != nil || edit.ClipEdit != nil || edit.ClipPitch != nil || edit.EnvelopeEdit != nil {
				return errors.New("range_edit must be a separate edit operation")
			}
			if err := validateRangeEdit(edit.Track, edit.RangeEdit); err != nil {
				return err
			}
			continue
		}
		if edit.RealtimeEffect != nil {
			if err := validateRealtimeEffectEdit(edit); err != nil {
				return err
			}
			continue
		}
		if err := validateTrackEdit(edit); err != nil {
			return err
		}
		if edit.Name != nil && (strings.TrimSpace(*edit.Name) == "" || len(*edit.Name) > MaxTrackNameBytes || strings.ContainsRune(*edit.Name, '\x00')) {
			return fmt.Errorf("a track name must be nonblank and at most %d bytes", MaxTrackNameBytes)
		}
		if !between(edit.GainDB, MinGainDB, MaxGainDB) || !between(edit.Pan, MinPan, MaxPan) || !between(edit.SplitAtSeconds, 0, math.MaxFloat64) {
			return errors.New("project edit has invalid gain, pan or split values")
		}
		if edit.ClipPitch != nil {
			if edit.ClipEdit != nil || edit.SplitAtSeconds != nil || edit.EnvelopeEdit != nil {
				return errors.New("clip_pitch and other clip operations require separate edits")
			}
			if err := edit.ClipPitch.validate(); err != nil {
				return err
			}
		}
		if edit.EnvelopeEdit != nil && edit.ClipEdit != nil {
			return errors.New("envelope_edit and clip_edit require separate edits")
		}
		if err := validateEnvelopeEdit(edit.EnvelopeEdit); err != nil {
			return err
		}
		if err := validateClipEdit(edit.ClipEdit); err != nil {
			return err
		}
	}
	return validateLabelJob(job)
}

func between(value *float64, lo, hi float64) bool {
	return value == nil || (*value >= lo && *value <= hi)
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
