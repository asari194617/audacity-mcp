package projects

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/asari194617/audacity-tools/internal/diagnostic"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

func (e *Engine) executeWorker(ctx context.Context, worker, scratch string, responseBytes int, request workerRequest) (JobResult, error) {
	requestPath, responsePath := filepath.Join(scratch, "request.json"), filepath.Join(scratch, "response.json")
	data, err := json.Marshal(request)
	if err != nil {
		return JobResult{}, diagnostic.Wrap("could not encode Audacity worker request", err)
	}
	if err := os.WriteFile(requestPath, data, 0600); err != nil {
		return JobResult{}, diagnostic.FileError("write Audacity worker request", err)
	}
	var stdout, stderr cappedBuffer
	cmd := newWorkerCommand(ctx, worker, requestPath, responsePath)
	cmd.Dir = scratch
	if e.debugDir != "" {
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
	}
	if request.ReportExport {
		writer := &exportProgress{ctx: ctx}
		if cmd.Stdout != nil {
			cmd.Stdout = io.MultiWriter(cmd.Stdout, writer)
		} else {
			cmd.Stdout = writer
		}
	}
	if err := cmd.Run(); err != nil {
		writeWorkerLog(e.debugDir, "run project worker", err, &stdout, &stderr)
		if ctx.Err() != nil {
			return JobResult{}, ctx.Err()
		}
		return workerFailure(cmd.ProcessState, responsePath, responseBytes, request, err)
	}
	response, err := readWorkerResponse(responsePath, responseBytes)
	if err != nil {
		writeWorkerLog(e.debugDir, "read worker response", err, &stdout, &stderr)
		return JobResult{}, jobs.WithCode(jobs.WorkerFailed, err)
	}
	decoded, err := decodeWorkerResponse(response)
	if err != nil {
		writeWorkerLog(e.debugDir, "decode worker response", err, &stdout, &stderr)
		return JobResult{}, jobs.WithCode(jobs.WorkerFailed, diagnostic.Wrap("could not decode Audacity worker response", err))
	}
	if (request.CreateSampleRate != nil || len(request.Imports) > 0) && !decoded.SupportsProjectImports {
		return JobResult{}, jobs.WithCode(jobs.WorkerUnavailable, errors.New("upgrade the Audacity project worker for project creation and audio import"))
	}
	if request.LabelTrack != nil {
		if !decoded.SupportsLabelPagination {
			return JobResult{}, jobs.WithCode(jobs.WorkerUnavailable, errors.New("update the configured Audacity project worker to use label pagination"))
		}
		if decoded.LabelTracks == nil || len(*decoded.LabelTracks) != 1 || (*decoded.LabelTracks)[0].Index != *request.LabelTrack {
			return JobResult{}, jobs.WithCode(jobs.WorkerFailed, errors.New("Audacity worker omitted the selected label track"))
		}
	}
	if !decoded.SupportsRangeEdits {
		for _, edit := range request.Edits {
			if edit.RangeEdit != nil {
				return JobResult{}, jobs.WithCode(jobs.WorkerUnavailable, errors.New("the project worker does not support range edits; update the worker"))
			}
		}
		for _, edit := range request.PreflightEdits {
			if edit.RangeEdit != nil {
				decoded.SupportsPreflightEdits = false
			}
		}
	}
	if request.requiresRangeEditLabelSync() && !decoded.SupportsRangeEditLabelSync {
		return JobResult{}, jobs.WithCode(jobs.WorkerUnavailable, errors.New("update the Audacity project worker to synchronize label tracks with range edits"))
	}
	if request.requiresEnvelopeSupport() && !decoded.SupportsEnvelopeEdits {
		return JobResult{}, jobs.WithCode(jobs.WorkerUnavailable, errors.New("update the Audacity project worker for envelope inspection or editing"))
	}
	if !decoded.SupportsClipPitchSpeed && (containsClipPitchEdit(request.Edits) || containsClipPitchEdit(request.PreflightEdits)) {
		return JobResult{}, jobs.WithCode(jobs.WorkerUnavailable, errors.New("worker does not support clip pitch and speed edits; install the current worker"))
	}
	if !decoded.SupportsClipNames && request.renamesClip() {
		return JobResult{}, jobs.WithCode(jobs.WorkerUnavailable, errors.New("the configured project worker does not support clip renaming; update the worker"))
	}
	if !decoded.SupportsClipEdits && request.requiresClipEdits() {
		return JobResult{}, jobs.WithCode(jobs.WorkerUnavailable, errors.New("the configured project worker does not support clip editing or detailed clip inspection"))
	}
	if !decoded.SupportsTrackEdits {
		if requiresTrackEdits(request.Edits) {
			return JobResult{}, jobs.WithCode(jobs.WorkerUnavailable, errors.New("the Audacity project worker does not support track editing; update the worker"))
		}
		if requiresTrackEdits(request.PreflightEdits) {
			decoded.SupportsPreflightEdits = false
		}
	}
	if requiresRealtimeEffects(request) && !decoded.SupportsRealtimeEffects {
		return JobResult{}, jobs.WithCode(jobs.WorkerUnavailable, errors.New("the project worker does not support realtime effects; update the worker"))
	}
	if request.IncludeRealtimeEffects && decoded.MasterRealtimeEffects == nil {
		return JobResult{}, jobs.WithCode(jobs.WorkerFailed, errors.New("the worker omitted the master realtime effect chain"))
	}
	if request.IncludeRealtimeEffects {
		for _, track := range decoded.Tracks {
			if track.RealtimeEffects == nil {
				return JobResult{}, jobs.WithCode(jobs.WorkerFailed, errors.New("the worker omitted a track realtime effect chain"))
			}
		}
	}
	return decoded.jobResult(), nil
}

func workerFailure(state *os.ProcessState, path string, limit int, request workerRequest, cause error) (JobResult, error) {
	// Older v1 workers may leave no response. Never use a file left by a crash.
	if state != nil && state.ExitCode() == 1 {
		response, readErr := readWorkerResponse(path, limit)
		if readErr == nil {
			if index, importErr := decodeWorkerImportError(response, request.Imports); importErr != nil {
				return JobResult{ImportIndex: index}, importErr
			}
			edits := request.Edits
			if len(request.PreflightEdits) > 0 {
				edits = request.PreflightEdits
			}
			if index, editErr := decodeWorkerEditError(response, edits); editErr != nil {
				return JobResult{EditIndex: index}, editErr
			}
			if index, labelErr := decodeLabelError(response, request); labelErr != nil {
				return JobResult{LabelEditIndex: index}, labelErr
			}
			if request.StagedWAV != "" {
				if exportErr := decodeWorkerExportError(response); exportErr != nil {
					return JobResult{}, exportErr
				}
			}
		}
	}
	return JobResult{}, jobs.WithCode(jobs.WorkerFailed, diagnostic.Wrap("Audacity project worker failed", cause))
}
