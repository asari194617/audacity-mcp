package projects

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

func TestRealtimeEffectJobValidation(t *testing.T) {
	for _, test := range []struct {
		name, edit string
		valid      bool
	}{
		{"master add", `{"realtime_effect":{"master":true,"action":"add","effect_id":"example","enabled":false}}`, true},
		{"track configure", `{"track":0,"realtime_effect":{"action":"configure","index":0,"parameters":{"Gain":"-6"}}}`, true},
		{"move", `{"track":0,"realtime_effect":{"action":"move","index":1,"to_index":0}}`, true},
		{"chain bypass", `{"track":0,"realtime_effect":{"action":"chain_enable","enabled":false}}`, true},
		{"master with track", `{"track":0,"realtime_effect":{"master":true,"action":"add","effect_id":"example"}}`, false},
		{"no track", `{"realtime_effect":{"action":"add","effect_id":"example"}}`, false},
		{"combine lifecycle", `{"track":0,"duplicate":true,"realtime_effect":{"action":"remove","index":0}}`, false},
		{"combine solo", `{"track":0,"solo":false,"realtime_effect":{"action":"remove","index":0}}`, false},
		{"combine operations", `{"track":0,"mute":true,"realtime_effect":{"action":"remove","index":0}}`, false},
		{"no index", `{"track":0,"realtime_effect":{"action":"enable","enabled":false}}`, false},
		{"negative index", `{"track":0,"realtime_effect":{"action":"move","index":-1,"to_index":0}}`, false},
		{"action fields", `{"track":0,"realtime_effect":{"action":"remove","index":0,"enabled":false}}`, false},
		{"empty parameters", `{"track":0,"realtime_effect":{"action":"configure","index":0}}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var edit Edit
			if err := json.Unmarshal([]byte(test.edit), &edit); err != nil {
				t.Fatal(err)
			}
			job := Job{Input: "source.aup3", OutputProject: "result.aup4", Edits: []Edit{edit}}
			if err := validateJob(job); (err == nil) != test.valid {
				t.Fatalf("validation = %v", err)
			}
			if test.valid {
				request := makeWorkerRequest(job, "source.aup3", "staged.aup4", "")
				if !requiresRealtimeEffects(request) || request.Edits[0].RealtimeEffect != edit.RealtimeEffect {
					t.Fatalf("lost effect edit: %+v", request)
				}
				if edit.RealtimeEffect.Master && request.Edits[0].Track != -1 {
					t.Fatal("master edit requires absent track marker")
				}
			}
		})
	}
}

func TestUnacknowledgedRealtimeEffectsNeverPublished(t *testing.T) {
	folder := t.TempDir()
	input, output := filepath.Join(folder, "source.aup3"), filepath.Join(folder, "new.aup4")
	if err := os.WriteFile(input, []byte("untouched input"), 0600); err != nil {
		t.Fatal(err)
	}
	track, index := 0, 0
	batch := Batch{Jobs: []Job{{Input: input, OutputProject: output, Edits: []Edit{{Track: &track, RealtimeEffect: &RealtimeEffectEdit{Action: "remove", Index: &index}}}}}}
	result, _ := NewEngine(testWorker(t)).Run(t.Context(), batch)
	if len(result.Jobs) != 1 || result.Jobs[0].ErrorCode != jobs.WorkerUnavailable {
		t.Fatalf("unexpected result: %+v", result)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("unacknowledged worker published output: %v", err)
	}
}

func TestRealtimeEffectInspectionAndFailureDecoding(t *testing.T) {
	decoded, err := decodeWorkerResponse([]byte(`{"sample_rate":44100,"supports_realtime_effects":true,"tracks":[{"index":0,"realtime_effects":{"active":true,"effects":[{"index":0,"id":"built-in","available":true,"enabled":false,"parameters":{"Gain":"-6"}}]}}],"master_realtime_effects":{"active":false,"effects":[]}}`))
	if err != nil {
		t.Fatal(err)
	}
	result := decoded.jobResult()
	if result.MasterRealtimeEffects == nil || result.MasterRealtimeEffects.Active || result.Tracks[0].RealtimeEffects.Effects[0].Parameters["Gain"] != "-6" {
		t.Fatalf("lost effects: %+v", result)
	}
	data := []byte(`{"error":{"reason":"unsupported_realtime_effect","edit_index":0}}`)
	edits := []workerEdit{{RealtimeEffect: &RealtimeEffectEdit{Action: "add", EffectID: "missing"}}}
	if index, err := decodeWorkerEditError(data, edits); index == nil || *index != 0 || jobs.NewOutcome(err).ErrorCode != "unsupported_realtime_effect" {
		t.Fatalf("bad effect error: %v %v", index, err)
	}
	if index, err := decodeWorkerEditError(data, []workerEdit{{Track: 0}}); index != nil || err != nil {
		t.Fatal("recognized error for unrelated edit")
	}
}
