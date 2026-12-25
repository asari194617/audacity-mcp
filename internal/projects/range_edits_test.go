package projects

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/timeline"
)

func TestProjectRangeEditRequest(t *testing.T) {
	var job Job
	if err := json.Unmarshal([]byte(`{"input":"in.aup3","output_project":"out.aup4","edits":[{"track":0,"range_edit":{"type":"copy_from_range","start_seconds":0.2,"end_seconds":0.7,"at_seconds":1.0,"additional_tracks":[2],"source_track":1,"sync_label_tracks":[0,2]}}]}`), &job); err != nil {
		t.Fatal(err)
	}
	if err := validateJob(job); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(makeWorkerRequest(job, "source", "output", ""))
	if err != nil {
		t.Fatal(err)
	}
	var request workerRequest
	if err := json.Unmarshal(raw, &request); err != nil {
		t.Fatal(err)
	}
	operation := request.Edits[0].RangeEdit
	if operation == nil || operation.Type != timeline.CopyFromRange || *operation.SourceTrack != 1 || len(operation.AdditionalTracks) != 1 || operation.AdditionalTracks[0] != 2 {
		t.Fatalf("range edit lost from worker request: %s", raw)
	}
	if len(operation.SyncLabelTracks) != 2 || *operation.SyncLabelTracks[0] != 0 || *operation.SyncLabelTracks[1] != 2 {
		t.Fatalf("label targets lost from worker request: %s", raw)
	}
	if !request.requiresRangeEditLabelSync() || !(workerRequest{PreflightEdits: request.Edits}).requiresRangeEditLabelSync() {
		t.Fatal("worker support must be acknowledged for execution and preflight")
	}
	index, failure := decodeWorkerEditError([]byte(`{"error":{"reason":"invalid_range_edit","edit_index":0}}`), request.Edits)
	if index == nil || *index != 0 || jobs.NewOutcome(failure).ErrorCode != jobs.InvalidRangeEdit {
		t.Fatal(index, failure)
	}
	index, failure = decodeWorkerEditError([]byte(`{"error":{"reason":"label_track_not_found","edit_index":0}}`), request.Edits)
	if index == nil || *index != 0 || jobs.NewOutcome(failure).ErrorCode != jobs.LabelTrackNotFound {
		t.Fatal(index, failure)
	}

	solo := true
	job.Edits[0].Solo = &solo
	if err := validateJob(job); err == nil {
		t.Fatal("accepted range and track property in a single edit")
	}
	job.Edits[0].Solo = nil
	job.Edits[0].RangeEdit.AdditionalTracks = []int{0}
	if err := validateJob(job); err == nil {
		t.Fatal("accepted repeated target")
	}
}

func TestRangeEditLabelTrackValidation(t *testing.T) {
	for _, test := range []struct {
		name, edit string
		valid      bool
	}{
		{"omitted", `{"type":"delete","start_seconds":0,"end_seconds":1}`, true},
		{"empty", `{"type":"split_delete","start_seconds":0,"end_seconds":1,"sync_label_tracks":[]}`, true},
		{"duplicate", `{"type":"delete","start_seconds":0,"end_seconds":1,"sync_label_tracks":[1,1]}`, false},
		{"negative", `{"type":"delete","start_seconds":0,"end_seconds":1,"sync_label_tracks":[-1]}`, false},
		{"null index", `{"type":"delete","start_seconds":0,"end_seconds":1,"sync_label_tracks":[null]}`, false},
		{"out of range", `{"type":"delete","start_seconds":0,"end_seconds":1,"sync_label_tracks":[2147483648]}`, false},
		{"silence", `{"type":"silence","start_seconds":0,"end_seconds":1,"sync_label_tracks":[0]}`, false},
		{"split delete", `{"type":"split_delete","start_seconds":0,"end_seconds":1,"sync_label_tracks":[0]}`, false},
		{"insert silence", `{"type":"insert_silence","at_seconds":0,"duration_seconds":1,"sync_label_tracks":[0]}`, true},
		{"cut and paste", `{"type":"cut_and_paste","start_seconds":0,"end_seconds":1,"at_seconds":2,"sync_label_tracks":[0]}`, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var edit RangeEdit
			if err := json.Unmarshal([]byte(test.edit), &edit); err != nil {
				t.Fatal(err)
			}
			track := 0
			if err := validateRangeEdit(&track, &edit); (err == nil) != test.valid {
				t.Fatalf("unexpected validity: %v", err)
			}
		})
	}
}

func TestRangeEditLabelSyncRequiresWorkerAcknowledgement(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "source.aup3")
	output := filepath.Join(dir, "output.aup4")
	worker := filepath.Join(dir, "worker")
	files(t, input)
	const script = `#!/bin/sh
if [ "$1" = --protocol-version ]; then
    echo 1
    exit 0
fi
if grep -q '"save_project":true' "$1"; then
    touch staged.aup4
fi
echo '{"sample_rate":8000,"tracks":[],"supports_preflight_edits":true,"supports_range_edits":true,"supports_labels":true}' > "$2"
`
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var job Job
	if err := json.Unmarshal([]byte(`{"edits":[{"track":0,"range_edit":{"type":"delete","start_seconds":0,"end_seconds":1,"sync_label_tracks":[0]}}]}`), &job); err != nil {
		t.Fatal(err)
	}
	job.Input, job.OutputProject = input, output
	for _, dryRun := range []bool{false, true} {
		result, err := NewEngine(worker).Run(t.Context(), Batch{DryRun: dryRun, Jobs: []Job{job}})
		if err != nil || len(result.Jobs) != 1 || result.Jobs[0].ErrorCode != jobs.WorkerUnavailable {
			t.Fatal(result, err)
		}
		if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unexpected publication without worker acknowledgement", err)
		}
	}
}
