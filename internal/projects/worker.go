package projects

import (
	"context"
	"encoding/json"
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
		return JobResult{}, jobs.WithCode(jobs.WorkerFailed, diagnostic.Wrap("Audacity project worker failed", err))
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
	return decoded.jobResult(), nil
}
