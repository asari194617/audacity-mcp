package audio

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestWAVCancellationAfterStagingPreventsPublication(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dir := t.TempDir()
	output := filepath.Join(dir, "output.wav")
	err := publishWAV(ctx, output, func(out io.Writer) error {
		if err := writeWaveHeader(out, 1, 8000, 0); err != nil {
			return err
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("publishWAV returned %v, want context.Canceled", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("output directory after cancellation: %v, %v", entries, err)
	}
}
