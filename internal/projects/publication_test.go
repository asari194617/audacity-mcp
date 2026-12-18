package projects

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestProjectOutputRejectsDanglingSidecars(t *testing.T) {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		t.Run(suffix, func(t *testing.T) {
			dir := t.TempDir()
			destination := filepath.Join(dir, "saved.aup4")
			prepare := func() (stagedOutput, error) {
				return prepareOutput(nil, dir, destination, "staged.aup4", "", sqliteSidecars...)
			}
			staged, err := prepare()
			if err != nil {
				t.Fatal(err)
			}
			defer staged.close()
			files(t, staged.path)

			// A dangling link occupies the sidecar name even though Stat would miss it.
			if err := os.Symlink("missing", destination+suffix); err != nil {
				t.Fatal(err)
			}
			if err := publishWorkerOutput(t.Context(), staged.path, destination, nil, sqliteSidecars...); !errors.Is(err, os.ErrExist) {
				t.Fatalf("publish with sidecar: %v", err)
			}
			if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected destination: %v", err)
			}
			if _, err := prepare(); !errors.Is(err, os.ErrExist) {
				t.Fatalf("stage with sidecar: %v", err)
			}
			if target, err := os.Readlink(destination + suffix); err != nil || target != "missing" {
				t.Fatalf("sidecar changed: %q, %v", target, err)
			}
		})
	}
}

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
