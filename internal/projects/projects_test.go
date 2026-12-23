package projects

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/progress"
)

func testWorker(t *testing.T) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	worker := filepath.Join(t.TempDir(), "worker")
	script := "#!/bin/sh\nexec '" + strings.ReplaceAll(executable, "'", "'\"'\"'") + "' -test.run='^TestWorkerProcess$' -- \"$@\"\n"
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return worker
}

func TestWorkerProcess(t *testing.T) {
	separator := slices.Index(os.Args, "--")
	if separator < 0 {
		return
	}
	args := os.Args[separator+1:]
	if slices.Equal(args, []string{"--protocol-version"}) {
		fmt.Println("1")
		os.Exit(0)
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		t.Fatal(err)
	}
	var request struct {
		Input                string `json:"input"`
		StagedProject        string `json:"staged_project"`
		StagedWAV            string `json:"staged_wave"`
		Save                 bool   `json:"save_project"`
		IncludeClipIntervals bool   `json:"include_clip_intervals"`
		ReportExport         bool   `json:"report_export_progress"`
	}
	if err := json.Unmarshal(data, &request); err != nil {
		t.Fatal(err)
	}
	base := filepath.Base(request.Input)
	if (base == "source.aup3" || base == "source.aup4") && strings.HasPrefix(filepath.Base(filepath.Dir(request.Input)), "audacity-project-") {
		// Unrestricted history copies its input into worker scratch but uses
		// the existing same-directory publication stage for project outputs.
		projectDir := filepath.Dir(request.StagedProject)
		if filepath.Dir(request.Input) != filepath.Dir(args[0]) ||
			(projectDir != filepath.Dir(args[0]) && !strings.HasPrefix(filepath.Base(projectDir), ".audacity-project-")) ||
			(request.StagedWAV != "" && filepath.Dir(request.StagedWAV) != filepath.Dir(args[0])) {
			t.Fatal("expected private worker paths", request)
		}
		data, err := os.ReadFile(request.Input)
		if err != nil || (string(data) != "untouched input" && string(data) != "saved project") {
			t.Fatal("expected a copy of the fixture or saved snapshot", err, string(data))
		}
	}
	if strings.HasPrefix(base, "parallel-") {
		parent := filepath.Dir(request.Input)
		if err := os.WriteFile(request.Input+".started", nil, 0600); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(4 * time.Second)
		for {
			ready, err := filepath.Glob(filepath.Join(parent, "parallel-*.started"))
			if err != nil {
				t.Fatal(err)
			}
			if len(ready) == 2 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("jobs did not overlap")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if strings.HasPrefix(base, "invalid") {
		fmt.Fprintln(os.Stdout, "synthetic native progress")
		fmt.Fprintf(os.Stderr, "synthetic worker detail %q\n", request.Input)
		fmt.Fprint(os.Stderr, strings.Repeat("x", workerLogLimit))
		fmt.Fprint(os.Stderr, "after diagnostic limit")
		os.Exit(1)
	}
	if request.Save {
		if err := os.WriteFile(request.StagedProject, []byte("saved project"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if request.StagedWAV != "" {
		if err := os.WriteFile(request.StagedWAV, []byte("exported wave"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	switch base {
	case "timeout.aup4":
		if err := os.WriteFile(request.Input+".started", nil, 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Second)
	case "oversized.aup4":
		if err := os.WriteFile(args[1], nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(args[1], maxWorkerResponseBytes+1); err != nil {
			t.Fatal(err)
		}
		os.Exit(0)
	case "noisy.aup4":
		fmt.Fprintln(os.Stderr, strings.Repeat("x", workerLogLimit*4))
		os.Exit(1)
	}
	if strings.HasPrefix(base, "race") {
		if err := os.WriteFile(filepath.Join(filepath.Dir(request.Input), "raced.wav"), []byte("other writer"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if strings.HasPrefix(base, "history-inspection-") && !request.Save {
		// Model a worker that leaves WAL-mode SQLite sidecars after opening
		// an inspection input. They must be next to a scratch copy.
		for _, suffix := range sqliteSidecars {
			if err := os.WriteFile(request.Input+suffix, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	response := `{"sample_rate":48000,"tracks":[]}`
	if base == "bounded.aup4" {
		response += strings.Repeat(" ", (128<<10)+1-len(response))
	}
	if base == "progress-details.aup4" {
		if !request.ReportExport || !request.IncludeClipIntervals {
			t.Fatal("expected optional worker request fields", request)
		}
		fmt.Fprintln(os.Stdout, "audacity-export-progress 50")
		response = `{"sample_rate":48000,"tracks":[{"name":"demo","clip_intervals":[{"start_seconds":0.5,"end_seconds":1.0}]}],
			"eligibility":{"save_project":{"supported":true},"export_wav":{"supported":true}}}`
	}
	if err := os.WriteFile(args[1], []byte(response), 0600); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}

func files(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if err := os.WriteFile(path, []byte("untouched input"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestParallelProjectJobsKeepOrderAndSourceFiles(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "parallel-first.aup3"), filepath.Join(dir, "parallel-second.aup4")
	project, wav := filepath.Join(dir, "edited.aup4"), filepath.Join(dir, "second.wav")
	files(t, first, second)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	result, err := NewEngine(testWorker(t)).Run(ctx, Batch{Workers: 2, Jobs: []Job{
		{Input: first, OutputProject: project},
		{Input: second, OutputWAV: wav},
	}})
	if err != nil || result.Failed() || result.Jobs[0].SavedProject != project || result.Jobs[1].ExportedWAV != wav {
		t.Fatalf("%+v, %v", result, err)
	}
	for _, source := range []string{first, second} {
		if data, err := os.ReadFile(source); err != nil || string(data) != "untouched input" {
			t.Fatal(source, err)
		}
	}
}

func TestFailedProjectIsIndependentAndNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	good, invalid := filepath.Join(dir, "example.aup4"), filepath.Join(dir, "invalid.aup3")
	out, existing, failed := filepath.Join(dir, "output.aup4"), filepath.Join(dir, "existing.wav"), filepath.Join(dir, "failed.wav")
	files(t, good, invalid, existing)
	e := NewEngine(testWorker(t))
	result, err := e.Run(t.Context(), Batch{Jobs: []Job{
		{Input: good, OutputWAV: existing},
		{Input: invalid, OutputWAV: failed},
		{Input: good, OutputProject: out},
	}})
	if err != nil || result.Status != jobs.Partial || result.Jobs[0].ErrorCode != jobs.OutputExists ||
		result.Jobs[1].ErrorCode != jobs.WorkerFailed || result.Jobs[1].Error != "Audacity project worker failed" || result.Jobs[2].Error != "" {
		t.Fatalf("%+v, %v", result, err)
	}
	if data, err := os.ReadFile(existing); err != nil || string(data) != "untouched input" {
		t.Fatal(err, string(data))
	}
	if _, err := os.Stat(failed); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestResultReportsAnOutputPublishedBeforeACompetingWriter(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "race.aup4")
	project, wav := filepath.Join(dir, "published.aup4"), filepath.Join(dir, "raced.wav")
	files(t, input)
	engine := NewEngine(testWorker(t))
	result, err := engine.Run(t.Context(), Batch{Jobs: []Job{{ID: "edit", Input: input, OutputProject: project, OutputWAV: wav}}})
	if err != nil || result.Status != jobs.Partial || result.Jobs[0].SavedProject != project || result.Jobs[0].ExportedWAV != "" {
		t.Fatal(result, err)
	}
	job := result.Jobs[0]
	if job.Status != jobs.Partial || job.ErrorCode != jobs.OutputExists || job.Index != 0 || job.ID != "edit" ||
		job.Requested != (jobs.Artifacts{Project: project, WAV: wav}) || job.Published != (jobs.Artifacts{Project: project}) {
		t.Fatalf("%+v", job)
	}
	recovered := filepath.Join(dir, "recovered.wav")
	retry, err := engine.Run(t.Context(), Batch{Jobs: []Job{{ID: job.ID, Input: input, OutputWAV: recovered}}})
	if err != nil || retry.Status != jobs.Succeeded || retry.Jobs[0].Published != (jobs.Artifacts{WAV: recovered}) {
		t.Fatal(retry, err)
	}
	if got, err := os.ReadFile(wav); err != nil || string(got) != "other writer" {
		t.Fatal(err, string(got))
	}
}

func TestValidatesProjectJobsAndWorker(t *testing.T) {
	e := NewEngine(filepath.Join(t.TempDir(), "missing"))
	for _, b := range []Batch{
		{},
		{Workers: 9, Jobs: []Job{{Input: "test.aup4"}}},
		{Jobs: []Job{{OutputWAV: "same.wav"}, {OutputWAV: "same.wav"}}},
	} {
		if result, err := e.Run(t.Context(), b); err == nil || result.Status != jobs.Invalid ||
			result.ErrorCode != jobs.InvalidBatch || len(result.Jobs) != 0 {
			t.Fatal("expected invalid batch", result, err)
		}
	}
	batch := Batch{Jobs: []Job{{Input: "test.aup4", OutputWAV: "test.wav"}}}
	result, err := e.Run(t.Context(), batch)
	if err == nil || result.Status != jobs.Failed || result.ErrorCode != jobs.WorkerUnavailable ||
		result.Jobs[0].ErrorCode != jobs.WorkerUnavailable || result.Jobs[0].Requested.WAV != "test.wav" {
		t.Fatal(result, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result, err = e.Run(ctx, batch)
	if !errors.Is(err, context.Canceled) || result.Status != jobs.Canceled || result.Jobs[0].ErrorCode != jobs.RequestCanceled ||
		result.Jobs[0].Published != (jobs.Artifacts{}) {
		t.Fatal(result, err)
	}
	index, bad := 1, 2.
	for _, job := range []Job{
		{Input: "x.wav"},
		{Input: "x.aup3", OutputProject: "y.aup3"},
		{Input: "x.aup4", OutputWAV: "y.flac"},
		{Input: "x.aup4", Edits: []Edit{{Track: &index, Pan: &bad}}},
		{Input: "x.aup4", OutputProject: "y.aup4", Edits: []Edit{{Track: &index, Pan: &bad}}},
		{Input: "x.aup4", OutputProject: "y.aup4", Edits: []Edit{{Track: &index}}},
	} {
		if err := validateJob(job); err == nil {
			t.Fatal("accepted invalid job", job)
		}
	}
}

func TestScopedProjectsKeepWorkerFilesPrivate(t *testing.T) {
	read, output, outside := t.TempDir(), t.TempDir(), t.TempDir()
	source := filepath.Join(read, "project.aup3")
	withWAL := filepath.Join(read, "wal.aup3")
	withSHM := filepath.Join(read, "shm.aup4")
	withJournal := filepath.Join(read, "journal.aup4")
	external := filepath.Join(outside, "external.aup4")
	projectOut, waveOut := filepath.Join(output, "allowed.aup4"), filepath.Join(output, "allowed.wav")
	existing, reserved := filepath.Join(output, "existing.aup4"), filepath.Join(output, "reserved.aup4")
	projectLink := filepath.Join(read, "link.aup3")
	outputLink := filepath.Join(output, "link")
	files(t, source, withWAL, withSHM, withJournal, withJournal+"-journal", withSHM+"-shm", external, existing, reserved+"-wal")
	if err := os.Symlink(external, withWAL+"-wal"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("project.aup3", projectLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, outputLink); err != nil {
		t.Fatal(err)
	}
	policy, err := filescope.New([]string{read}, []string{output})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()

	result, err := NewEngineWithScope(testWorker(t), policy).Run(t.Context(), Batch{Jobs: []Job{
		{Input: source},
		{Input: source, OutputProject: projectOut, OutputWAV: waveOut},
		{Input: external},
		{Input: projectLink},
		{Input: withWAL},
		{Input: withSHM},
		{Input: withJournal},
		{Input: source, OutputProject: filepath.Join(read, "denied.aup4")},
		{Input: source, OutputWAV: filepath.Join(outputLink, "denied.wav")},
		{Input: source, OutputProject: existing},
		{Input: source, OutputProject: reserved},
	}})
	if err != nil || result.Jobs[0].Error != "" || result.Jobs[1].Error != "" ||
		result.Jobs[1].SavedProject != projectOut || result.Jobs[1].ExportedWAV != waveOut {
		t.Fatal(result, err)
	}
	for index, expected := range []string{"outside configured roots", "regular file", "SQLite sidecar", "SQLite sidecar", "SQLite sidecar",
		"outside configured roots", "filesystem scope", "already exists", "already exists"} {
		if !strings.Contains(result.Jobs[index+2].Error, expected) {
			t.Fatal(index, result)
		}
	}
	for path, expected := range map[string]string{source: "untouched input", projectOut: "saved project", waveOut: "exported wave", existing: "untouched input", reserved + "-wal": "untouched input"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != expected {
			t.Fatal(path, string(got), err)
		}
	}
	for _, path := range []string{reserved, filepath.Join(read, "denied.aup4"), filepath.Join(outside, "denied.wav")} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(path, err)
		}
	}
	entries, err := os.ReadDir(output)
	if err != nil || len(entries) != 5 {
		t.Fatal(entries, err)
	}
}

func TestProjectBatchRejectsDependenciesBeforePublishing(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.aup3")
	files(t, source)
	intermediate := filepath.Join(dir, "intermediate.aup4")
	wav := filepath.Join(dir, "export.wav")
	output := filepath.Join(dir, "output.aup4")
	parentAlias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, parentAlias); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(parentAlias, filepath.Base(intermediate))

	engine := NewEngine(testWorker(t))
	for _, workers := range []int{1, 2} {
		result, err := engine.Run(t.Context(), Batch{Workers: workers, Jobs: []Job{
			{Input: alias, OutputProject: output},
			{Input: source, OutputProject: intermediate, OutputWAV: wav},
		}})
		if err == nil || !strings.Contains(err.Error(), "job 2 output") ||
			!strings.Contains(err.Error(), "job 1 input") ||
			!strings.Contains(err.Error(), "sequential requests") || len(result.Jobs) != 0 {
			t.Fatalf("workers %d: got %+v, %v", workers, result, err)
		}
		for _, path := range []string{intermediate, wav, output} {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("workers %d: a rejected batch published %q (lstat error %v)", workers, path, err)
			}
		}
	}
}

func TestWorkerDiagnosticsStayInOptInLocalLogs(t *testing.T) {
	input := filepath.Join(t.TempDir(), "invalid-example.aup4")
	files(t, input)
	debugDir := t.TempDir()
	worker := testWorker(t)
	for _, dir := range []string{"", debugDir} {
		result, err := NewEngineWithDebug(worker, dir).Run(t.Context(), Batch{Jobs: []Job{{Input: input}}})
		if err != nil || len(result.Jobs) != 1 || result.Jobs[0].Error != "Audacity project worker failed" {
			t.Fatal(result, err)
		}
	}
	logs, err := filepath.Glob(filepath.Join(debugDir, "audacity-project-worker-*.log"))
	if err != nil || len(logs) != 1 {
		t.Fatal(logs, err)
	}
	data, err := os.ReadFile(logs[0])
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if !strings.Contains(content, "synthetic native progress") ||
		!strings.Contains(content, filepath.Join("inspection-input", filepath.Base(input))) ||
		strings.Contains(content, input) || !strings.Contains(content, "[truncated]") ||
		strings.Contains(content, "after diagnostic limit") || len(data) > workerLogLimit+256 {
		t.Fatal("unexpected local log contents or size")
	}
	info, err := os.Stat(logs[0])
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
}

func TestWorkerStartupErrorOmitsExecutablePath(t *testing.T) {
	worker := filepath.Join(t.TempDir(), "example-unavailable")
	_, err := NewEngine(worker).Run(t.Context(), Batch{Jobs: []Job{{Input: "example.aup4"}}})
	if err == nil || !errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), worker) {
		t.Fatal(err)
	}
}

func TestProjectV1InspectionFieldsAndProgressWithLocalDebug(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first.aup4"), filepath.Join(dir, "progress-details.aup4")
	output := filepath.Join(dir, "output.wav")
	files(t, first, second)
	var updates []progress.Update
	ctx := progress.WithReporter(t.Context(), func(update progress.Update) {
		updates = append(updates, update)
	})
	result, err := NewEngineWithDebug(testWorker(t), dir).Run(ctx, Batch{Workers: 1, Jobs: []Job{
		{Input: first},
		{Input: second, OutputWAV: output, IncludeClipIntervals: true},
	}})
	if err != nil || result.Status != jobs.Succeeded {
		t.Fatal(result, err)
	}
	job := result.Jobs[1]
	if job.Published.WAV != output || job.Eligibility == nil || !job.Eligibility.ExportWAV.Supported || len(job.Tracks) != 1 ||
		job.Tracks[0].ClipIntervals == nil || !slices.Equal(*job.Tracks[0].ClipIntervals, []ClipInterval{{StartSeconds: 0.5, EndSeconds: 1}}) {
		t.Fatalf("%+v", job)
	}
	if !slices.Contains(updates, progress.Update{Job: 1, Phase: progress.ExportingWAV, Percent: 50}) ||
		!slices.Contains(updates, progress.Update{Job: 1, Phase: progress.Publishing}) {
		t.Fatalf("missing second job progress: %+v", updates)
	}
}

func TestValidateJobEditBoundaries(t *testing.T) {
	track := 0
	edit := func(name *string, gain, pan, split *float64) Edit {
		return Edit{Track: &track, Name: name, GainDB: gain, Pan: pan, SplitAtSeconds: split}
	}
	minGain, maxGain := -60.0, 36.0
	left, right := -1.0, 1.0
	zero := 0.0
	belowMinGain := math.Nextafter(minGain, math.Inf(-1))
	aboveMaxGain := math.Nextafter(maxGain, math.Inf(1))
	beyondLeft := math.Nextafter(left, math.Inf(-1))
	beyondRight := math.Nextafter(right, math.Inf(1))
	nan, infinity := math.NaN(), math.Inf(1)
	negativeTime := -0.001
	// Use multibyte text to distinguish the UTF-8 byte limit from a rune limit.
	maxName := strings.Repeat("é", 512)
	longName := maxName + "a"
	blankName, nulName := " \t", "a\x00b"

	for _, tc := range []struct {
		name      string
		edit      Edit
		count     int
		wantError string
	}{
		{"inclusive lower limits", edit(&maxName, &minGain, &left, &zero), 128, ""},
		{"inclusive upper gain and pan limits", edit(nil, &maxGain, &right, nil), 1, ""},
		{"one extra edit", edit(&maxName, nil, nil, nil), 129, "up to 128 edits"},
		{"name one byte too long", edit(&longName, nil, nil, nil), 1, "at most 1024 bytes"},
		{"blank name", edit(&blankName, nil, nil, nil), 1, "nonblank"},
		{"name containing NUL", edit(&nulName, nil, nil, nil), 1, "nonblank"},
		{"gain just below minimum", edit(nil, &belowMinGain, nil, nil), 1, "invalid gain, pan or split"},
		{"gain just above maximum", edit(nil, &aboveMaxGain, nil, nil), 1, "invalid gain, pan or split"},
		{"pan just beyond left", edit(nil, nil, &beyondLeft, nil), 1, "invalid gain, pan or split"},
		{"pan just beyond right", edit(nil, nil, &beyondRight, nil), 1, "invalid gain, pan or split"},
		{"NaN gain", edit(nil, &nan, nil, nil), 1, "invalid gain, pan or split"},
		{"infinite split", edit(nil, nil, nil, &infinity), 1, "invalid gain, pan or split"},
		{"negative split", edit(nil, nil, nil, &negativeTime), 1, "invalid gain, pan or split"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := Job{Input: "source.aup3", OutputProject: "result.aup4", Edits: slices.Repeat([]Edit{tc.edit}, tc.count)}
			err := validateJob(job)
			if tc.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("validateJob error = %v, want %q", err, tc.wantError)
			}
		})
	}
}
