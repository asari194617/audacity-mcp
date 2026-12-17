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
		fmt.Fprintln(os.Stderr, strings.Repeat("x", maxWorkerLogBytes*4))
		os.Exit(1)
	}
	if strings.HasPrefix(base, "race") {
		if err := os.WriteFile(filepath.Join(filepath.Dir(request.Input), "raced.wav"), []byte("other writer"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	response := `{"sample_rate":48000,"tracks":[]}`
	if base == "bounded.aup4" {
		response += strings.Repeat(" ", (128<<10)+1-len(response))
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
