package projects

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

func dryRunCheck(t *testing.T, job JobResult, name string) jobs.Check {
	t.Helper()
	for _, check := range job.Checks {
		if check.Name == name {
			return check
		}
	}
	t.Fatalf("missing %q in %+v", name, job.Checks)
	return jobs.Check{}
}

func TestDryRunWorkerCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, fields, wantEdits, wantEligibility string
	}{
		{"older v1", "", "skipped", "skipped"},
		{"unmodified inspection", `,"eligibility":{"save_project":{"supported":true},"export_wav":{"supported":true}}`, "skipped", "skipped"},
		{"supported", `,"supports_preflight_edits":true,"eligibility":{"save_project":{"supported":true},"export_wav":{"supported":true}}`, "passed", "passed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read, output, dir := t.TempDir(), t.TempDir(), t.TempDir()
			source, project, wav := filepath.Join(read, "source.aup3"), filepath.Join(output, "save.aup4"), filepath.Join(output, "out.wav")
			files(t, source)
			worker := filepath.Join(dir, "worker")
			request := filepath.Join(dir, "observed.json")
			t.Setenv("CAPTURE_REQUEST", request)
			script := `#!/bin/sh
if [ "$1" = --protocol-version ]; then
	printf '1\n'
	exit 0
fi
cat "$1" > "$CAPTURE_REQUEST" || exit 1
printf '%s\n' '{"sample_rate":8000,"tracks":[{"index":0}],"saved_project":"untrusted","exported_wav":"untrusted"` + tc.fields + `}' > "$2"
`
			if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			policy, err := filescope.New([]string{read}, []string{output})
			if err != nil {
				t.Fatal(err)
			}
			defer policy.Close()
			track, split := 0, 1.25
			result, err := NewEngineWithScope(worker, policy).Run(t.Context(), Batch{DryRun: true, Jobs: []Job{
				{ID: "edit", Input: source, OutputProject: project, OutputWAV: wav, Edits: []Edit{{Track: &track, SplitAtSeconds: &split}}},
			}})
			if err != nil || !result.DryRun || result.Status != jobs.Succeeded || len(result.Jobs) != 1 {
				t.Fatal(result, err)
			}
			job := result.Jobs[0]
			if job.ID != "edit" || job.Published != (jobs.Artifacts{}) || job.ExportedWAV != "" || job.SavedProject != "" ||
				dryRunCheck(t, job, "edits").Status != tc.wantEdits || dryRunCheck(t, job, "save_eligibility").Status != tc.wantEligibility ||
				dryRunCheck(t, job, "export_eligibility").Status != tc.wantEligibility {
				t.Fatal(job)
			}
			data, err := os.ReadFile(request)
			if err != nil {
				t.Fatal(err)
			}
			var got workerRequest
			if err := json.Unmarshal(data, &got); err != nil || strings.Contains(string(data), read) || strings.Contains(string(data), output) ||
				got.StagedWAV != "" || got.SaveProject || len(got.Edits) != 0 || len(got.PreflightEdits) != 1 ||
				got.PreflightEdits[0].SplitAtSeconds == nil || *got.PreflightEdits[0].SplitAtSeconds != split {
				t.Fatal(string(data), err)
			}
			if _, err := os.Stat(filepath.Dir(got.StagedProject)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("worker scratch remained", err)
			}
			if entries, err := os.ReadDir(output); err != nil || len(entries) != 0 {
				t.Fatal(entries, err)
			}
		})
	}
}

func TestDryRunProjectEditErrors(t *testing.T) {
	dir := t.TempDir()
	source, worker := filepath.Join(dir, "source.aup3"), filepath.Join(dir, "worker")
	files(t, source)
	const script = `#!/bin/sh
if [ "$1" = --protocol-version ]; then
    echo 1
    exit 0
fi
grep -q '"preflight_edits":' "$1" || exit 1
if grep -q '"split_at_seconds":' "$1"; then
    echo '{"error":{"reason":"invalid_split_point","edit_index":1}}' > "$2"
else
    echo '{"error":{"reason":"track_not_found","edit_index":0}}' > "$2"
fi
exit 1
`
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	track, missing, split := 0, 9, 0.5
	plan := Batch{DryRun: true, Jobs: []Job{
		{Input: source, OutputWAV: filepath.Join(dir, "gap.wav"), Edits: []Edit{
			{Track: &track, Mute: new(bool)}, {Track: &track, SplitAtSeconds: &split},
		}},
		{Input: source, OutputWAV: filepath.Join(dir, "missing.wav"), Edits: []Edit{{Track: &missing, Mute: new(bool)}}},
	}}
	result, err := NewEngine(worker).Run(t.Context(), plan)
	if err != nil || result.Status != jobs.Failed || len(result.Jobs) != 2 {
		t.Fatal(result, err)
	}
	for i, want := range []struct {
		code  jobs.Code
		index int
	}{{jobs.InvalidSplitPoint, 1}, {jobs.TrackNotFound, 0}} {
		job := result.Jobs[i]
		edit := dryRunCheck(t, job, "edits")
		if job.ErrorCode != want.code || job.EditIndex == nil || *job.EditIndex != want.index ||
			dryRunCheck(t, job, "project").Status != "passed" || edit.Status != "failed" || edit.ErrorCode != want.code ||
			dryRunCheck(t, job, "export_eligibility").Reason != "prerequisite_failed" ||
			dryRunCheck(t, job, "wav_destination").Status != "passed" || job.Published != (jobs.Artifacts{}) {
			t.Fatal(job)
		}
		if _, err := os.Lstat(plan.Jobs[i].OutputWAV); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unexpected dry-run output", err)
		}
	}
}

func TestDryRunProjectDestinationsAndEligibility(t *testing.T) {
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	files(t, path("in.aup3"), path("new.aup4-wal"), path("occupied.wav"))
	const script = `#!/bin/sh
if [ "$1" = --protocol-version ]; then
    printf '1\n'
    exit 0
fi
printf '%s\n' '{"sample_rate":44100,"tracks":[],"eligibility":{"save_project":{"supported":false,"reason":"untrusted","message":"untrusted"},"export_wav":{"supported":false,"reason":"no_audio","message":"untrusted"}}}' > "$2"
`
	if err := os.WriteFile(path("worker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	policy, err := filescope.New([]string{dir}, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	for _, scope := range []*filescope.Policy{nil, policy} {
		plan := Batch{DryRun: true, Jobs: []Job{
			{Input: path("in.aup3"), OutputProject: path("new.aup4"), OutputWAV: path("occupied.wav")},
			{Input: path("in.aup3"), OutputWAV: path("blocked.wav")},
			{Input: path("in.aup3")},
		}}
		result, err := NewEngineWithScope(path("worker"), scope).Run(t.Context(), plan)
		if err != nil || result.Status != jobs.Partial || len(result.Jobs) != 3 {
			t.Fatal(result, err)
		}
		blocked := result.Jobs[0]
		if dryRunCheck(t, blocked, "project_destination").ErrorCode != jobs.OutputExists ||
			dryRunCheck(t, blocked, "wav_destination").ErrorCode != jobs.OutputExists ||
			dryRunCheck(t, blocked, "save_eligibility").ErrorCode != "unsupported_project_output" ||
			result.Jobs[1].ErrorCode != "no_audio" || result.Jobs[2].Status != jobs.Succeeded {
			t.Fatal(result)
		}
		if data, err := json.Marshal(result); err != nil || strings.Contains(string(data), "untrusted") {
			t.Fatal(string(data), err)
		}
		for _, job := range result.Jobs {
			if job.Published != (jobs.Artifacts{}) {
				t.Fatal(job)
			}
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 4 {
			t.Fatal(entries, err)
		}
	}
}

func TestDryRunProjectReportsUnavailableWorkerAndLocalFindings(t *testing.T) {
	dir := t.TempDir()
	source, occupied := filepath.Join(dir, "source.aup4"), filepath.Join(dir, "existing.wav")
	files(t, source, occupied)
	result, err := NewEngine(filepath.Join(dir, "missing")).Run(t.Context(), Batch{DryRun: true, Jobs: []Job{
		{Input: source, OutputWAV: occupied},
		{Input: source, Edits: []Edit{{}}},
	}})
	if err == nil || result.ErrorCode != jobs.WorkerUnavailable || len(result.Jobs) != 2 ||
		result.Jobs[0].ErrorCode != jobs.WorkerUnavailable || dryRunCheck(t, result.Jobs[0], "wav_destination").ErrorCode != jobs.OutputExists ||
		dryRunCheck(t, result.Jobs[0], "project").Status != "skipped" || result.Jobs[1].ErrorCode != jobs.InvalidJob {
		t.Fatal(result, err)
	}
}

func TestDryRunProbeTimeoutDoesNotQueueLocalChecks(t *testing.T) {
	dir := t.TempDir()
	source, occupied := filepath.Join(dir, "source.aup4"), filepath.Join(dir, "existing.wav")
	files(t, source, occupied)
	engine := NewEngine(filepath.Join(dir, "worker"))
	engine.probeTimeout = 20 * time.Millisecond
	engine.slots = make(chan struct{}, 1)
	engine.slots <- struct{}{}

	// Keep the worker slot occupied until after the dry run returns. A second
	// queue attempt would stall until the caller's own deadline.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	result, err := engine.Run(ctx, Batch{DryRun: true, Jobs: []Job{{Input: source, OutputWAV: occupied}}})
	if ctx.Err() != nil || !errors.Is(err, context.DeadlineExceeded) || result.ErrorCode != jobs.DeadlineExceeded ||
		len(result.Jobs) != 1 || dryRunCheck(t, result.Jobs[0], "wav_destination").ErrorCode != jobs.OutputExists ||
		dryRunCheck(t, result.Jobs[0], "project").Status != "skipped" || len(engine.slots) != 1 {
		t.Fatal(ctx.Err(), result, err)
	}
}
