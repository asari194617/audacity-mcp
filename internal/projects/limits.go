package projects

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	workerProbeTimeout     = 5 * time.Second
	workerPipeWait         = time.Second
	maxWorkerLogBytes      = 8 << 10
	maxWorkerResponseBytes = 256 << 10
	batchResponseBytes     = 4 << 20
	workerProtocolVersion  = "1"
)

var errWorkerProtocol = errors.New("Audacity project worker protocol mismatch; expected version " + workerProtocolVersion)

// Both protocol probes and jobs take a slot before starting a worker process.
func (e *Engine) acquire(ctx context.Context) (func(), error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case e.slots <- struct{}{}:
		return func() { <-e.slots }, nil
	}
}

func (e *Engine) probeWorker(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, e.probeTimeout)
	defer cancel()
	release, err := e.acquire(ctx)
	if err != nil {
		return fmt.Errorf("waiting for an Audacity project worker slot: %w", err)
	}
	defer release()
	return verifyWorker(ctx, path)
}

func verifyWorker(ctx context.Context, path string) error {
	if path == "" {
		return errors.New("configure AUDACITY_PROJECT_WORKER with the Audacity 4.0.2 console worker")
	}
	var stdout, stderr cappedBuffer
	command := newWorkerCommand(ctx, path, "--protocol-version")
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("cannot verify the Audacity project worker; set AUDACITY_PROJECT_WORKER to its executable: %w", workerFailure(ctx, err, &stderr))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if stdout.truncated || strings.TrimSpace(stdout.String()) != workerProtocolVersion {
		return errWorkerProtocol
	}
	return nil
}

func newWorkerCommand(ctx context.Context, path string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = workerPipeWait
	configureWorkerCancellation(cmd)
	return cmd
}

func readWorkerResponse(path string, limit int) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("read Audacity worker response: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("Audacity worker response must be a regular file")
	}
	oversized := func() error {
		return fmt.Errorf("Audacity worker response exceeds the %d-byte limit; try a smaller batch or a less complex project", limit)
	}
	if info.Size() > int64(limit) {
		return nil, oversized()
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read Audacity worker response: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("read Audacity worker response: %w", err)
	}
	if len(data) > limit {
		return nil, oversized()
	}
	return data, nil
}

type cappedBuffer struct {
	buffer    bytes.Buffer
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	keep := min(len(p), maxWorkerLogBytes-b.buffer.Len())
	_, _ = b.buffer.Write(p[:keep])
	b.truncated = b.truncated || keep < len(p)
	return len(p), nil
}

func (b *cappedBuffer) String() string { return b.buffer.String() }

func workerFailure(ctx context.Context, err error, stderr *cappedBuffer) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if message := strings.TrimSpace(stderr.String()); message != "" {
		if stderr.truncated {
			message += " [worker diagnostics truncated]"
		}
		return fmt.Errorf("%w: %s", err, message)
	}
	return err
}
