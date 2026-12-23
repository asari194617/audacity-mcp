package audio

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/progress"
)

func TestWAVPublicationChecksDestinationBeforeAndAfterRendering(t *testing.T) {
	for _, mode := range []string{"unrestricted", "restricted"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "output.wav")
			publish := func(build func(io.Writer) error) error {
				return publishWAV(t.Context(), path, build)
			}
			if mode == "restricted" {
				policy, err := filescope.New(nil, []string{dir})
				if err != nil {
					t.Fatal(err)
				}
				defer policy.Close()
				output, err := policy.OpenOutput(path)
				if err != nil {
					t.Fatal(err)
				}
				defer output.Close()
				publish = func(build func(io.Writer) error) error {
					return publishScopedWAV(t.Context(), output, build)
				}
			}

			// Another writer claims the name after our initial check.
			err := publish(func(io.Writer) error {
				return os.WriteFile(path, []byte("winner"), 0600)
			})
			if jobs.NewOutcome(err).ErrorCode != jobs.OutputExists {
				t.Fatalf("late collision returned %v", err)
			}
			retry := func() {
				t.Helper()
				err := publish(func(io.Writer) error {
					t.Fatal("render called with an occupied destination")
					return nil
				})
				if jobs.NewOutcome(err).ErrorCode != jobs.OutputExists {
					t.Fatalf("occupied destination returned %v", err)
				}
			}
			retry()
			if data, err := os.ReadFile(path); err != nil || string(data) != "winner" {
				t.Fatalf("competing output = %q, %v", data, err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("missing.wav", path); err != nil {
				t.Fatal(err)
			}
			retry()
			if target, err := os.Readlink(path); err != nil || target != "missing.wav" {
				t.Fatalf("dangling symlink = %q, %v", target, err)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Fatalf("output directory after collisions: %v, %v", entries, err)
			}
		})
	}
}

func TestWAVCancellationAfterStagingPreventsPublication(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dir := t.TempDir()
	output := filepath.Join(dir, "output.wav")
	err := publishWAV(ctx, output, func(out io.Writer) error {
		if err := writeWaveHeader(out, wave{channels: 1, rate: 8000}, 0); err != nil {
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

func TestWAVPublishingProgressPrecedesPublication(t *testing.T) {
	for _, mode := range []string{"unrestricted", "restricted"} {
		t.Run(mode, func(t *testing.T) {
			input := filepath.Join(t.TempDir(), "input.wav")
			outputDir := t.TempDir()
			output := filepath.Join(outputDir, "output.wav")
			makeWave(t, input, 8000, 1, []float32{.25})
			engine := NewEngine()
			if mode == "restricted" {
				policy, err := filescope.New([]string{filepath.Dir(input)}, []string{outputDir})
				if err != nil {
					t.Fatal(err)
				}
				defer policy.Close()
				engine = NewEngineWithScope(policy)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var publishing []int
			ctx = progress.WithReporter(ctx, func(update progress.Update) {
				if update.Phase == progress.Publishing {
					publishing = append(publishing, update.Job)
					cancel()
				}
			})
			result, err := engine.Run(ctx, Batch{Jobs: []Job{{Input: input, Output: output}}})
			if err != nil || result.Status != jobs.Canceled || result.Jobs[0].Published.WAV != "" ||
				len(publishing) != 1 || publishing[0] != 0 {
				t.Fatalf("batch = %+v, %v, publishing jobs = %v", result, err, publishing)
			}
			if entries, err := os.ReadDir(outputDir); err != nil || len(entries) != 0 {
				t.Fatalf("output directory after cancellation: %v, %v", entries, err)
			}
		})
	}
}
