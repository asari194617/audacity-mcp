package projects

import (
	"encoding/json"
	"testing"

	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/timeline"
)

func TestProjectRangeEditRequest(t *testing.T) {
	var job Job
	if err := json.Unmarshal([]byte(`{"input":"in.aup3","output_project":"out.aup4","edits":[{"track":0,"range_edit":{"type":"copy_from_range","start_seconds":0.2,"end_seconds":0.7,"at_seconds":1.0,"additional_tracks":[2],"source_track":1}}]}`), &job); err != nil {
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
	index, failure := decodeWorkerEditError([]byte(`{"error":{"reason":"invalid_range_edit","edit_index":0}}`), request.Edits)
	if index == nil || *index != 0 || jobs.NewOutcome(failure).ErrorCode != jobs.InvalidRangeEdit {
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
