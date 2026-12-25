package projects

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

func labelPtr[T any](v T) *T { return &v }

func TestLabelTextImport(t *testing.T) {
	input := "\ufeff0.12345678901234567\t0.12345678901234567\télève・音声\r\n0.25\tpoint\r\n0.5\t1\t\r\n\\\t100\t200\r\n1,25\t1,5\r\n"
	records, err := readLabelRecords(t.Context(), strings.NewReader(input))
	if err != nil || len(records) != 4 {
		t.Fatal(records, err)
	}
	if records[0].StartSeconds != 0.12345678901234567 || records[0].EndSeconds != records[0].StartSeconds || records[0].Text != "élève・音声" {
		t.Fatalf("unexpected point: %+v", records[0])
	}
	if records[1].StartSeconds != records[1].EndSeconds || records[1].Text != "point" || records[2].Text != "" || *records[2].LowHz != 100 || *records[2].HighHz != 200 {
		t.Fatal(records)
	}
	if records[3].StartSeconds != 1.25 || records[3].EndSeconds != 1.5 || records[3].Text != "" {
		t.Fatal(records[3])
	}
	for _, invalid := range []string{
		"1\t0\treversed", "-1\t0\tnegative", "NaN\t1\tbad", "0\tInf\tbad", "0\t1\tbad\x00", "0\t1\tbad\ttab", "\\\t1\t2", "0\t1\tx\n\\\t2\t1", "0\tbroken\ttext", "\xff", strings.Repeat("0\t1\tx\n", MaxLabelImportRecords+1), strings.Repeat("x", MaxLabelImportBytes+1),
	} {
		if _, err := readLabelRecords(t.Context(), strings.NewReader(invalid)); err == nil {
			t.Fatalf("accepted malformed label input of %d bytes", len(invalid))
		}
	}
}

func TestLabelJobsValidateOperationsAndBounds(t *testing.T) {
	job := Job{Input: "source.aup4", OutputProject: "new.aup4", LabelEdits: []LabelEdit{
		{Operation: "create_track", Name: labelPtr("Markers")},
		{Operation: "add_label", Track: labelPtr(0), StartSeconds: labelPtr(0.0), EndSeconds: labelPtr(0.0), Text: labelPtr("")},
		{Operation: "delete_label", Track: labelPtr(0), LabelIndex: labelPtr(0)},
	}}
	if err := validateJob(job); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []LabelEdit{
		{Operation: "create_track", Name: labelPtr(" ")},
		{Operation: "delete_track", Track: labelPtr(-1)},
		{Operation: "import_labels", Track: labelPtr(0), Input: "not.txt", Text: labelPtr("unexpected")},
		{Operation: "update_label", Track: labelPtr(0), StartSeconds: labelPtr(0.0), EndSeconds: labelPtr(1.0), Text: labelPtr("missing index")},
		{Operation: "add_label", Track: labelPtr(0), StartSeconds: labelPtr(1.0), EndSeconds: labelPtr(0.0), Text: labelPtr("reversed")},
		{Operation: "add_label", Track: labelPtr(0), StartSeconds: labelPtr(0.0), EndSeconds: labelPtr(math.Inf(1)), Text: labelPtr("infinite")},
	} {
		job.LabelEdits = []LabelEdit{invalid}
		if err := validateJob(job); err == nil {
			t.Fatalf("accepted %+v", invalid)
		}
	}
	for _, output := range []string{"", "markers.csv"} {
		job.LabelEdits = nil
		job.OutputLabels = output
		job.ExportLabelTrack = labelPtr(0)
		if err := validateJob(job); err == nil {
			t.Fatalf("accepted invalid export %+v", job)
		}
	}
}

func TestLabelWorkerProcess(t *testing.T) {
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
	var request workerRequest
	if err := json.Unmarshal(data, &request); err != nil {
		t.Fatal(err)
	}
	if request.ExportLabelTrack != nil || len(request.LabelEdits) != 0 {
		if len(request.LabelEdits) != 1 || request.LabelEdits[0].Input != "" || len(request.LabelEdits[0].Records) != 1 || request.LabelEdits[0].Records[0].Text != "音声" {
			t.Fatalf("label imports must be parsed before reaching worker: %+v", request.LabelEdits)
		}
		if request.ExportLabelTrack == nil || *request.ExportLabelTrack != 0 {
			t.Fatal("expected selected label track zero")
		}
		if request.LabelDryRun {
			if request.StagedLabels != "" || request.SaveProject {
				t.Fatal("dry run requested output")
			}
		} else if err := os.WriteFile(request.StagedLabels, []byte("0\t1\t音声\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(args[1], []byte(`{"sample_rate":44100,"tracks":[],"label_count":1,"supports_labels":true,"label_tracks":[{"index":0,"label_count":1,"name":"Markers","labels":[{"index":0,"start_seconds":0,"end_seconds":1,"text":"音声"}]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}

func labelTestWorker(t *testing.T) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	worker := filepath.Join(t.TempDir(), "label-worker")
	script := "#!/bin/sh\nexec '" + strings.ReplaceAll(executable, "'", "'\"'\"'") + "' -test.run='^TestLabelWorkerProcess$' -- \"$@\"\n"
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return worker
}

func TestLabelScopeDryRunAndPublication(t *testing.T) {
	readRoot, writeRoot, outside := t.TempDir(), t.TempDir(), t.TempDir()
	input, markerFile, denied := filepath.Join(readRoot, "source.aup4"), filepath.Join(readRoot, "source.txt"), filepath.Join(outside, "denied.txt")
	output := filepath.Join(writeRoot, "exported.txt")
	files(t, input, denied)
	if err := os.WriteFile(markerFile, []byte("0\t1\t音声\n"), 0600); err != nil {
		t.Fatal(err)
	}
	policy, err := filescope.New([]string{readRoot}, []string{writeRoot})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	engine := NewEngineWithScope(labelTestWorker(t), policy)
	job := Job{Input: input, OutputLabels: output, IncludeLabels: true, LabelEdits: []LabelEdit{{Operation: "import_labels", Track: labelPtr(0), Input: markerFile}}}
	batch := Batch{DryRun: true, Jobs: []Job{job}}
	result, err := engine.Run(t.Context(), batch)
	if err != nil || result.Failed() || result.Jobs[0].Published.Labels != "" {
		t.Fatal(result, err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("dry-run created a label file", err)
	}
	batch.DryRun = false
	result, err = engine.Run(t.Context(), batch)
	if err != nil || result.Failed() || result.Jobs[0].Published.Labels != output || result.Jobs[0].LabelTracks == nil {
		t.Fatal(result, err)
	}
	if data, err := os.ReadFile(output); err != nil || string(data) != "0\t1\t音声\n" {
		t.Fatal(string(data), err)
	}
	result, err = engine.Run(t.Context(), batch)
	if err != nil || result.Jobs[0].ErrorCode != jobs.OutputExists {
		t.Fatal(result, err)
	}
	batch.Jobs[0].OutputLabels = filepath.Join(writeRoot, "denied-new.txt")
	batch.Jobs[0].LabelEdits[0].Input = denied
	result, err = engine.Run(t.Context(), batch)
	if err != nil || result.Jobs[0].ErrorCode != jobs.InputUnreadable {
		t.Fatal(result, err)
	}
	if _, err := os.Stat(batch.Jobs[0].OutputLabels); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	batch.Jobs[0].LabelEdits[0].Input = markerFile
	batch.Jobs[0].OutputLabels = filepath.Join(outside, "outside.txt")
	result, err = engine.Run(t.Context(), batch)
	if err != nil || result.Jobs[0].ErrorCode != jobs.PublicationFailed {
		t.Fatal(result, err)
	}
	if _, err := os.Stat(batch.Jobs[0].OutputLabels); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestLabelEditsRequireWorkerAcknowledgement(t *testing.T) {
	input, output := filepath.Join(t.TempDir(), "source.aup4"), filepath.Join(t.TempDir(), "new.aup4")
	files(t, input)
	result, err := NewEngine(testWorker(t)).Run(t.Context(), Batch{Jobs: []Job{{Input: input, OutputProject: output, LabelEdits: []LabelEdit{{Operation: "create_track", Name: labelPtr("Markers")}}}}})
	if err != nil || result.Jobs[0].ErrorCode != jobs.WorkerUnavailable {
		t.Fatal(result, err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestLabelPaginationRequiresWorkerAcknowledgement(t *testing.T) {
	input := filepath.Join(t.TempDir(), "source.aup4")
	files(t, input)
	engine := NewEngine(labelTestWorker(t))
	batch := Batch{Jobs: []Job{{Input: input, IncludeLabels: true}}}
	result, err := engine.Run(t.Context(), batch)
	if err != nil || result.Failed() || result.Jobs[0].LabelTracks == nil {
		t.Fatal(result, err)
	}
	batch.Jobs[0].LabelTrack = labelPtr(0)
	result, err = engine.Run(t.Context(), batch)
	if err != nil || result.Jobs[0].ErrorCode != jobs.WorkerUnavailable || result.Jobs[0].LabelTracks != nil {
		t.Fatal(result, err)
	}
}

func TestLabelPaginationValidation(t *testing.T) {
	for _, test := range []struct {
		options       LabelInspection
		includeLabels bool
		valid         bool
	}{
		{LabelInspection{LabelTrack: labelPtr(0)}, false, false},
		{LabelInspection{LabelTrack: labelPtr(-1)}, true, false},
		{LabelInspection{LabelOffset: labelPtr(0)}, true, false},
		{LabelInspection{LabelLimit: labelPtr(1)}, true, false},
		{LabelInspection{LabelTrack: labelPtr(0), LabelOffset: labelPtr(-1)}, true, false},
		{LabelInspection{LabelTrack: labelPtr(0), LabelLimit: labelPtr(0)}, true, false},
		{LabelInspection{LabelTrack: labelPtr(0), LabelLimit: labelPtr(MaxLabelInspectionRecords + 1)}, true, false},
		{LabelInspection{LabelTrack: labelPtr(0), LabelOffset: labelPtr(math.MaxInt32), LabelLimit: labelPtr(MaxLabelInspectionRecords)}, true, true},
	} {
		job := Job{Input: "source.aup4", IncludeLabels: test.includeLabels, LabelInspection: test.options}
		if err := validateJob(job); (err == nil) != test.valid {
			t.Errorf("validateJob(%+v) = %v, want valid = %v", job, err, test.valid)
		}
	}
}

func TestLabelPublicationAcceptsEmptyFile(t *testing.T) {
	dir := t.TempDir()
	staged, target := filepath.Join(dir, "staged.txt"), filepath.Join(dir, "exported.txt")
	if err := os.WriteFile(staged, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := publishLabelOutput(t.Context(), staged, target, nil); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(target); err != nil || info.Size() != 0 {
		t.Fatal(info, err)
	}
}

func TestLabelWorkerErrorsRequireMatchingOperation(t *testing.T) {
	req := workerRequest{LabelEdits: []workerLabelEdit{{LabelEdit: LabelEdit{Track: labelPtr(0), LabelIndex: labelPtr(9), Operation: "delete_label"}}}}
	for _, data := range []string{`{"error":{"reason":"label_not_found","label_edit_index":1}}`, `{"error":{"reason":"label_not_found"}}`, `{"error":{"reason":"private diagnostic","label_edit_index":0}}`} {
		if index, err := decodeLabelError([]byte(data), req); index != nil || err != nil {
			t.Fatal(data, index, err)
		}
	}
	if index, err := decodeLabelError([]byte(`{"error":{"reason":"label_not_found","label_edit_index":0}}`), req); index == nil || *index != 0 || jobs.NewOutcome(err).ErrorCode != jobs.LabelNotFound {
		t.Fatal(index, err)
	}
}
