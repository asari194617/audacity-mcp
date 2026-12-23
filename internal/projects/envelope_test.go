package projects

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

func TestEnvelopeEditValidation(t *testing.T) {
	for _, test := range []struct {
		edit  string
		valid bool
	}{
		{`{"clip_index":0,"operation":"set","time_seconds":0,"gain_linear":0.5}`, true},
		{`{"clip_index":0,"operation":"set","time_seconds":0,"gain_linear":4}`, true},
		{`{"clip_index":0,"operation":"set","time_seconds":0,"gain_linear":0.0000001}`, true},
		{`{"clip_index":0,"operation":"remove","time_seconds":1}`, true},
		{`{"clip_index":1,"operation":"move","time_seconds":1,"to_time_seconds":0}`, true},
		{`{"clip_index":0,"operation":"set","time_seconds":0,"gain_linear":0}`, false},
		{`{"clip_index":0,"operation":"set","time_seconds":0,"gain_linear":4.01}`, false},
		{`{"clip_index":0,"operation":"set","time_seconds":0}`, false},
		{`{"operation":"set","time_seconds":0,"gain_linear":1}`, false},
		{`{"clip_index":-1,"operation":"set","time_seconds":0,"gain_linear":1}`, false},
		{`{"clip_index":0,"operation":"set","gain_linear":1}`, false},
		{`{"clip_index":0,"operation":"set","time_seconds":-1,"gain_linear":1}`, false},
		{`{"clip_index":0,"operation":"remove","time_seconds":0,"gain_linear":1}`, false},
		{`{"clip_index":0,"operation":"move","time_seconds":0}`, false},
		{`{"clip_index":0,"operation":"move","time_seconds":0,"to_time_seconds":1,"gain_linear":0.5}`, false},
		{`{"clip_index":0,"operation":"unknown","time_seconds":0}`, false},
	} {
		var edit EnvelopeEdit
		if err := json.Unmarshal([]byte(test.edit), &edit); err != nil {
			t.Fatal(err)
		}
		track := 0
		job := Job{Input: "x.aup3", OutputProject: "y.aup4", Edits: []Edit{{Track: &track, EnvelopeEdit: &edit}}}
		err := validateJob(job)
		if (err == nil) != test.valid {
			t.Errorf("validate %s: %v", test.edit, err)
		}
	}
	clip, time, gain := 0, math.NaN(), 1.0
	if validateEnvelopeEdit(&EnvelopeEdit{ClipIndex: &clip, TimeSeconds: &time, Operation: "set", GainLinear: &gain}) == nil {
		t.Fatal("accepted a non-finite point time")
	}
}

func TestEnvelopeWithOtherProjectEdits(t *testing.T) {
	for _, data := range []string{
		`{"create_channels":1,"envelope_edit":{"clip_index":0,"operation":"set","time_seconds":0,"gain_linear":1}}`,
		`{"track":0,"delete":true,"envelope_edit":{"clip_index":0,"operation":"set","time_seconds":0,"gain_linear":1}}`,
		`{"track":0,"clip_pitch":{"index":0,"pitch_semitones":3},"envelope_edit":{"clip_index":0,"operation":"set","time_seconds":0,"gain_linear":1}}`,
		`{"track":0,"clip_edit":{"index":0,"operation":"delete"},"envelope_edit":{"clip_index":0,"operation":"set","time_seconds":0,"gain_linear":1}}`,
		`{"realtime_effect":{"master":true,"action":"chain_enable","enabled":true},"envelope_edit":{"clip_index":0,"operation":"set","time_seconds":0,"gain_linear":1}}`,
	} {
		var edit Edit
		if err := json.Unmarshal([]byte(data), &edit); err != nil {
			t.Fatal(err)
		}
		if err := validateJob(Job{Input: "x.aup3", OutputProject: "y.aup4", Edits: []Edit{edit}}); err == nil {
			t.Errorf("accepted incompatible operations: %s", data)
		}
	}
}

func TestEnvelopeWorkerWireAndError(t *testing.T) {
	var job Job
	if err := json.Unmarshal([]byte(`{"input":"x.aup3","output_wav":"y.wav","include_envelopes":true,"edits":[{"track":1,"envelope_edit":{"clip_index":2,"operation":"move","time_seconds":1,"to_time_seconds":2}}]}`), &job); err != nil {
		t.Fatal(err)
	}
	request := makeWorkerRequest(job, "source", "snapshot", "staged")
	if !request.IncludeEnvelopes || !request.IncludeClipIntervals || !request.IncludeClipDetails || !request.requiresEnvelopeSupport() ||
		request.Edits[0].EnvelopeEdit == nil || *request.Edits[0].EnvelopeEdit.ClipIndex != 2 {
		t.Fatalf("request lost envelope data: %#v", request)
	}
	data := []byte(`{"error":{"reason":"invalid_envelope_point","edit_index":0}}`)
	index, err := decodeWorkerEditError(data, request.Edits)
	if index == nil || *index != 0 || jobs.NewOutcome(err).ErrorCode != jobs.InvalidEnvelopePoint {
		t.Fatalf("edit error index=%v err=%v", index, err)
	}
	if index, err := decodeWorkerEditError(data, []workerEdit{{Track: 0}}); index != nil || err != nil {
		t.Fatalf("recognized envelope error on unrelated edit: %v %v", index, err)
	}
	response, err := decodeWorkerResponse([]byte(`{"sample_rate":44100,"supports_envelope_edits":true,"tracks":[{"index":0,"clip_intervals":[{"start_seconds":1,"end_seconds":2,"envelope_points":[{"time_seconds":0.5,"gain_linear":0.25}],"envelope_duration_seconds":1,"envelope_default_gain":1,"envelope_interpolation":"exponential","envelope_points_truncated":true}]}]}`))
	if err != nil || !response.SupportsEnvelopeEdits {
		t.Fatalf("decode envelope response: %#v %v", response, err)
	}
	interval := (*response.jobResult().Tracks[0].ClipIntervals)[0]
	if interval.EnvelopePoints == nil || len(*interval.EnvelopePoints) != 1 ||
		(*interval.EnvelopePoints)[0] != (EnvelopePoint{TimeSeconds: 0.5, GainLinear: 0.25}) ||
		!interval.EnvelopePointsTruncated || interval.EnvelopeInterpolation != "exponential" ||
		*interval.EnvelopeDurationSeconds != 1 || *interval.EnvelopeDefaultGain != 1 {
		t.Fatalf("unexpected interval: %#v", interval)
	}
}

func TestLegacyWorkerCannotPublishIgnoredEnvelopeEdits(t *testing.T) {
	directory := t.TempDir()
	input := filepath.Join(directory, "source.aup3")
	files(t, input)
	output := filepath.Join(directory, "output.aup4")
	clip, track, time, gain := 0, 0, 0.0, 0.5
	name := "new name"
	job := Job{
		Input: input, OutputProject: output,
		Edits: []Edit{{Track: &track, Name: &name, EnvelopeEdit: &EnvelopeEdit{
			ClipIndex: &clip, Operation: "set", TimeSeconds: &time, GainLinear: &gain,
		}}},
	}
	engine := NewEngine(testWorker(t))
	for _, dryRun := range []bool{false, true} {
		result, err := engine.Run(t.Context(), Batch{Jobs: []Job{job}, DryRun: dryRun})
		if err != nil || result.Status != jobs.Failed || result.Jobs[0].ErrorCode != jobs.WorkerUnavailable ||
			result.Jobs[0].Published != (jobs.Artifacts{}) {
			t.Fatalf("accepted unsupported envelope changes: %+v %v", result, err)
		}
		if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("legacy worker output became visible: %v", err)
		}
	}
}
