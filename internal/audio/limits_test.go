package audio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type cancelOnChunk struct {
	*bytes.Reader
	cancel context.CancelFunc
	seeks  int
}

func (r *cancelOnChunk) Seek(offset int64, whence int) (int64, error) {
	r.seeks++
	if r.seeks == 2 {
		r.cancel()
	}
	return r.Reader.Seek(offset, whence)
}

func TestWaveScanChecksCancellationBetweenChunks(t *testing.T) {
	data := []byte("RIFF\x00\x00\x00\x00WAVEJUNK\x00\x00\x00\x00JUNK\x00\x00\x00\x00JUNK\x00\x00\x00\x00")
	le.PutUint32(data[4:8], uint32(len(data)-8))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	input := &cancelOnChunk{Reader: bytes.NewReader(data), cancel: cancel}
	if _, err := readWaveContext(ctx, input, int64(len(data))); !errors.Is(err, context.Canceled) || input.seeks != 2 {
		t.Fatalf("readWaveContext read %d chunks and returned %v", input.seeks, err)
	}
}

func TestWAVJobDeadlineAndCleanup(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "never-published.wav")
	e := NewEngineWithJobTimeout(100 * time.Millisecond)
	e.slots = make(chan struct{}, 1)
	var staged bool
	e.run = func(ctx context.Context, job Job) (JobResult, error) {
		if job.Output != output {
			return JobResult{Output: job.Output}, nil
		}
		return JobResult{}, publishWAV(ctx, job.Output, func(w io.Writer) error {
			if _, err := io.WriteString(w, "staged wave"); err != nil {
				return err
			}
			staged = true
			<-ctx.Done()
			return nil
		})
	}
	batch := Batch{Jobs: []Job{{Output: output}, {Output: filepath.Join(dir, "next.wav")}}}
	result, err := e.Run(t.Context(), batch)
	if err != nil || len(result.Jobs) != 2 || result.Jobs[0].Error != context.DeadlineExceeded.Error() || result.Jobs[1].Error != "" {
		t.Fatalf("run returned %+v, %v", result, err)
	}
	if !staged {
		t.Fatal("job budget expired before staging an output")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("files left after timeout: %v, %v", entries, err)
	}
	if len(e.slots) != 0 {
		t.Fatal("WAV job did not release its slot")
	}
}
