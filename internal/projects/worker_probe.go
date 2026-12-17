package projects

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const (
	workerProtocolVersion = "1"
	workerProbeTimeout    = time.Second
	workerProbeWaitDelay  = 100 * time.Millisecond
)

var errWorkerProtocol = errors.New("Audacity project worker protocol mismatch; expected version " + workerProtocolVersion)

type WorkerProbe struct {
	ProtocolVersion         string `json:"protocol_version,omitempty"`
	ExpectedProtocolVersion string `json:"expected_protocol_version"`
	TimeoutMS               int64  `json:"timeout_ms"`
	Reason                  string `json:"reason,omitempty"`
	SetupHint               string `json:"setup_hint,omitempty"`
}

// ProbeWorker checks the configured executable without passing it project paths.
// Report only fixed diagnostic strings, since process errors and output may
// contain private paths or other worker-controlled data.
func (e *Engine) ProbeWorker(ctx context.Context) WorkerProbe {
	result := WorkerProbe{
		ExpectedProtocolVersion: workerProtocolVersion,
		TimeoutMS:               workerProbeTimeout.Milliseconds(),
	}
	const configure = "Set AUDACITY_PROJECT_WORKER in the MCP server environment to the executable built from Audacity 4.0.2."
	if e.worker == "" {
		result.Reason = "worker_missing"
		result.SetupHint = configure
		return result
	}
	path, err := filepath.Abs(e.worker)
	if err == nil {
		probeCtx, cancel := context.WithTimeout(ctx, workerProbeTimeout)
		defer cancel()
		err = verifyWorker(probeCtx, path)
	}
	switch {
	case err == nil:
		result.ProtocolVersion = workerProtocolVersion
	case errors.Is(err, os.ErrNotExist):
		result.Reason = "worker_missing"
		result.SetupHint = configure
	case errors.Is(err, errWorkerProtocol):
		result.Reason = "worker_protocol_mismatch"
		result.SetupHint = "Rebuild or replace the worker with the compatible Audacity 4.0.2 console worker."
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, exec.ErrWaitDelay):
		result.Reason = "worker_probe_timeout"
		result.SetupHint = "Check that the configured executable responds promptly to --protocol-version."
	case errors.Is(err, context.Canceled):
		result.Reason = "worker_probe_cancelled"
		result.SetupHint = "Call audacity_capabilities again to retry the check."
	default:
		result.Reason = "worker_launch_failed"
		result.SetupHint = "Check that AUDACITY_PROJECT_WORKER points to an executable and that its Audacity and Qt libraries are available."
	}
	return result
}
