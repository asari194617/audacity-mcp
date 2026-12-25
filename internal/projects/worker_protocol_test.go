package projects

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

type workerContractFixtures struct {
	Version  string `json:"version"`
	Requests []struct {
		Name     string          `json:"name"`
		Request  json.RawMessage `json:"request"`
		Job      *Job            `json:"job"`
		Response json.RawMessage `json:"response"`
		Failure  json.RawMessage `json:"failure"`
	} `json:"requests"`
}

func loadWorkerContract(t *testing.T) workerContractFixtures {
	t.Helper()
	data, err := os.ReadFile("../../testdata/project-worker/contract-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures workerContractFixtures
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	return fixtures
}

func TestWorkerContractFixtures(t *testing.T) {
	for _, fixture := range loadWorkerContract(t).Requests {
		if fixture.Response == nil {
			continue
		}
		t.Run(fixture.Name, func(t *testing.T) {
			if fixture.Job != nil {
				if err := validateJob(*fixture.Job); err != nil {
					t.Fatal(err)
				}
				wav := ""
				if fixture.Job.OutputWAV != "" {
					wav = "preview.wav"
				}
				encoded, err := json.Marshal(makeWorkerRequest(*fixture.Job, "source.aup3", "snapshot.aup4", wav))
				if err != nil {
					t.Fatal(err)
				}
				var want, got map[string]any
				if err := json.Unmarshal(fixture.Request, &want); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(encoded, &got); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("encoded request %s, want %s", encoded, fixture.Request)
				}
			}
			response, err := decodeWorkerResponse(fixture.Response)
			if err != nil {
				t.Fatal(err)
			}
			var want JobResult
			if err := json.Unmarshal(fixture.Response, &want); err != nil {
				t.Fatal(err)
			}
			if got := response.jobResult(); !reflect.DeepEqual(got, want) {
				t.Fatalf("public result %+v, want %+v", got, want)
			}
		})
	}
}

func TestWorkerEditFailures(t *testing.T) {
	for _, fixture := range loadWorkerContract(t).Requests {
		if fixture.Failure == nil {
			continue
		}
		t.Run(fixture.Name, func(t *testing.T) {
			var request workerRequest
			if err := json.Unmarshal(fixture.Request, &request); err != nil {
				t.Fatal(err)
			}
			index, err := decodeWorkerEditError(fixture.Failure, request.Edits)
			last := len(request.Edits) - 1
			code := jobs.TrackNotFound
			if request.Edits[last].SplitAtSeconds != nil {
				code = jobs.InvalidSplitPoint
			}
			if index == nil || *index != last || jobs.NewOutcome(err).ErrorCode != code {
				t.Fatalf("unexpected edit failure: %v, %v", index, err)
			}
		})
	}
}

func TestWorkerEditErrorRequiresKnownReasonAndMatchingEdit(t *testing.T) {
	edits := []workerEdit{{Track: 0, Mute: new(bool)}}
	for _, data := range []string{
		`{"error":{"reason":"track_not_found","edit_index":0}`,
		`{"error":{"reason":"private detail","edit_index":0}}`,
		`{"error":{"reason":"track_not_found"}}`,
		`{"error":{"reason":"track_not_found","edit_index":null}}`,
		`{"error":{"reason":"track_not_found","edit_index":-1}}`,
		`{"error":{"reason":"track_not_found","edit_index":1}}`,
		`{"error":{"reason":"track_not_found","edit_index":0.5}}`,
		`{"error":{"reason":"invalid_split_point","edit_index":0}}`,
	} {
		if index, err := decodeWorkerEditError([]byte(data), edits); index != nil || err != nil {
			t.Errorf("recognized invalid edit error %s", data)
		}
	}
}

func TestWorkerExportFailure(t *testing.T) {
	const noAudioResponse = `{"error":{"reason":"no_audio","message":"private diagnostic"}}`
	for _, tc := range []struct {
		name, response, exit, stagedWAV string
		code                            jobs.Code
		message                         string
	}{
		{"no audio", noAudioResponse, "1", "mix.wav", jobs.NoAudio, "The project has no audio to export."},
		{"missing response", "", "1", "mix.wav", jobs.WorkerFailed, "Audacity project worker failed"},
		{"invalid JSON", noAudioResponse + "invalid", "1", "mix.wav", jobs.WorkerFailed, "Audacity project worker failed"},
		{"other reason", `{"error":{"reason":"unavailable_master_realtime_effect"}}`, "1", "mix.wav", jobs.WorkerFailed, "Audacity project worker failed"},
		{"wrong exit", noAudioResponse, "2", "mix.wav", jobs.WorkerFailed, "Audacity project worker failed"},
		{"save only", noAudioResponse, "1", "", jobs.WorkerFailed, "Audacity project worker failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			worker := filepath.Join(dir, "worker")
			script := "#!/bin/sh\n"
			if tc.response != "" {
				script += "printf '%s\\n' '" + tc.response + "' > \"$2\"\n"
			}
			script += "exit " + tc.exit + "\n"
			if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			request := workerRequest{StagedWAV: tc.stagedWAV, SaveProject: tc.stagedWAV == ""}
			_, err := NewEngine(worker).executeWorker(t.Context(), worker, dir, maxWorkerResponseBytes, request)
			if outcome := jobs.NewOutcome(err); outcome.ErrorCode != tc.code || outcome.Error != tc.message {
				t.Fatalf("unexpected export failure: %+v", outcome)
			}
		})
	}
}

func TestWorkerProtocolNegotiation(t *testing.T) {
	version := loadWorkerContract(t).Version
	for _, test := range []struct {
		name   string
		stdout string
		valid  bool
	}{
		{"supported", version, true},
		{"unsupported", "2", false},
		{"unexpected stdout", version + "\nextra output", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			worker := filepath.Join(t.TempDir(), "worker")
			script := "#!/bin/sh\n[ \"$#\" = 1 ] && [ \"$1\" = --protocol-version ] || exit 1\nprintf '%s\\n' '" + test.stdout + "'\n"
			if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			err := NewEngine(worker).probeWorker(t.Context(), worker)
			if test.valid && err != nil || !test.valid && (err == nil || !strings.Contains(err.Error(), "protocol mismatch")) {
				t.Fatalf("unexpected negotiation result: %v", err)
			}
		})
	}
}

func TestWorkerResponseValidationAndFieldOwnership(t *testing.T) {
	for _, data := range []string{
		`{"tracks":[]}`,
		`{"sample_rate":0,"tracks":[]}`,
		`{"sample_rate":44100}`,
		`{"sample_rate":44100,"tracks":null}`,
		`{"sample_rate":44100,"tracks":"bad"}`,
	} {
		if _, err := decodeWorkerResponse([]byte(data)); err == nil {
			t.Errorf("accepted invalid response %s", data)
		}
	}
	response, err := decodeWorkerResponse([]byte(`{
		"sample_rate":48000, "tracks":[], "input":"worker path",
		"saved_project":"worker path", "exported_wav":"worker path", "error":"worker diagnostic"
	}`))
	if err != nil {
		t.Fatal(err)
	}
	want := JobResult{SampleRate: 48000, Tracks: []Track{}}
	if got := response.jobResult(); !reflect.DeepEqual(got, want) {
		t.Fatalf("public result %+v, want %+v", got, want)
	}
}
