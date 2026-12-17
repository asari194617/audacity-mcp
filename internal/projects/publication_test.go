package projects

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestProjectCancellationAfterStagingPreventsPublication(t *testing.T) {
	dir := t.TempDir()
	staged := filepath.Join(dir, "staged.aup4")
	destination := filepath.Join(dir, "output.aup4")
	files(t, staged)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := publishWorkerOutput(ctx, staged, destination, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("publishWorkerOutput returned %v, want context.Canceled", err)
	}
	if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination after cancellation: %v", err)
	}
}
