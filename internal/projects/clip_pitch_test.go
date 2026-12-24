package projects

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

func clipPitchValue[T any](value T) *T { return &value }

func TestClipPitchValidation(t *testing.T) {
	for _, test := range []struct {
		name  string
		edit  ClipPitchEdit
		valid bool
	}{
		{"absolute pitch", ClipPitchEdit{Index: clipPitchValue(0), PitchSemitones: clipPitchValue(12.0)}, true},
		{"tempo and pitch", ClipPitchEdit{Index: clipPitchValue(1), PitchSemitones: clipPitchValue(-5.0), TempoRatio: clipPitchValue(0.5)}, true},
		{"coupled speed", ClipPitchEdit{Index: clipPitchValue(1), SpeedRatio: clipPitchValue(2.0)}, true},
		{"no operation", ClipPitchEdit{Index: clipPitchValue(0)}, false},
		{"no index", ClipPitchEdit{TempoRatio: clipPitchValue(1.5)}, false},
		{"negative index", ClipPitchEdit{Index: clipPitchValue(-1), PitchSemitones: clipPitchValue(0.0)}, false},
		{"incompatible ratios", ClipPitchEdit{Index: clipPitchValue(0), SpeedRatio: clipPitchValue(1.5), TempoRatio: clipPitchValue(1.0)}, false},
		{"incompatible pitch", ClipPitchEdit{Index: clipPitchValue(0), SpeedRatio: clipPitchValue(1.5), PitchSemitones: clipPitchValue(1.0)}, false},
		{"pitch out of range", ClipPitchEdit{Index: clipPitchValue(0), PitchSemitones: clipPitchValue(12.01)}, false},
		{"zero tempo", ClipPitchEdit{Index: clipPitchValue(0), TempoRatio: clipPitchValue(0.0)}, false},
		{"non-finite speed", ClipPitchEdit{Index: clipPitchValue(0), SpeedRatio: clipPitchValue(math.NaN())}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			job := Job{Input: "source.aup3", OutputProject: "new.aup4", Edits: []Edit{{Track: clipPitchValue(0), ClipPitch: &test.edit}}}
			if err := validateJob(job); (err == nil) != test.valid {
				t.Fatalf("validation = %v, expected valid=%v", err, test.valid)
			}
			if test.valid {
				encoded, err := json.Marshal(makeWorkerRequest(job, "source.aup3", "new.aup4", ""))
				if err != nil {
					t.Fatal(err)
				}
				var decoded workerRequest
				if err := json.Unmarshal(encoded, &decoded); err != nil {
					t.Fatal(err)
				}
				if decoded.Edits[0].ClipPitch == nil {
					t.Fatal("worker request omitted clip pitch edit")
				}
			}
		})
	}
}

func TestClipPitchCannotCombineIncompatibleEdits(t *testing.T) {
	pitch := &ClipPitchEdit{Index: clipPitchValue(0), PitchSemitones: clipPitchValue(5.0)}
	for _, edit := range []Edit{
		{Track: clipPitchValue(0), ClipPitch: pitch, ClipEdit: &ClipEdit{Operation: "delete", Index: clipPitchValue(0)}},
		{Track: clipPitchValue(0), ClipPitch: pitch, SplitAtSeconds: clipPitchValue(0.1)},
		{Track: clipPitchValue(0), ClipPitch: pitch, RealtimeEffect: &RealtimeEffectEdit{Action: "chain_enable", Enabled: clipPitchValue(true)}},
		{Track: clipPitchValue(0), ClipPitch: pitch, Delete: true},
		{ClipPitch: pitch, CreateChannels: clipPitchValue(2)},
	} {
		if err := validateJob(Job{Input: "source.aup3", OutputProject: "new.aup4", Edits: []Edit{edit}}); err == nil {
			t.Fatalf("accepted incompatible clip pitch operation: %+v", edit)
		}
	}
}

func TestClipPitchRequiresWorkerAcknowledgement(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "legacy-worker.aup3")
	output := filepath.Join(dir, "pitched.aup4")
	files(t, input)
	engine := NewEngine(testWorker(t)) // Existing v1 response lacks the pitch extension.
	job := Job{Input: input, OutputProject: output, Edits: []Edit{{Track: clipPitchValue(0), ClipPitch: &ClipPitchEdit{Index: clipPitchValue(0), PitchSemitones: clipPitchValue(12.0)}}}}
	for _, dryRun := range []bool{false, true} {
		result, err := engine.Run(t.Context(), Batch{DryRun: dryRun, Jobs: []Job{job}})
		if err != nil || result.Jobs[0].ErrorCode != jobs.WorkerUnavailable || result.Jobs[0].SavedProject != "" {
			t.Fatalf("unacknowledged pitch edit: %+v, %v", result, err)
		}
		if _, err := os.Stat(output); !os.IsNotExist(err) {
			t.Fatalf("unacknowledged edit unexpectedly published: %v", err)
		}
	}
}

func TestClipPitchWorkerErrorRequiresMatchingEdit(t *testing.T) {
	edits := []workerEdit{{Track: 0, ClipPitch: &ClipPitchEdit{Index: clipPitchValue(0), PitchSemitones: clipPitchValue(5.0)}}}
	response := []byte(`{"error":{"reason":"invalid_clip_pitch","edit_index":0}}`)
	index, err := decodeWorkerEditError(response, edits)
	if index == nil || *index != 0 || jobs.NewOutcome(err).ErrorCode != jobs.InvalidClipPitch {
		t.Fatalf("pitch edit failure = %v, %v", index, err)
	}
	index, err = decodeWorkerEditError(response, []workerEdit{{Track: 0, Mute: clipPitchValue(true)}})
	if index != nil || err != nil {
		t.Fatalf("recognized an unrelated pitch edit failure: %v, %v", index, err)
	}
}
