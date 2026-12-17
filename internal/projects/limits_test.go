package projects

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProbeDeadlineAndAdmission(t *testing.T) {
	worker := filepath.Join(t.TempDir(), "worker")
	if err := os.WriteFile(worker, []byte("#!/bin/sh\nexec sleep 10\n"), 0700); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(worker)
	e.slots = make(chan struct{}, 1)
	e.probeTimeout = 100 * time.Millisecond

	release, err := e.acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	err = e.probeWorker(t.Context(), worker)
	release()
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "waiting for an Audacity project worker slot") {
		t.Fatalf("probe waited with its only slot occupied: %v", err)
	}

	if err := e.probeWorker(t.Context(), worker); !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "waiting for") {
		t.Fatalf("probe worker exceeded deadline: %v", err)
	}
	if len(e.slots) != 0 {
		t.Fatal("probe did not release its slot")
	}
}

func TestProbeRejectsTruncatedVersion(t *testing.T) {
	worker := filepath.Join(t.TempDir(), "worker")
	script := "#!/bin/sh\nprintf '1\n" + strings.Repeat(" ", maxWorkerLogBytes) + "'\n"
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(worker)
	if err := e.probeWorker(t.Context(), worker); !errors.Is(err, errWorkerProtocol) {
		t.Fatalf("probe returned %v", err)
	}
}

func TestProjectJobDeadlineCleansStagingAndReleasesSlot(t *testing.T) {
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	scratch := filepath.Join(t.TempDir(), "scratch")
	if err := os.Mkdir(scratch, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", scratch)
	dir := t.TempDir()
	input, retry := filepath.Join(dir, "timeout.aup4"), filepath.Join(dir, "retry.aup4")
	project, wav := filepath.Join(dir, "edited.aup4"), filepath.Join(dir, "mixed.wav")
	files(t, input, retry)

	e := NewEngineWithJobTimeout(testWorker(t), time.Second)
	e.slots = make(chan struct{}, 1)
	result, err := e.Run(t.Context(), Batch{Jobs: []Job{{Input: input, OutputProject: project, OutputWAV: wav}}})
	if err != nil || len(result.Jobs) != 1 || result.Jobs[0].Error != context.DeadlineExceeded.Error() {
		t.Fatalf("run returned %+v, %v", result, err)
	}
	if _, err := os.Stat(input + ".started"); err != nil {
		t.Fatalf("worker did not stage outputs before timing out: %v", err)
	}
	for _, path := range []string{project, wav} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("output %s should be absent: %v", path, err)
		}
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Fatalf("scratch files left after timeout: %v, %v", entries, err)
	}
	if dirs, err := filepath.Glob(filepath.Join(dir, ".audacity-project-*")); err != nil || len(dirs) != 0 {
		t.Fatalf("staged output directories left after timeout: %v, %v", dirs, err)
	}
	if len(e.slots) != 0 {
		t.Fatal("worker did not release its slot")
	}
	result, err = e.Run(t.Context(), Batch{Jobs: []Job{{Input: retry, OutputProject: project, OutputWAV: wav}}})
	if err != nil || result.Failed() || result.Jobs[0].SavedProject != project || result.Jobs[0].ExportedWAV != wav {
		t.Fatalf("retry returned %+v, %v", result, err)
	}
}

func TestOversizedWorkerResponseAndNoisyDiagnostics(t *testing.T) {
	dir := t.TempDir()
	large, noisy := filepath.Join(dir, "oversized.aup4"), filepath.Join(dir, "noisy.aup4")
	output := filepath.Join(dir, "never-published.wav")
	files(t, large, noisy)
	e := NewEngine(testWorker(t))
	result, err := e.Run(t.Context(), Batch{Jobs: []Job{{Input: large, OutputWAV: output}, {Input: noisy}}})
	if err != nil || len(result.Jobs) != 2 {
		t.Fatalf("run returned %+v, %v", result, err)
	}
	if !strings.Contains(result.Jobs[0].Error, "worker response exceeds the 262144-byte limit") || result.Jobs[0].ExportedWAV != "" {
		t.Fatalf("oversized response returned %+v", result.Jobs[0])
	}
	if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("output should be absent: %v", err)
	}
	diagnostics := result.Jobs[1].Error
	if !strings.HasSuffix(diagnostics, "[worker diagnostics truncated]") ||
		!strings.Contains(diagnostics, strings.Repeat("x", maxWorkerLogBytes)) || strings.Contains(diagnostics, strings.Repeat("x", maxWorkerLogBytes+1)) {
		t.Fatalf("worker diagnostics not capped: %d bytes", len(diagnostics))
	}
}

func TestProjectWorkerResponsesShareBatchBudget(t *testing.T) {
	input := filepath.Join(t.TempDir(), "bounded.aup4")
	files(t, input)
	e := NewEngine(testWorker(t))
	jobs := make([]Job, 32)
	jobs[0].Input = input
	result, err := e.Run(t.Context(), Batch{Jobs: jobs})
	if err != nil || len(result.Jobs) != len(jobs) || !strings.Contains(result.Jobs[0].Error, "worker response exceeds the 131072-byte limit") {
		t.Fatalf("response budget did not account for batch size: %+v, %v", result.Jobs, err)
	}
	result, err = e.Run(t.Context(), Batch{Jobs: jobs[:1]})
	if err != nil || result.Failed() || result.Jobs[0].SampleRate != 48000 {
		t.Fatalf("smaller batch returned %+v, %v", result, err)
	}
}
