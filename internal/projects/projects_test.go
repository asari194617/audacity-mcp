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
