package projects

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

func TestTrackEditValidation(t *testing.T) {
	for _, test := range []struct {
		edit  string
		valid bool
	}{
		{`{"create_channels":1,"name":"Mono","solo":false}`, true},
		{`{"create_channels":2}`, true},
		{`{"create_channels":0}`, false},
		{`{"create_channels":3}`, false},
		{`{"track":0,"create_channels":1}`, false},
		{`{"create_channels":1,"split_at_seconds":0.5}`, false},
		{`{"create_channels":1,"delete":true}`, false},
		{`{"track":0,"delete":true}`, true},
		{`{"track":0,"duplicate":true}`, true},
		{`{"track":0,"move_to":0}`, true},
		{`{"track":0,"move_to":-1}`, false},
		{`{"track":0,"move_to":2147483648}`, false},
		{`{"track":0,"delete":false}`, false},
		{`{"track":0,"delete":true,"name":"Conflict"}`, false},
		{`{"track":0,"duplicate":true,"move_to":3}`, false},
		{`{"track":0,"solo":false,"mute":true}`, true},
		{`{"solo":true}`, false},
	} {
		t.Run(test.edit, func(t *testing.T) {
			var edit Edit
			if err := json.Unmarshal([]byte(test.edit), &edit); err != nil {
				t.Fatal(err)
			}
			job := Job{Input: "source.aup3", OutputProject: "result.aup4", Edits: []Edit{edit}}
			if err := validateJob(job); (err == nil) != test.valid {
				t.Fatalf("valid = %v, want %v, error = %v", err == nil, test.valid, err)
			}
			if test.valid && !requiresTrackEdits(makeWorkerRequest(job, "source.aup3", "staged.aup4", "").Edits) {
				t.Fatal("extended edit missing from worker request")
			}
		})
	}
}

func TestTrackEditWorkerAcknowledgement(t *testing.T) {
	dir := t.TempDir()
	input, output := filepath.Join(dir, "source.aup3"), filepath.Join(dir, "result.aup4")
	files(t, input)
	// A legacy worker can report a valid-looking response even when it ignores
	// newly added edit fields. A real render must never publish that result.
	engine := NewEngine(testWorker(t))
	solo := true
	index := 0
	job := Job{Input: input, OutputProject: output, Edits: []Edit{{Track: &index, Solo: &solo}}}
	result, err := engine.Run(t.Context(), Batch{Jobs: []Job{job}})
	if err != nil || result.Jobs[0].ErrorCode != jobs.WorkerUnavailable || result.Jobs[0].Published != (jobs.Artifacts{}) {
		t.Fatal(result, err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("unsupported edit published", err)
	}
	result, err = engine.Run(t.Context(), Batch{Jobs: []Job{job}, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range result.Jobs[0].Checks {
		if check.Name == "edits" {
			if check.Status != "skipped" || check.Reason != "worker_unsupported" {
				t.Fatal(check)
			}
			return
		}
	}
	t.Fatal("missing edit check", result)
}

func TestTrackEditFailureAndSoloInspection(t *testing.T) {
	dst := 12
	edits := []workerEdit{{Track: 0, MoveTo: &dst}}
	index, err := decodeWorkerEditError([]byte(`{"error":{"reason":"invalid_track_position","edit_index":0}}`), edits)
	if index == nil || *index != 0 || jobs.NewOutcome(err).ErrorCode != jobs.InvalidTrackPosition {
		t.Fatal(index, err)
	}
	decoded, err := decodeWorkerResponse([]byte(`{"sample_rate":44100,"tracks":[{"solo":false},{"solo":true},{}]}`))
	if err != nil {
		t.Fatal(err)
	}
	tracks := decoded.jobResult().Tracks
	if tracks[0].Solo == nil || *tracks[0].Solo || tracks[1].Solo == nil || !*tracks[1].Solo || tracks[2].Solo != nil {
		t.Fatal(tracks)
	}
}

func TestOptionalWorkerFeatures(t *testing.T) {
	worker := filepath.Join(t.TempDir(), "worker")
	script := "#!/bin/sh\ncase \"$1\" in --protocol-version) echo 1;; --features) echo 'unknown /private/path track_edits create_import track_edits';; esac\n"
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	probe := NewEngine(worker).ProbeWorker(t.Context())
	if probe.Reason != "" || !slices.Equal(probe.Features, []string{"track_edits", "create_import"}) {
		t.Fatal(probe)
	}
}
