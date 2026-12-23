package projects

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/asari194617/audacity-mcp/internal/diagnostic"
	"github.com/asari194617/audacity-mcp/internal/jobs"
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
		if len(request.Imports) > 0 && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 1 {
			if response, readErr := readWorkerResponse(responsePath, responseBytes); readErr == nil {
				if index, importErr := decodeWorkerImportError(response, request.Imports); importErr != nil {
					return JobResult{ImportIndex: index}, importErr
				}
			}
		}
		edits := request.Edits
		if len(request.PreflightEdits) > 0 {
			edits = request.PreflightEdits
		}
		return workerFailure(cmd.ProcessState, responsePath, responseBytes, edits, err)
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
	if !decoded.SupportsTrackEdits {
		if requiresTrackEdits(request.Edits) {
			return JobResult{}, jobs.WithCode(jobs.WorkerUnavailable, errors.New("the Audacity project worker does not support track editing; update the worker"))
		}
		if requiresTrackEdits(request.PreflightEdits) {
			decoded.SupportsPreflightEdits = false
		}
	}
	return decoded.jobResult(), nil
}

func workerFailure(state *os.ProcessState, path string, limit int, edits []workerEdit, cause error) (JobResult, error) {
	// Older v1 workers may leave no response. Never use a file left by a crash.
	if state != nil && state.ExitCode() == 1 && len(edits) > 0 {
		response, readErr := readWorkerResponse(path, limit)
		if readErr == nil {
			if index, editErr := decodeWorkerEditError(response, edits); editErr != nil {
				return JobResult{EditIndex: index}, editErr
			}
		}
	}
	return JobResult{}, jobs.WithCode(jobs.WorkerFailed, diagnostic.Wrap("Audacity project worker failed", cause))
}
