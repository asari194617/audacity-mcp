package projects

import (
	"context"
	"errors"

	"github.com/asari194617/audacity-tools/internal/codecs"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

func (e *Engine) validateProject(ctx context.Context, worker string, job Job, responseBytes int, workerErr error) (JobResult, error) {
	var result JobResult
	var validation jobs.Validation
	paramsErr := validateJob(job)
	if paramsErr != nil {
		paramsErr = jobs.WithCode(jobs.InvalidJob, paramsErr)
	}
	validation.Record("parameters", paramsErr)

	// Probe the plan even when a destination is occupied. No caller output
	// path is used for staging, so these findings are independent.
	var editErr, importErr, labelErr error
	switch {
	case workerErr != nil:
		validation.Record("worker", workerErr)
		validation.Skip("project", "prerequisite_failed")
	case paramsErr != nil:
		validation.Skip("project", "prerequisite_failed")
	default:
		var inspectionErr error
		result, inspectionErr = e.runJob(ctx, worker, job, responseBytes, true)
		// A native edit or import rejection means the worker opened the
		// project. A staging failure occurs before the worker starts.
		switch {
		case result.ImportIndex != nil:
			importErr = inspectionErr
			switch jobs.NewOutcome(importErr).ErrorCode {
			case invalidImportAudio, invalidImportTrack, importOverlap:
				validation.Record("project", nil)
			default:
				validation.Skip("project", "prerequisite_failed")
			}
		case jobs.NewOutcome(inspectionErr).ErrorCode == jobs.LabelTrackNotFound,
			jobs.NewOutcome(inspectionErr).ErrorCode == jobs.LabelNotFound,
			jobs.NewOutcome(inspectionErr).ErrorCode == jobs.LabelTextNotExportable:
			labelErr = inspectionErr
			validation.Record("project", nil)
		case result.EditIndex != nil:
			editErr = inspectionErr
			validation.Record("project", nil)
		default:
			validation.Record("project", inspectionErr)
		}
	}
	if len(job.Imports) > 0 {
		switch {
		case importErr != nil:
			validation.Record("imports", importErr)
		case validation.Err != nil:
			validation.Skip("imports", "prerequisite_failed")
		default:
			validation.Record("imports", nil)
		}
	}
	if len(job.Edits) > 0 {
		switch {
		case editErr != nil:
			validation.Record("edits", editErr)
		case validation.Err != nil:
			validation.Skip("edits", "prerequisite_failed")
		case labelErr != nil:
			// Audio edits precede label operations, so both phases were reached.
			validation.Record("edits", nil)
		case !result.supportsPreflightEdits:
			// Older v1 workers return the *unedited* project. Its eligibility
			// may differ after a mute change, so don't report it as a pass.
			validation.Skip("edits", "worker_unsupported")
			result.Eligibility = nil
		default:
			validation.Record("edits", nil)
		}
	}
	if len(job.LabelEdits) > 0 || job.OutputLabels != "" {
		switch {
		case labelErr != nil:
			validation.Record("labels", labelErr)
		case validation.Err != nil:
			validation.Skip("labels", "prerequisite_failed")
		default:
			validation.Record("labels", nil)
		}
	}
	skip := ""
	var eligibility Eligibility
	switch {
	case validation.Err != nil:
		skip = "prerequisite_failed"
	case result.Eligibility == nil:
		skip = "worker_unsupported"
	default:
		eligibility.SaveProject = result.Eligibility.SaveProject.Public()
		eligibility.ExportWAV = result.Eligibility.ExportWAV.Public()
		result.Eligibility = &eligibility
	}
	if job.OutputProject != "" {
		recordEligibility(&validation, "save_eligibility", eligibility.SaveProject, skip)
		validation.Destination("project_destination", e.policy.CheckDestination(job.OutputProject, sqliteSidecars...))
	}
	if job.OutputWAV != "" {
		recordEligibility(&validation, "export_eligibility", eligibility.ExportWAV, skip)
		validation.Destination("wav_destination", e.policy.CheckDestination(job.OutputWAV))
	}
	if job.OutputAudio != "" {
		recordEligibility(&validation, "export_eligibility", eligibility.ExportWAV, skip)
		validation.Destination("audio_destination", e.policy.CheckDestination(job.OutputAudio))
		validation.Record("codec_output", codecs.ValidateOutputOptions(ctx, job.OutputAudio, job.Export.CodecOptions()))
	}
	if job.Export != nil {
		switch {
		case paramsErr != nil || skip == "prerequisite_failed":
			validation.Skip("export_format", "prerequisite_failed")
		default:
			validation.Record("export_format", validateProjectExportSource(job.Export, job.audioDestination(), &result))
		}
	}
	if job.OutputLabels != "" {
		validation.Destination("labels_destination", e.policy.CheckDestination(job.OutputLabels))
	}
	if job.OutputProject != "" || job.audioDestination() != "" || job.OutputLabels != "" {
		validation.Skip("publication", "execution_only")
	}
	result.Checks = validation.Checks
	return result, validation.Err
}

func recordEligibility(validation *jobs.Validation, name string, eligibility OutputEligibility, skip string) {
	if skip != "" {
		validation.Skip(name, skip)
		return
	}
	if eligibility.Supported {
		validation.Record(name, nil)
		return
	}
	validation.Record(name, jobs.WithCode(jobs.Code(eligibility.Reason), errors.New(eligibility.Message)))
}
