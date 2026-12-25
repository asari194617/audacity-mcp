package projects

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/asari194617/audacity-tools/internal/batchrun"
	"github.com/asari194617/audacity-tools/internal/diagnostic"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

const (
	capabilityProbeTimeout = time.Second
	capabilityProbeWait    = 100 * time.Millisecond
)

var errWorkerProtocol = errors.New("Audacity project worker protocol mismatch; expected version " + workerProtocolVersion)

type WorkerProbe struct {
	ProtocolVersion         string   `json:"protocol_version,omitempty"`
	ExpectedProtocolVersion string   `json:"expected_protocol_version"`
	Features                []string `json:"features,omitempty"`
	TimeoutMS               int64    `json:"timeout_ms"`
	Reason                  string   `json:"reason,omitempty"`
	SetupHint               string   `json:"setup_hint,omitempty"`
}

// ProbeWorker checks the configured executable without passing it project paths.
// Report only fixed diagnostic strings, since process errors and output may
// contain private paths or other worker-controlled data.
func (e *Engine) ProbeWorker(ctx context.Context) WorkerProbe {
	result := WorkerProbe{
		ExpectedProtocolVersion: workerProtocolVersion,
		TimeoutMS:               capabilityProbeTimeout.Milliseconds(),
	}
	const configure = "Set AUDACITY_PROJECT_WORKER in the MCP server environment to the executable built from Audacity 4.0.2."
	worker, err := e.workerPath()
	if err != nil {
		result.Reason = "worker_launch_failed"
		result.SetupHint = "Check for a writable temporary directory for the bundled Audacity worker."
		return result
	}
	if worker == "" {
		result.Reason = "worker_missing"
		result.SetupHint = configure
		return result
	}
	path, err := filepath.Abs(worker)
	if err == nil {
		err = e.probeWorkerWithLimits(ctx, path, capabilityProbeTimeout, capabilityProbeWait)
	}
	switch {
	case err == nil:
		result.ProtocolVersion = workerProtocolVersion
		result.Features = e.probeWorkerFeatures(ctx, path)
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

// Optional feature discovery leaves protocol v1 workers usable. Publish only
// known capability tokens, never arbitrary worker-controlled text. The feature
// invocation has its own deadline so a successful protocol check cannot
// consume the time budget for capability discovery.
func (e *Engine) probeWorkerFeatures(ctx context.Context, path string) []string {
	ctx, cancel := context.WithTimeout(ctx, capabilityProbeTimeout)
	defer cancel()
	features, err := batchrun.WithSlot(ctx, e.slots, func(ctx context.Context) ([]string, error) {
		var stdout cappedBuffer
		command := newWorkerCommand(ctx, path, "--features")
		command.WaitDelay = capabilityProbeWait
		command.Stdout = &stdout
		if err := command.Run(); err != nil {
			return nil, err
		}
		if stdout.truncated || ctx.Err() != nil {
			return nil, nil
		}
		tokens := strings.Fields(stdout.buffer.String())
		var reported []string
		for _, known := range []string{"track_edits", "create_import", "realtime_effects", "clip_edits", "clip_names", "clip_pitch_speed", "envelope_edits", "range_edits", "range_edit_label_sync", "labels", labelPaginationFeature, "export_settings", realtimeEffectCatalogFeature} {
			if slices.Contains(tokens, known) {
				reported = append(reported, known)
			}
		}
		return reported, nil
	})
	if err != nil {
		return nil
	}
	return features
}

func (e *Engine) readyWorker(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	worker, err := e.workerPath()
	if err != nil {
		return "", jobs.WithCode(jobs.WorkerUnavailable, diagnostic.Wrap("Cannot prepare the bundled Audacity project worker.", err))
	}
	if worker == "" {
		return "", jobs.WithCode(jobs.WorkerUnavailable, errors.New("configure AUDACITY_PROJECT_WORKER with the Audacity 4.0.2 console worker"))
	}
	path, err := filepath.Abs(worker)
	if err != nil {
		return "", jobs.WithCode(jobs.WorkerUnavailable, diagnostic.FileError("resolve project worker path", err))
	}
	if err := e.probeWorker(ctx, path); err != nil {
		return "", jobs.WithCode(jobs.WorkerUnavailable, err)
	}
	return path, nil
}

func (e *Engine) probeWorker(ctx context.Context, path string) error {
	return e.probeWorkerWithLimits(ctx, path, e.probeTimeout, workerPipeWait)
}

func (e *Engine) probeWorkerWithLimits(ctx context.Context, path string, timeout, pipeWait time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	started := false
	_, err := batchrun.WithSlot(ctx, e.slots, func(ctx context.Context) (struct{}, error) {
		started = true
		return struct{}{}, e.verifyWorker(ctx, path, pipeWait)
	})
	if !started && err != nil {
		return diagnostic.Wrap("waiting for an Audacity project worker slot: "+err.Error(), err)
	}
	return err
}

func (e *Engine) verifyWorker(ctx context.Context, path string, pipeWait time.Duration) error {
	var stdout, stderr cappedBuffer
	command := newWorkerCommand(ctx, path, "--protocol-version")
	command.WaitDelay = pipeWait
	command.Stdout = &stdout
	if e.debugDir != "" {
		command.Stderr = &stderr
	}
	if err := command.Run(); err != nil {
		writeWorkerLog(e.debugDir, "worker protocol check", err, &stdout, &stderr)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return diagnostic.Wrap("Cannot start the Audacity project worker. Check AUDACITY_PROJECT_WORKER.", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if stdout.truncated || strings.TrimSpace(stdout.buffer.String()) != workerProtocolVersion {
		writeWorkerLog(e.debugDir, "worker protocol check", errWorkerProtocol, &stdout, &stderr)
		return errWorkerProtocol
	}
	return nil
}
