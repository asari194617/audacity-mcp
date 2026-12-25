package projects

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

func TestClipEditValidationAndWire(t *testing.T) {
	for _, tc := range []struct {
		name  string
		data  string
		valid bool
	}{
		{"move to zero", `{"operation":"move","index":0,"start_seconds":0,"destination_track":0}`, true},
		{"duplicate replace", `{"operation":"duplicate","index":1,"start_seconds":1,"overlap":"replace"}`, true},
		{"trim from zero", `{"operation":"trim","index":0,"start_seconds":0}`, true},
		{"trim both ends", `{"operation":"trim","index":0,"start_seconds":0,"end_seconds":1}`, true},
		{"join", `{"operation":"join","index":0,"last_index":1}`, true},
		{"delete", `{"operation":"delete","index":0}`, true},
		{"group", `{"operation":"group","index":0,"members":[{"track":0,"index":1}]}`, true},
		{"ungroup", `{"operation":"ungroup","index":0}`, true},
		{"rename", `{"operation":"rename","index":0,"name":"エンディング 🎙"}`, true},
		{"rename missing name", `{"operation":"rename","index":0}`, false},
		{"rename empty name", `{"operation":"rename","index":0,"name":""}`, true},
		{"rename whitespace name", `{"operation":"rename","index":0,"name":"　"}`, true},
		{"rename NUL", `{"operation":"rename","index":0,"name":"a\u0000b"}`, false},
		{"rename long name", `{"operation":"rename","index":0,"name":"` + strings.Repeat("界", 342) + `"}`, false},
		{"rename with time", `{"operation":"rename","index":0,"name":"Outro","start_seconds":1}`, false},
		{"rename with members", `{"operation":"rename","index":0,"name":"Outro","members":[]}`, false},
		{"rename field on delete", `{"operation":"delete","index":0,"name":"Outro"}`, false},
		{"unknown", `{"operation":"reverse","index":0}`, false},
		{"missing index", `{"operation":"delete"}`, false},
		{"negative index", `{"operation":"delete","index":-1}`, false},
		{"overflow index", `{"operation":"delete","index":2147483648}`, false},
		{"missing start", `{"operation":"move","index":0}`, false},
		{"negative position", `{"operation":"move","index":0,"start_seconds":-1}`, false},
		{"unknown overlap", `{"operation":"move","index":0,"start_seconds":1,"overlap":"ripple"}`, false},
		{"trim empty", `{"operation":"trim","index":0,"start_seconds":1,"end_seconds":1}`, false},
		{"join reverse", `{"operation":"join","index":1,"last_index":0}`, false},
		{"group empty", `{"operation":"group","index":0}`, false},
		{"group malformed member", `{"operation":"group","index":0,"members":[{"track":0}]}`, false},
		{"delete move fields", `{"operation":"delete","index":0,"start_seconds":1}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var clip ClipEdit
			if err := json.Unmarshal([]byte(tc.data), &clip); err != nil {
				t.Fatal(err)
			}
			track := 0
			job := Job{Input: "source.aup3", OutputProject: "out.aup4", Edits: []Edit{{Track: &track, ClipEdit: &clip}}, IncludeClipDetails: true}
			err := validateJob(job)
			if (err == nil) != tc.valid {
				t.Fatalf("unexpected validation error: %v", err)
			}
			if err == nil {
				request := makeWorkerRequest(job, "source", "staged", "")
				if request.Edits[0].ClipEdit != &clip || !request.IncludeClipDetails || !request.requiresClipEdits() {
					t.Fatalf("clip edit lost in worker request: %+v", request)
				}
				if request.renamesClip() != (clip.Operation == "rename") {
					t.Fatalf("wrong clip rename capability requirement: %+v", request)
				}
			}
		})
	}
}

func TestClipNamesWithOlderWorker(t *testing.T) {
	dir := t.TempDir()
	source, output, worker := filepath.Join(dir, "source.aup4"), filepath.Join(dir, "output.aup4"), filepath.Join(dir, "worker")
	files(t, source)
	script := `#!/bin/sh
if [ "$1" = "--protocol-version" ]; then
	echo 1
	exit
fi
printf '%s\n' '{"sample_rate":44100,"supports_clip_edits":true,"tracks":[{"clip_intervals":[{"index":0,"clip_id":"42"}]}]}' > "$2"
`
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	engine := NewEngine(worker)
	inspected, err := engine.Run(t.Context(), Batch{Jobs: []Job{{Input: source, IncludeClipDetails: true}}})
	if err != nil || inspected.Failed() || (*inspected.Jobs[0].Tracks[0].ClipIntervals)[0].Name != nil {
		t.Fatal(inspected, err)
	}
	index, name := 0, "Renamed"
	job := Job{Input: source, OutputProject: output, Edits: []Edit{{
		Track: &index, ClipEdit: &ClipEdit{Operation: "rename", Index: &index, Name: &name},
	}}}
	for _, dryRun := range []bool{true, false} {
		result, _ := engine.Run(t.Context(), Batch{DryRun: dryRun, Jobs: []Job{job}})
		if result.Jobs[0].ErrorCode != jobs.WorkerUnavailable {
			t.Fatalf("dry run=%t: %+v", dryRun, result)
		}
		if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("old worker published an output: %v", err)
		}
	}
}

func TestClipEditRejectsMissingWorkerAcknowledgement(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.aup3")
	out := filepath.Join(dir, "output.aup4")
	files(t, source)
	index := 0
	name := "This legacy edit would succeed"
	job := Job{Input: source, OutputProject: out, Edits: []Edit{{Track: &index, Name: &name, ClipEdit: &ClipEdit{Operation: "delete", Index: &index}}}}
	engine := NewEngine(testWorker(t))
	for _, dry := range []bool{true, false} {
		result, _ := engine.Run(t.Context(), Batch{DryRun: dry, Jobs: []Job{job}})
		if result.Jobs[0].ErrorCode != jobs.WorkerUnavailable {
			t.Fatalf("dry run=%t: %+v", dry, result)
		}
		if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("old worker published an output: %v", err)
		}
	}
	result, _ := engine.Run(t.Context(), Batch{Jobs: []Job{{Input: source, IncludeClipDetails: true}}})
	if result.Jobs[0].ErrorCode != jobs.WorkerUnavailable {
		t.Fatal(result)
	}
}

func TestClipWorkerEditErrorRequiresMatchingOperation(t *testing.T) {
	index := 0
	edits := []workerEdit{{Track: 0, ClipEdit: &ClipEdit{Operation: "move", Index: &index}}, {Track: 0, Mute: new(bool)}}
	for _, code := range []jobs.Code{jobs.ClipNotFound, jobs.InvalidClipEdit, jobs.ClipOverlap} {
		data := []byte(`{"error":{"reason":"` + string(code) + `","edit_index":0}}`)
		index, err := decodeWorkerEditError(data, edits)
		if index == nil || *index != 0 || jobs.NewOutcome(err).ErrorCode != code {
			t.Fatalf("unexpected error for %s: %v", code, err)
		}
		data = []byte(`{"error":{"reason":"` + string(code) + `","edit_index":1}}`)
		if index, err := decodeWorkerEditError(data, edits); index != nil || err != nil {
			t.Fatalf("accepted unrelated error for %s", code)
		}
	}
}
