package batchpaths

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/filescope"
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
		policy, err := filescope.New([]string{dir}, []string{dir})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(policy.Close)
		if err := CheckScoped(jobs, false, policy); (err != nil) != caseInsensitive {
			t.Fatalf("scoped case insensitive = %t, jobs %+v: %v", caseInsensitive, jobs, err)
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

func TestCheckScopedDetectsAllowedAliasesWithoutLookingOutsideRoots(t *testing.T) {
	root := t.TempDir()
	read, outside := filepath.Join(root, "read"), filepath.Join(root, "outside")
	for _, dir := range []string{read, outside} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range map[string]string{
		"allowed":      "read",
		"dangling.wav": "read/target.wav",
		"absolute.wav": filepath.Join(read, "target.wav"),
	} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	policy, err := filescope.New([]string{root}, []string{read})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	output := filepath.Join(read, "target.wav")
	for _, input := range []string{filepath.Join(root, "allowed", "target.wav"), filepath.Join(root, "dangling.wav")} {
		err := CheckScoped([]Job{{Input: input}, {Outputs: []string{output}}}, false, policy)
		if err == nil || !strings.Contains(err.Error(), "job 2 output overlaps job 1 input") || strings.Contains(err.Error(), root) {
			t.Fatal(err)
		}
	}
	absolute := filepath.Join(root, "absolute.wav")
	if err := CheckScoped([]Job{{Input: absolute}, {Outputs: []string{output}}}, false, policy); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "target.wav")
	routedPolicy, err := filescope.New([]string{read}, []string{outside})
	if err != nil {
		t.Fatal(err)
	}
	defer routedPolicy.Close()
	if err := CheckScoped([]Job{{Input: outsideFile}, {Outputs: []string{outsideFile}}}, false, routedPolicy); err != nil {
		t.Fatal(err)
	}
}

func TestCheckScopedIgnoresSymlinksEscapingOneConfiguredRoot(t *testing.T) {
	dir := t.TempDir()
	read, output := filepath.Join(dir, "read"), filepath.Join(dir, "out")
	for _, path := range []string{read, output} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../out", filepath.Join(read, "link")); err != nil {
		t.Fatal(err)
	}
	policy, err := filescope.New([]string{read}, []string{output})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	jobs := []Job{{Input: filepath.Join(read, "link", "next.wav")}, {Outputs: []string{filepath.Join(output, "next.wav")}}}
	if err := CheckScoped(jobs, false, policy); err != nil {
		t.Fatal(err)
	}
}
