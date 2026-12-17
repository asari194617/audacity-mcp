package batchpaths

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCheckMatchesPathsThroughExistingAliases(t *testing.T) {
	parent := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(parent, alias); err != nil {
		t.Fatal(err)
	}

	// Two missing components still have the same existing ancestor.
	future := filepath.Join(parent, "future", "result.wav")
	input := filepath.Join(alias, "future") + "/./result.wav"
	err := Check([]Job{{Input: input}, {Outputs: []string{future}}}, false)
	if err == nil || !strings.Contains(err.Error(), "job 2 output") || !strings.Contains(err.Error(), "job 1 input") {
		t.Fatal(err)
	}

	existing := filepath.Join(parent, "source.wav")
	if err := os.WriteFile(existing, nil, 0600); err != nil {
		t.Fatal(err)
	}
	hardLink := filepath.Join(parent, "hard-link.wav")
	if err := os.Link(existing, hardLink); err != nil {
		t.Fatal(err)
	}
	err = Check([]Job{{Input: existing}, {Outputs: []string{hardLink}}}, false)
	if err == nil || !strings.Contains(err.Error(), "job 2 output") || !strings.Contains(err.Error(), "job 1 input") {
		t.Fatal(err)
	}
}

func TestCheckUsesVolumeCaseSensitivityForFuturePaths(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("volume case sensitivity is detected on macOS")
	}
	dir := t.TempDir()
	probe := filepath.Join(dir, "case-probe")
	if err := os.WriteFile(probe, nil, 0600); err != nil {
		t.Fatal(err)
	}
	_, err := os.Stat(filepath.Join(dir, "CASE-PROBE"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	caseInsensitive := err == nil

	lower, upper := filepath.Join(dir, "future.wav"), filepath.Join(dir, "FUTURE.wav")
	for _, jobs := range [][]Job{
		{{Input: lower}, {Outputs: []string{upper}}},
		{{Outputs: []string{lower}}, {Outputs: []string{upper}}},
	} {
		if err := Check(jobs, false); (err != nil) != caseInsensitive {
			t.Fatalf("case insensitive = %t, jobs %+v: %v", caseInsensitive, jobs, err)
		}
	}
}

func TestCheckPreservesInPlacePolicies(t *testing.T) {
	name := filepath.Join(t.TempDir(), "source.aup4")
	if err := os.WriteFile(name, nil, 0600); err != nil {
		t.Fatal(err)
	}
	jobs := []Job{{Input: name, Outputs: []string{name}}}
	if err := Check(jobs, false); err != nil {
		t.Fatal(err)
	}
	if err := Check(jobs, true); err == nil || !strings.Contains(err.Error(), "also its input project") {
		t.Fatal(err)
	}
}
