package projects

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

func TestProjectCreationPlanAndImportFailures(t *testing.T) {
	dir := t.TempDir()
	rate := 48000
	output := filepath.Join(dir, "created.aup4")
	input := filepath.Join(dir, "source.wav")
	if err := os.WriteFile(input, []byte("audio"), 0600); err != nil {
		t.Fatal(err)
	}
	job := Job{CreateSampleRate: &rate, OutputProject: output, Imports: []Import{{Input: input, StartSeconds: .5}}}
	if err := validateJob(job); err != nil {
		t.Fatal(err)
	}
	req := makeWorkerRequest(job, "", "staged.aup4", "")
	if req.CreateSampleRate == nil || *req.CreateSampleRate != rate || req.Input != "" {
		t.Fatal(req)
	}
	// A legacy worker that ignores imports must not publish its staged result.
	engine := NewEngine(testWorker(t))
	result, err := engine.Run(t.Context(), Batch{Jobs: []Job{job}})
	if err != nil || result.Jobs[0].ErrorCode != jobs.WorkerUnavailable {
		t.Fatal(result, err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("old worker result published", err)
	}
	job.Imports = append(job.Imports, Import{Input: filepath.Join(dir, "missing.wav")})
	result, err = engine.Run(t.Context(), Batch{Jobs: []Job{job}})
	failed := result.Jobs[0]
	if err != nil || failed.ErrorCode != jobs.InputNotFound || failed.ImportIndex == nil || *failed.ImportIndex != 1 {
		t.Fatal(failed, err)
	}
	result, err = engine.Run(t.Context(), Batch{DryRun: true, Jobs: []Job{job}})
	failed = result.Jobs[0]
	if err != nil || failed.ErrorCode != jobs.InputNotFound || failed.ImportIndex == nil || *failed.ImportIndex != 1 {
		t.Fatal(failed, err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("failed import published", err)
	}
}

func TestImportsUsePrivateInputCopies(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.wav")
	source := filepath.Join(root, "source.wav")
	for _, path := range []string{outside, source} {
		if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	policy, err := filescope.New([]string{root}, []string{root})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	scratch := t.TempDir()
	staged, err := stageImport(t.Context(), policy, scratch, 0, Import{Input: source, StartSeconds: .25})
	if err != nil || filepath.Dir(staged.Input) != scratch || staged.Name != "source" || staged.StartSeconds != .25 {
		t.Fatal(staged, err)
	}
	if data, err := os.ReadFile(staged.Input); err != nil || string(data) != "original" {
		t.Fatal(string(data), err)
	}
	if _, err := stageImport(t.Context(), policy, scratch, 1, Import{Input: outside}); err == nil {
		t.Fatal("out of scope import accepted")
	}
	// An additional input must not consume another job's future output,
	// even via a scoped symlink to that same path.
	future := filepath.Join(root, "future.wav")
	alias := filepath.Join(root, "alias.wav")
	if err := os.Symlink("future.wav", alias); err != nil {
		t.Fatal(err)
	}
	if err := checkDestinations([]Job{{OutputWAV: future}, {Imports: []Import{{Input: alias}}}}, policy); err == nil {
		t.Fatal("import dependency not detected")
	}
}

func TestWorkerImportErrorDecoding(t *testing.T) {
	imports := []workerImport{{Input: "private.wav"}}
	data, err := json.Marshal(map[string]any{"error": map[string]any{"reason": importOverlap, "import_index": 0, "message": "untrusted"}})
	if err != nil {
		t.Fatal(err)
	}
	index, importErr := decodeWorkerImportError(data, imports)
	if index == nil || *index != 0 || jobs.NewOutcome(importErr).ErrorCode != importOverlap || importErr.Error() == "untrusted" {
		t.Fatal(index, importErr)
	}
	if _, err := decodeWorkerImportError(data, nil); err != nil {
		t.Fatal("accepted invalid import index", err)
	}
}
