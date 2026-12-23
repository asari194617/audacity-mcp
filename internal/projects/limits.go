package projects

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/asari194617/audacity-tools/internal/diagnostic"
)

const (
	workerProbeTimeout     = 5 * time.Second
	workerPipeWait         = time.Second
	maxWorkerResponseBytes = 256 << 10
	batchResponseBytes     = 4 << 20
)

func newWorkerCommand(ctx context.Context, path string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = workerPipeWait
	configureWorkerCancellation(cmd)
	return cmd
}

func readWorkerResponse(path string, limit int) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, diagnostic.FileError("read Audacity worker response", err)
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
		return nil, diagnostic.FileError("read Audacity worker response", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, diagnostic.FileError("read Audacity worker response", err)
	}
	if len(data) > limit {
		return nil, oversized()
	}
	return data, nil
}
