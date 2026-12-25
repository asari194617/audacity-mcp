package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type workerContract struct {
	Version  string `json:"version"`
	Requests []struct {
		Name     string          `json:"name"`
		Request  json.RawMessage `json:"request"`
		Response struct {
			SampleRate int      `json:"sample_rate"`
			LabelCount int      `json:"label_count"`
			Tracks     []object `json:"tracks"`
		} `json:"response"`
		Error   string          `json:"error"`
		Failure json.RawMessage `json:"failure"`
	} `json:"requests"`
}

type workerOutput struct {
	status int
	stdout string
	stderr string
}

func runContractWorker(worker, directory string, args ...string) workerOutput {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, worker, args...)
	command.Dir = directory
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()
	must(ctx.Err())
	output := workerOutput{stdout: stdout.String(), stderr: stderr.String()}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		output.status = exit.ExitCode()
	} else {
		must(err)
	}
	return output
}

func workerContractObject(data []byte) object {
	var result object
	must(json.Unmarshal(data, &result))
	return result
}

func checkWorkerContract(worker, legacy, folder string) {
	var contract workerContract
	must(json.Unmarshal(readFile(filepath.Join("testdata", "project-worker", "contract-v1.json")), &contract))

	probe := runContractWorker(worker, "", "--protocol-version")
	require(probe.status == 0 && strings.TrimSpace(probe.stdout) == contract.Version, probe)
	featureProbe := runContractWorker(worker, "", "--features")
	require(featureProbe.status == 0, featureProbe)
	features := strings.Fields(featureProbe.stdout)
	for _, feature := range []string{
		"track_edits", "create_import", "realtime_effects", "clip_edits",
		"clip_pitch_speed", "envelope_edits", "range_edits", "range_edit_label_sync", "labels", "export_settings",
	} {
		require(slices.Contains(features, feature), "worker missing feature ", feature, ": ", features)
	}

	for index, fixture := range contract.Requests {
		directory := filepath.Join(folder, fmt.Sprintf("contract-%d", index))
		must(os.Mkdir(directory, 0755))
		copyFile(legacy, filepath.Join(directory, "source.aup3"))
		writeFile(filepath.Join(directory, "request.json"), fixture.Request)
		result := runContractWorker(worker, directory, "request.json", "response.json")
		response := filepath.Join(directory, "response.json")
		if fixture.Error != "" {
			require(result.status == 1 && strings.Contains(result.stderr, fixture.Error), fixture.Name, result)
			if len(fixture.Failure) != 0 {
				require(equal(workerContractObject(readFile(response)), workerContractObject(fixture.Failure)), fixture.Name)
				require(!exists(filepath.Join(directory, "preview.wav")), fixture.Name)
			} else {
				require(!exists(response) && !exists(filepath.Join(directory, "snapshot.aup4")), fixture.Name)
			}
			continue
		}

		require(result.status == 0, fixture.Name, result)
		actual := workerContractObject(readFile(response))
		request := workerContractObject(fixture.Request)
		require(integer(actual["sample_rate"]) == fixture.Response.SampleRate, fixture.Name, actual)
		if _, stem := request["stem_track"]; stem {
			_, hasEligibility := actual["eligibility"]
			_, hasLabels := actual["label_count"]
			require(equal(actual["stem"], object{"track": 0, "channels": 1, "frames": 11025}) &&
				!hasEligibility && !hasLabels, fixture.Name, actual)
		} else {
			require(integer(actual["label_count"]) == fixture.Response.LabelCount, fixture.Name, actual)
		}
		require(actual["tracks"] != nil, fixture.Name, actual)
		tracks := objects(actual["tracks"])
		require(len(tracks) == len(fixture.Response.Tracks), fixture.Name, actual)
		for i, fields := range fixture.Response.Tracks {
			for key, expected := range fields {
				value, exists := tracks[i][key]
				require(exists && equal(value, expected), fixture.Name, key, actual)
			}
		}
		for _, field := range []string{"input", "error", "saved_project", "exported_wav"} {
			_, exists := actual[field]
			require(!exists, fixture.Name, field, actual)
		}
		if stagedWave, ok := request["staged_wave"].(string); ok && stagedWave != "" {
			require(peak(filepath.Join(directory, stagedWave)) > 0, fixture.Name)
		}
	}

	// Trailing whitespace is legal JSON but counts toward the request size.
	directory := filepath.Join(folder, "contract-size")
	must(os.Mkdir(directory, 0755))
	first := contract.Requests[0].Request
	request := append(append([]byte{}, first...), bytes.Repeat([]byte(" "), 1024*1024+1-len(first))...)
	writeFile(filepath.Join(directory, "request.json"), request)
	result := runContractWorker(worker, directory, "request.json", "response.json")
	require(result.status == 1 && strings.Contains(result.stderr, "worker request exceeds 1 MiB"), result)
	require(!exists(filepath.Join(directory, "response.json")), result)
}
