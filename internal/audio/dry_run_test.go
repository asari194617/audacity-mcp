package audio

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

func checkNamed(t *testing.T, checks []jobs.Check, name string) jobs.Check {
	t.Helper()
	for _, check := range checks {
		if check.Name == name {
			return check
		}
	}
	t.Fatalf("missing %q in %+v", name, checks)
	return jobs.Check{}
}

func TestDryRunWAVChecksPlanWithoutRendering(t *testing.T) {
	dir := t.TempDir()
	source, output := filepath.Join(dir, "source.wav"), filepath.Join(dir, "out.wav")
	// A sample scan would fail. Validation only needs this file's header.
	makeWave(t, source, 8000, 1, []float32{0, float32(math.NaN()), 0})
	engine := NewEngine()
	engine.run = func(context.Context, Job) (JobResult, error) { panic("unexpected execution") }
	plan := Batch{DryRun: true, Jobs: []Job{{ID: "valid", Input: source, Output: output, StartSeconds: ptr(1. / 8000),
		Effects: []Effect{{Type: "low_pass", CutoffHz: ptr(1000.)}}}}}
	result, err := engine.Run(t.Context(), plan)
	if err != nil || !result.DryRun || result.Status != jobs.Succeeded || len(result.Jobs) != 1 {
		t.Fatal(result, err)
	}
	job := result.Jobs[0]
	if job.ID != "valid" || job.Frames != 2 || job.Published != (jobs.Artifacts{}) || job.Requested.WAV != output ||
		checkNamed(t, job.Checks, "effects").Status != "passed" || checkNamed(t, job.Checks, "render").Status != "skipped" {
		t.Fatal(job)
	}
	if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}

	// A new occupant after preflight must still defeat execution.
	if err := os.WriteFile(output, []byte("occupied"), 0600); err != nil {
		t.Fatal(err)
	}
	makeWave(t, source, 8000, 1, []float32{0, 0, 0})
	plan.DryRun = false
	result, err = NewEngine().Run(t.Context(), plan)
	if err != nil || result.DryRun || result.Jobs[0].ErrorCode != jobs.OutputExists || result.Jobs[0].Checks != nil {
		t.Fatal(result, err)
	}
	if data, err := os.ReadFile(output); err != nil || string(data) != "occupied" {
		t.Fatal(err, string(data))
	}
}

func TestDryRunWAVRetainsIndependentFindings(t *testing.T) {
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	makeWave(t, path("in.wav"), 8000, 1, []float32{0, 1})
	if err := os.Symlink("missing", path("occupied.wav")); err != nil {
		t.Fatal(err)
	}
	result, err := NewEngine().Run(t.Context(), Batch{DryRun: true, Jobs: []Job{
		{ID: "trim", Input: path("in.wav"), Output: path("occupied.wav"), EndSeconds: ptr(7.), Effects: []Effect{{Type: "amplify"}}},
		{ID: "filter", Input: path("in.wav"), Output: path("next.wav"), Effects: []Effect{{Type: "low_pass", CutoffHz: ptr(4000.)}}},
		{ID: "dependency", Input: path("next.wav"), Output: path("missing/final.wav")},
		{ID: "duplicate", Input: path("in.wav"), Output: path("next.wav")},
		{ID: "ready", Input: path("in.wav"), Output: path("ready.wav")},
	}})
	if err == nil || result.Status != jobs.Invalid || result.ErrorCode != jobs.InvalidBatch ||
		checkNamed(t, result.Checks, "dependencies").Status != "failed" || len(result.Jobs) != 5 {
		t.Fatal(result, err)
	}
	for i, job := range result.Jobs {
		if job.Index != i || job.Published != (jobs.Artifacts{}) {
			t.Fatal(job)
		}
	}
	trim, filter, dependent := result.Jobs[0], result.Jobs[1], result.Jobs[2]
	if checkNamed(t, trim.Checks, "trim").ErrorCode != jobs.InvalidJob || checkNamed(t, trim.Checks, "effects").ErrorCode != jobs.InvalidJob ||
		checkNamed(t, trim.Checks, "wav_destination").ErrorCode != jobs.OutputExists ||
		checkNamed(t, filter.Checks, "effects").ErrorCode != jobs.InvalidJob || checkNamed(t, filter.Checks, "dependencies").ErrorCode != "path_conflict" ||
		checkNamed(t, dependent.Checks, "wav_header").ErrorCode != jobs.InputNotFound || checkNamed(t, dependent.Checks, "trim").Status != "skipped" ||
		checkNamed(t, dependent.Checks, "wav_destination").ErrorCode != jobs.PublicationFailed || result.Jobs[3].ErrorCode != "path_conflict" ||
		result.Jobs[4].Status != jobs.Succeeded {
		t.Fatal(result)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
}

func TestDryRunWAVHonorsScopeAndCancellation(t *testing.T) {
	read, outside, write := t.TempDir(), t.TempDir(), t.TempDir()
	source := filepath.Join(read, "input.wav")
	makeWave(t, source, 8000, 1, []float32{.5})
	if err := os.Symlink(outside, filepath.Join(write, "link")); err != nil {
		t.Fatal(err)
	}
	policy, err := filescope.New([]string{read}, []string{write})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	engine := NewEngineWithScope(policy)
	plan := Batch{DryRun: true, Jobs: []Job{
		{Input: source, Output: filepath.Join(write, "link", "out.wav")},
		{Input: filepath.Join(outside, "file.wav"), Output: filepath.Join(write, "valid.wav")},
		{Input: source, Output: filepath.Join(write, "ok.wav")},
	}}
	result, err := engine.Run(t.Context(), plan)
	if err != nil || result.Status != jobs.Partial || result.Jobs[0].ErrorCode != jobs.PublicationFailed ||
		result.Jobs[1].ErrorCode != jobs.InputUnreadable || result.Jobs[2].Status != jobs.Succeeded {
		t.Fatal(result, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result, err = engine.Run(ctx, plan)
	if err != nil || result.Status != jobs.Canceled || checkNamed(t, result.Jobs[0].Checks, "job").Reason != "canceled" {
		t.Fatal(result, err)
	}
	if entries, err := os.ReadDir(write); err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
}

func TestDryRunNormalizedPreviews(t *testing.T) {
	const rate = 8000
	dir := t.TempDir()
	source := filepath.Join(dir, "source.wav")
	// Any normalization pass over the trimmed clip would encounter the NaN.
	makeWave(t, source, rate, 1, []float32{0, 0, float32(math.NaN()), .5, 0, 0, 0, 0})
	preview := &Preview{StartSeconds: ptr(.6 / rate), EndSeconds: ptr(3.6 / rate)}
	valid := Job{
		Input: source, Output: filepath.Join(dir, "valid.wav"),
		StartSeconds: ptr(2. / rate), EndSeconds: ptr(7. / rate),
		Preview: preview, Normalization: &Normalization{Mode: NormalizePeak, Target: ptr(-3.)},
	}
	outOfBounds := valid
	outOfBounds.Output = filepath.Join(dir, "long.wav")
	// The source has eight frames, but the trimmed timeline has only five.
	outOfBounds.Preview = &Preview{StartSeconds: ptr(0.), EndSeconds: ptr(6. / rate)}
	badTarget := valid
	badTarget.Output = filepath.Join(dir, "target.wav")
	badTarget.Normalization = &Normalization{Mode: NormalizeLUFS, Target: ptr(-71.)}
	badTrim := valid
	badTrim.Output = filepath.Join(dir, "trim.wav")
	badTrim.EndSeconds = ptr(1.)
	result, err := NewEngine().Run(t.Context(), Batch{DryRun: true, Jobs: []Job{valid, outOfBounds, badTarget, badTrim}})
	if err != nil || result.Status != jobs.Partial || len(result.Jobs) != 4 {
		t.Fatal(result, err)
	}
	for _, job := range result.Jobs {
		if job.Published != (jobs.Artifacts{}) || job.Normalization != nil || job.Preview != nil {
			t.Fatalf("unexpected rendering or publication result: %+v", job)
		}
	}
	good, bounds, target, trim := result.Jobs[0], result.Jobs[1], result.Jobs[2], result.Jobs[3]
	if good.Status != jobs.Succeeded || good.Frames != 3 || checkNamed(t, good.Checks, "preview").Status != "passed" ||
		checkNamed(t, good.Checks, "normalization").Reason != "execution_only" || checkNamed(t, good.Checks, "wav_size").Status != "passed" {
		t.Fatal(good)
	}
	if bounds.ErrorCode != jobs.InvalidJob || bounds.Frames != 0 || checkNamed(t, bounds.Checks, "preview").ErrorCode != jobs.InvalidJob ||
		checkNamed(t, bounds.Checks, "wav_size").Reason != "prerequisite_failed" || checkNamed(t, trim.Checks, "preview").Reason != "prerequisite_failed" {
		t.Fatal(bounds, trim)
	}
	if target.ErrorCode != jobs.InvalidJob || checkNamed(t, target.Checks, "parameters").ErrorCode != jobs.InvalidJob {
		t.Fatal(target)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
}

func TestDryRunPreviewRIFFSize(t *testing.T) {
	// A 2 GiB PCM16 source fits RIFF but a full-length float render would overflow.
	w := wave{channels: 2, bits: 16, rate: 48000, dataSize: 1 << 31}
	var full, excerpt jobs.Validation
	validateWAVOutput(&full, w, w.frames(), nil)
	frames := validateWAVOutput(&excerpt, w, w.frames(), &Preview{StartSeconds: ptr(1.), EndSeconds: ptr(2.)})
	if checkNamed(t, full.Checks, "wav_size").Status != "failed" || frames != 48000 ||
		checkNamed(t, excerpt.Checks, "wav_size").Status != "passed" {
		t.Fatal(full, excerpt, frames)
	}
}
