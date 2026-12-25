package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"path/filepath"
	"time"

	"github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
)

func aup3IntegerField(index uint16, value uint32) []byte {
	field := binary.LittleEndian.AppendUint16([]byte{4}, index)
	return binary.LittleEndian.AppendUint32(field, value)
}

func makeStereoTone(source, destination string) {
	copyFile(source, destination)
	db := openDB(destination)
	defer db.close()
	doc := db.blobs("SELECT doc FROM project")[0]

	// The fixture stores wavetrack=4, channel=7 and linked=8 as field IDs.
	begin := bytes.Index(doc, []byte{1, 4, 0})
	require(begin >= 0, destination)
	endOffset := bytes.Index(doc[begin:], []byte{2, 4, 0})
	require(endOffset >= 0, destination)
	end := begin + endOffset + 3
	mono := doc[begin:end]
	leftChannel := aup3IntegerField(7, 0)
	unlinked := aup3IntegerField(8, 0)
	require(bytes.Count(mono, leftChannel) == 1 && bytes.Count(mono, unlinked) == 1, destination)
	left := bytes.Replace(mono, unlinked, aup3IntegerField(8, 3), 1)
	right := bytes.Replace(mono, leftChannel, aup3IntegerField(7, 1), 1)
	doc = bytes.Join([][]byte{doc[:begin], left, right, doc[end:]}, nil)
	db.exec("UPDATE project SET doc=?", doc)
}

func checkPitchTone(path string, duration, frequency float64, channels int) {
	wave := readWAV(path)
	require(wave.channels == channels && wave.sampleBytes == 2, path, wave.channels, wave.sampleBytes)
	samples := wave.samples()
	frames := len(samples) / channels
	require(math.Abs(float64(frames)-math.RoundToEven(float64(wave.rate)*duration)) <= 2, path, frames, duration)
	if channels == 2 {
		// Identical fixture channels should stay coherent through stretch.
		// The PCM exporter applies independent dither to each channel.
		var difference float64
		for index := 0; index < len(samples); index += 2 {
			difference += math.Abs(float64(samples[index]) - float64(samples[index+1]))
		}
		require(difference/float64(frames) < 5, path, difference)
	}

	// Analyze the center of the clip to avoid stretch filter transients.
	for channel := 0; channel < channels; channel++ {
		center := make([]int16, 0, frames/2)
		for frame := frames / 4; frame < 3*frames/4; frame++ {
			center = append(center, samples[frame*channels+channel])
		}
		var crossings []int
		for index := 1; index < len(center); index++ {
			if center[index-1] < 0 && center[index] >= 0 {
				crossings = append(crossings, index)
			}
		}
		require(len(crossings) >= 2 && pcmPeak(center) >= 100, path, channel)
		measured := float64((len(crossings)-1)*wave.rate) / float64(crossings[len(crossings)-1]-crossings[0])
		require(near(measured, frequency, 0.05*max(math.Abs(measured), math.Abs(frequency))), path, channel, measured, frequency)
	}
}

func checkClipPitch(s suite, source, folder string) {
	plans := []struct {
		name                       string
		settings                   object
		duration, frequency, pitch float64
		stretch                    float64
		channels                   int
	}{
		{"pitch", object{"pitch_semitones": 12}, 0.25, 880, 12, 1, 1},
		{"tempo", object{"tempo_ratio": 0.5}, 0.5, 440, 0, 2, 1},
		{"speed", object{"speed_ratio": 2}, 0.125, 880, 12, 0.5, 2},
	}
	stereo := filepath.Join(folder, "clip-pitch-stereo.aup3")
	makeStereoTone(source, stereo)
	var jobs []object
	for _, plan := range plans {
		input := source
		if plan.channels == 2 {
			input = stereo
		}
		settings := object{"index": 0}
		for name, value := range plan.settings {
			settings[name] = value
		}
		jobs = append(jobs, object{
			"input": input, "output_project": filepath.Join(folder, fmt.Sprintf("clip-%s.aup4", plan.name)),
			"output_wav": filepath.Join(folder, fmt.Sprintf("clip-%s.wav", plan.name)), "include_clip_intervals": true,
			"edits": []object{{"track": 0, "clip_pitch": settings}},
		})
	}
	dry := s.projectRequest(object{"dry_run": true, "jobs": jobs}, 0)
	dryJobs := objects(dry["jobs"])
	require(len(dryJobs) == len(jobs), dry)
	for index, job := range dryJobs {
		require(str(job["status"]) == "succeeded" && equal(job["published"], object{}), dry)
		require(!exists(str(jobs[index]["output_project"])), jobs)
	}

	results := func() []object {
		client, err := testworkflow.StartMCP(s.cli, s.env, "clip-pitch-test", "--enable-file-output")
		must(err)
		defer func() { must(client.Close()) }()
		reply, err := client.Call("audacity_process_projects", object{"jobs": jobs}, testworkflow.Timeout(90*time.Second))
		must(err)
		require(reply["isError"] != true, reply)
		return objects(obj(reply["structuredContent"])["jobs"])
	}()
	require(len(results) == len(jobs), results)
	for index, result := range results {
		job, plan := jobs[index], plans[index]
		track := objects(result["tracks"])[0]
		require(str(result["status"]) == "succeeded" && integer(track["channels"]) == plan.channels, result)
		interval := objects(track["clip_intervals"])[0]
		duration := num(interval["end_seconds"]) - num(interval["start_seconds"])
		require(near(duration, plan.duration, 1/num(result["sample_rate"])), interval)
		pitch := 0.0
		if value, ok := interval["pitch_semitones"]; ok {
			pitch = num(value)
		}
		stretch := 1.0
		if value, ok := interval["stretch_ratio"]; ok {
			stretch = num(value)
		}
		require(pitch == plan.pitch && stretch == plan.stretch, interval)
		checkPitchTone(str(job["output_wav"]), plan.duration, plan.frequency, plan.channels)

		reopened := filepath.Join(folder, fmt.Sprintf("clip-%s-reopened.wav", plan.name))
		reopenJob := object{"input": job["output_project"], "output_wav": reopened, "include_clip_details": true}
		reopenedResult := s.manifest([]object{reopenJob})[0]
		again := objects(objects(reopenedResult["tracks"])[0]["clip_intervals"])[0]
		require(integer(again["index"]) == 0 && str(again["clip_id"]) != "", again)
		// Snapshot-local fields such as clip IDs can differ after reopening.
		for _, field := range []string{"start_seconds", "end_seconds", "pitch_semitones", "stretch_ratio"} {
			require(interval[field] == again[field], interval, again)
		}
		checkPitchTone(reopened, plan.duration, plan.frequency, plan.channels)
	}

	crowded := filepath.Join(folder, "clip-pitch-crowded.aup3")
	addClipTracks(source, crowded, [][]float64{{0, 0.3}})
	invalid := []struct {
		name     string
		settings object
	}{
		{"overlap", object{"index": 0, "tempo_ratio": 0.5}},
		{"missing", object{"index": 4, "pitch_semitones": 2}},
	}
	for _, plan := range invalid {
		path := filepath.Join(folder, fmt.Sprintf("clip-pitch-%s.aup4", plan.name))
		job := object{"input": crowded, "output_project": path, "edits": []object{{"track": 0, "clip_pitch": plan.settings}}}
		failed := s.manifest([]object{job}, 1)[0]
		require(str(failed["error_code"]) == "invalid_clip_pitch" && integer(failed["edit_index"]) == 0, failed)
		require(equal(failed["published"], object{}) && !exists(path), failed)
	}
	shortened := filepath.Join(folder, "clip-pitch-shortened.aup4")
	result := s.manifest([]object{{
		"input": crowded, "output_project": shortened, "include_clip_intervals": true,
		"edits": []object{{"track": 0, "clip_pitch": object{"index": 0, "tempo_ratio": 2}}},
	}})[0]
	intervals := objects(objects(result["tracks"])[0]["clip_intervals"])
	const tolerance = 1.0 / 44100
	require(near(num(intervals[0]["end_seconds"]), 0.125, tolerance), intervals)
	require(near(num(intervals[1]["start_seconds"]), 0.3, tolerance), intervals)
	require(near(num(intervals[1]["end_seconds"]), 0.55, tolerance), intervals)
}
