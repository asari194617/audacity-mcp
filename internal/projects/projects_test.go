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
	"time"

	"github.com/asari194617/audacity-mcp/internal/filescope"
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
		Input         string `json:"input"`
		StagedProject string `json:"staged_project"`
		StagedWAV     string `json:"staged_wave"`
		Save          bool   `json:"save_project"`
	}
	if err := json.Unmarshal(data, &request); err != nil {
		t.Fatal(err)
	}
	base := filepath.Base(request.Input)
	if base == "source.aup3" || base == "source.aup4" {
		if filepath.Dir(request.Input) != filepath.Dir(args[0]) || filepath.Dir(request.StagedProject) != filepath.Dir(args[0]) ||
			(request.StagedWAV != "" && filepath.Dir(request.StagedWAV) != filepath.Dir(args[0])) {
			t.Fatal("expected private worker paths", request)
		}
		data, err := os.ReadFile(request.Input)
		if err != nil || string(data) != "untouched input" {
			t.Fatal("expected a copy of the fixture", err, string(data))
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
		fmt.Fprintln(os.Stderr, "Audacity rejected the fixture")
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
	if strings.HasPrefix(base, "race") {
		if err := os.WriteFile(filepath.Join(filepath.Dir(request.Input), "raced.wav"), []byte("other writer"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(args[1], []byte("{\"sample_rate\":48000,\"tracks\":[]}"), 0600); err != nil {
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
	if err != nil || !result.Failed() || !strings.Contains(result.Jobs[0].Error, "already exists") ||
		!strings.Contains(result.Jobs[1].Error, "rejected the fixture") || result.Jobs[2].Error != "" {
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
	result, err := NewEngine(testWorker(t)).Run(t.Context(), Batch{Jobs: []Job{{Input: input, OutputProject: project, OutputWAV: wav}}})
	if err != nil || !result.Failed() || result.Jobs[0].SavedProject != project || result.Jobs[0].ExportedWAV != "" {
		t.Fatal(result, err)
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
		{Jobs: []Job{{Input: "test.aup4"}}},
	} {
		if _, err := e.Run(t.Context(), b); err == nil {
			t.Fatal("accepted invalid batch", b)
		}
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
