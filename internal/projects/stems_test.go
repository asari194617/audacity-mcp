package projects

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/progress"
)

func stemWorker(t *testing.T) string {
	t.Helper()
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	worker := filepath.Join(t.TempDir(), "worker")
	script := "#!/bin/sh\nexec '" + strings.ReplaceAll(executable, "'", "'\"'\"'") + "' -test.run='^TestStemWorkerProcess$' -- \"$@\"\n"
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return worker
}

func TestStemWorkerProcess(t *testing.T) {
	separator := slices.Index(os.Args, "--")
	if separator < 0 {
		return
	}
	args := os.Args[separator+1:]
	if slices.Equal(args, []string{"--protocol-version"}) {
		fmt.Println("1")
		os.Exit(0)
	}
	var request workerRequest
	data, err := os.ReadFile(args[0])
	if err != nil || json.Unmarshal(data, &request) != nil || request.SaveProject || len(request.Edits) != 0 {
		t.Fatal(err, string(data))
	}
	source, err := os.ReadFile(request.Input)
	if err != nil || string(source) != "untouched input" {
		t.Fatal("unexpected source", err)
	}
	format := &workerStem{Track: request.StemTrack, Frames: 48000, Channels: 2}
	if request.StemSnapshot != "" {
		if request.StemTrack != nil || request.StagedWAV != "" {
			t.Fatal("unexpected render in inspection")
		}
		if err := os.WriteFile(request.StemSnapshot, source, 0600); err != nil {
			t.Fatal(err)
		}
	} else {
		if filepath.Base(request.Input) != "snapshot.aup4" || request.StemTrack == nil {
			t.Fatal("unexpected render request", request)
		}
		if err := os.WriteFile(request.StagedWAV, []byte(fmt.Sprint(*request.StemTrack)), 0600); err != nil {
			t.Fatal(err)
		}
		switch os.Getenv("STEM_TEST_MODE") {
		case "wrong_track":
			(*format.Track)++
		case "wrong_duration":
			format.Frames++
		case "missing_ack":
			format = nil
		case "worker_failure":
			os.Exit(1)
		}
	}
	response := workerResponse{SampleRate: 48000, Tracks: []workerTrack{{Index: 0}, {Index: 1}, {Index: 2}}, Stem: format}
	data, err = json.Marshal(response)
	if err != nil || os.WriteFile(args[1], data, 0600) != nil {
		t.Fatal("cannot write test response", err)
	}
	os.Exit(0)
}

func stemFixture(t *testing.T) StemBatch {
	t.Helper()
	dir := t.TempDir()
	input := filepath.Join(dir, "mix.aup3")
	files(t, input)
	batch := StemBatch{Input: input, Workers: 1}
	for i, track := range []int{2, 0, 1} {
		batch.Stems = append(batch.Stems, Stem{ID: fmt.Sprint(i), Track: &track, OutputWAV: filepath.Join(dir, fmt.Sprintf("track-%d.wav", track))})
	}
	return batch
}

func TestStemsRejectInvalidBatchesBeforeWorker(t *testing.T) {
	e := NewEngine("")
	for _, change := range []func(*StemBatch){
		func(b *StemBatch) { b.Input = "mix.wav" },
		func(b *StemBatch) { b.Workers = MaxWorkers + 1 },
		func(b *StemBatch) { b.Stems = nil },
		func(b *StemBatch) { b.Stems[0].Track = nil },
		func(b *StemBatch) { *b.Stems[1].Track = -1 },
		func(b *StemBatch) { b.Stems[0].OutputWAV = "" },
		func(b *StemBatch) { b.Stems[0].Track = b.Stems[1].Track },
		func(b *StemBatch) { b.Stems[0].OutputWAV = b.Stems[2].OutputWAV },
		func(b *StemBatch) { b.Stems[0].OutputWAV = b.Input },
	} {
		batch := stemFixture(t)
		change(&batch)
		result, err := e.ExportStems(t.Context(), batch)
		if err == nil || result.ErrorCode != jobs.InvalidBatch || len(result.Jobs) != 0 {
			t.Fatal(result, err)
		}
	}
}

func TestStemsReportPublishedPathsAndReuseSnapshot(t *testing.T) {
	batch := stemFixture(t)
	batch.Workers = 0
	existing := batch.Stems[1].OutputWAV
	files(t, existing)
	*batch.Stems[2].Track = 5
	ctx := progress.WithReporter(t.Context(), func(update progress.Update) {
		if update.Phase == progress.Queued {
			// Editing the original after inspection cannot change the render.
			if err := os.WriteFile(batch.Input, []byte("updated input"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	})
	result, err := NewEngine(stemWorker(t)).ExportStems(ctx, batch)
	if err != nil || result.Status != jobs.Partial || result.SampleRate != 48000 || result.Frames != 48000 || result.Channels != 2 {
		t.Fatal(result, err)
	}
	for i, outcome := range result.Jobs {
		stem := batch.Stems[i]
		if outcome.Index != i || outcome.ID != stem.ID || outcome.Track != *stem.Track || outcome.Requested.WAV != stem.OutputWAV {
			t.Fatal(outcome)
		}
	}
	if result.Jobs[0].Published.WAV != batch.Stems[0].OutputWAV ||
		result.Jobs[1].ErrorCode != jobs.OutputExists || result.Jobs[1].Published.WAV != "" ||
		result.Jobs[2].ErrorCode != jobs.InvalidJob || result.Jobs[2].Published.WAV != "" {
		t.Fatal(result)
	}
	for path, want := range map[string]string{batch.Stems[0].OutputWAV: "2", existing: "untouched input"} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatal(path, string(data), err)
		}
	}
}

func TestStemsFailClosedWithoutWorkerConfirmation(t *testing.T) {
	batch := stemFixture(t)
	batch.Stems = batch.Stems[:1]
	for _, worker := range []string{"", testWorker(t)} {
		result, err := NewEngine(worker).ExportStems(t.Context(), batch)
		if err == nil || result.ErrorCode != jobs.WorkerUnavailable || result.Jobs[0].Published.WAV != "" {
			t.Fatal(result, err)
		}
	}
	e := NewEngine(stemWorker(t))
	for _, mode := range []string{"missing_ack", "wrong_track", "wrong_duration", "worker_failure"} {
		t.Setenv("STEM_TEST_MODE", mode)
		result, err := e.ExportStems(t.Context(), batch)
		if err != nil || result.Status != jobs.Failed || result.Jobs[0].ErrorCode != jobs.WorkerFailed || result.Jobs[0].Published.WAV != "" {
			t.Fatal(mode, result, err)
		}
		if _, err := os.Stat(batch.Stems[0].OutputWAV); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(mode, err)
		}
	}
}

func TestStemsRespectFilesystemScope(t *testing.T) {
	batch := stemFixture(t)
	output := t.TempDir()
	policy, err := filescope.New([]string{filepath.Dir(batch.Input)}, []string{output})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	e := NewEngineWithScope(stemWorker(t), policy)
	batch.Stems[0].OutputWAV = filepath.Join(output, "ok.wav")
	batch.Stems[2].OutputWAV = filepath.Join(output, "invalid.mp3")
	result, err := e.ExportStems(t.Context(), batch)
	if err != nil || result.Status != jobs.Partial || result.Jobs[0].Published.WAV != batch.Stems[0].OutputWAV ||
		result.Jobs[1].ErrorCode != jobs.PublicationFailed || result.Jobs[2].ErrorCode != jobs.InvalidJob {
		t.Fatal(result, err)
	}
	if _, err := os.Stat(batch.Stems[1].OutputWAV); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	files(t, batch.Input+"-wal")
	result, err = e.ExportStems(t.Context(), batch)
	if err == nil || result.ErrorCode != jobs.InputUnreadable || len(result.Jobs) != 3 {
		t.Fatal(result, err)
	}
}

func TestStemCancellationKeepsOnlyPublishedOutputs(t *testing.T) {
	batch := stemFixture(t)
	e := NewEngine(stemWorker(t))
	scratch := t.TempDir()
	t.Setenv("TMPDIR", scratch)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx = progress.WithReporter(ctx, func(update progress.Update) {
		if update.Job == 1 && update.Phase == progress.Publishing {
			cancel()
		}
	})
	result, err := e.ExportStems(ctx, batch)
	if err != nil || result.Status != jobs.Partial || result.Jobs[0].Published.WAV != batch.Stems[0].OutputWAV {
		t.Fatal(result, err)
	}
	for _, job := range result.Jobs[1:] {
		if job.Status != jobs.Canceled || job.Published.WAV != "" {
			t.Fatal(job)
		}
		if _, err := os.Stat(job.Requested.WAV); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	if dirs, err := os.ReadDir(scratch); err != nil || len(dirs) > 0 || len(e.slots) > 0 {
		t.Fatal(dirs, err)
	}
}
