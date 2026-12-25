package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
)

func soloLastTrack(source string) {
	db := openDB(source)
	defer db.close()
	fields := db.blobs("SELECT dict, doc FROM project")
	dictionary, doc := fields[0], fields[1]

	// The fixture stores field names as UTF-32LE. Entry 17 is the next ID.
	solo := []byte{'s', 0, 0, 0, 'o', 0, 0, 0, 'l', 0, 0, 0, 'o', 0, 0, 0}
	dictionary = binary.LittleEndian.AppendUint16(append(dictionary, 15), 17)
	dictionary = binary.LittleEndian.AppendUint16(dictionary, uint16(len(solo)))
	dictionary = append(dictionary, solo...)
	trackTag := []byte{1, 4, 0}
	offset := bytes.LastIndex(doc, trackTag)
	require(offset >= 0, "legacy fixture has no audio track", source)
	offset += len(trackTag)
	soloField := []byte{4, 17, 0, 1, 0, 0, 0}
	updated := append(append(append([]byte(nil), doc[:offset]...), soloField...), doc[offset:]...)
	db.exec("UPDATE project SET dict = ?, doc = ?", dictionary, updated)
}

func stemSamples(path string, channels, frames int) []int16 {
	wav := readWAV(path)
	require(wav.channels == channels && wav.rate == 44100 && wav.sampleBytes == 2 && len(wav.data) == frames*channels*2,
		"unexpected PCM WAV shape", path, wav.channels, wav.rate, wav.sampleBytes, len(wav.data))
	return wav.samples()
}

func checkStereoMix(path string, tone []int16, start int, left, right float64) {
	actual := stemSamples(path, 2, 44100)
	maxDifference := 0.0
	for i := 0; i < len(actual)/2; i++ {
		var expected float64
		if i >= start && i-start < len(tone) {
			expected = float64(tone[i-start])
		}
		maxDifference = max(maxDifference, math.Abs(float64(actual[2*i])-expected*left),
			math.Abs(float64(actual[2*i+1])-expected*right))
	}
	// Allow for independent PCM dithering, including in silent regions.
	require(maxDifference < 32, "stereo mix differs from aligned fixture", path, maxDifference)
}

func checkStems(s suite, legacy, reference, folder string) {
	source := filepath.Join(folder, "stem-source.aup3")
	saved := filepath.Join(folder, "stem-project.aup4")
	mixed := filepath.Join(folder, "stem-mix.wav")
	addClipTracks(legacy, source, [][]float64{{0}, {0.5}, {0.75}})
	soloLastTrack(source)
	prepare := object{"input": source, "output_project": saved, "edits": []object{
		{"track": 0, "pan": -1}, {"track": 1, "gain_db": -6, "pan": 1, "mute": true},
	}}
	s.manifest([]object{prepare})
	original := digest(saved)
	result := s.manifest([]object{{"input": saved, "output_wav": mixed}})[0]
	tracks := objects(result["tracks"])
	require(tracks[1]["mute"] == true, tracks)
	for _, track := range tracks {
		require(track["name"] == tracks[0]["name"], tracks)
	}

	// Each stem ignores solo and mute, retaining exact clip placement and the full duration.
	tone := stemSamples(reference, 1, 11025)
	checkStereoMix(mixed, tone, 33075, 1, 1)
	paths := []string{
		filepath.Join(folder, "stem-0.wav"),
		filepath.Join(folder, "stem-1.wav"),
		filepath.Join(folder, "stem-2.wav"),
	}
	writeFile(paths[0], []byte("existing output"))
	batch := object{"input": saved, "stems": []object{
		{"track": 1, "output_wav": paths[1]}, {"track": 0, "output_wav": paths[0]},
	}}
	partial := s.cliJSON([]string{"stems", "-"}, testworkflow.CLIOptions{Input: jsonText(batch), Status: 1})
	require(partial["status"] == "partial" && integer(partial["sample_rate"]) == 44100 &&
		integer(partial["frames"]) == 44100 && integer(partial["channels"]) == 2, partial)
	jobs := objects(partial["jobs"])
	require(len(jobs) == 2, partial)
	first, second := jobs[0], jobs[1]
	require(integer(first["track"]) == 1 && equal(first["published"], object{"wav": paths[1]}), partial)
	require(integer(second["track"]) == 0 && second["error_code"] == "output_exists" &&
		len(obj(second["published"])) == 0, partial)
	require(string(readFile(paths[0])) == "existing output", paths[0])
	checkStereoMix(paths[1], tone, 22050, 0, math.Pow(10, -6.0/20))

	// Retry only the unpublished stem with restricted scopes and reduced detail.
	scoped := filepath.Join(folder, "stem-scoped.aup4")
	copyFile(saved, scoped)
	batch = object{"input": scoped, "stems": []object{{"track": 0, "output_wav": paths[2]}}}
	checkReducedStem(s, batch, folder)
	checkStereoMix(paths[2], tone, 0, 1, 0)
	require(digest(saved) == original, saved)

	chain := &fixtureEffect{
		id: "Effect_Audacity_Audacity_Bass and Treble_Built-in Effect: Bass and Treble", active: true, enabled: true,
		settings: [][2]string{{"Bass", "0"}, {"Treble", "0"}, {"Gain", "-6"}, {"Link Sliders", "0"}},
	}
	processed := filepath.Join(folder, "stem-effects.aup3")
	addRealtimeEffects(legacy, processed, chain, chain)
	output := filepath.Join(folder, "stem-effects.wav")
	batch = object{"input": processed, "stems": []object{{"track": 0, "output_wav": output}}}
	s.cliJSON([]string{"stems", "-"}, testworkflow.CLIOptions{Input: jsonText(batch)})
	var renderedMax, originalMax int16
	for i, sample := range stemSamples(output, 1, 11025) {
		renderedMax = max(renderedMax, sample)
		originalMax = max(originalMax, tone[i])
	}
	require(near(float64(renderedMax)/float64(originalMax), math.Pow(10, -12.0/20), 0.002), output)

	// Truncating the exact endpoint would emit 11031 frames instead of 11032.
	offset := filepath.Join(folder, "stem-offset.aup3")
	addClipTracks(legacy, offset, [][]float64{{7.0 / 44100}})
	output = filepath.Join(folder, "stem-offset.wav")
	batch = object{"input": offset, "stems": []object{{"track": 0, "output_wav": output}}}
	s.cliJSON([]string{"stems", "-"}, testworkflow.CLIOptions{Input: jsonText(batch)})
	for i, sample := range stemSamples(output, 1, 11032)[7:] {
		require(math.Abs(float64(sample)-float64(tone[i])) < 32, "misaligned stem sample", output, i)
	}

	checkStemCancel(s, legacy, folder)
}

func checkReducedStem(s suite, batch object, folder string) {
	env := environment(s.env, "AUDACITY_MCP_REDUCED_DETAIL=1")
	client, err := testworkflow.StartMCP(s.cli, env, "stem-retry",
		"--enable-file-output", "--read-root", folder, "--output-root", folder)
	require(err == nil, err)
	defer func() { require(client.Close() == nil, "close stem retry MCP session") }()
	updates := []object{}
	response, err := client.Call("audacity_export_stems", batch, testworkflow.ProgressToken("stems"), testworkflow.Timeout(90*time.Second), testworkflow.OnProgress(func(update object) {
		updates = append(updates, update)
	}))
	require(err == nil, err)
	reply := obj(response)
	result := obj(reply["structuredContent"])
	serialized, err := json.Marshal(reply)
	require(err == nil, err)
	require(reply["isError"] != true && result["status"] == "succeeded", reply)
	require(objects(result["jobs"])[0]["wav_exported"] == true && !bytes.Contains(serialized, []byte(folder)), reply)
	require(len(updates) > 0 && integer(updates[0]["progress"]) == 0 &&
		integer(updates[len(updates)-1]["progress"]) == 1, updates)
}

func checkStemCancel(s suite, legacy, folder string) {
	source := filepath.Join(folder, "stem-cancel.aup3")
	const count = 12
	offsets := make([][]float64, count)
	paths := make([]string, count)
	stems := make([]object, count)
	for i := range offsets {
		offsets[i] = []float64{0}
		paths[i] = filepath.Join(folder, fmt.Sprintf("cancel-%d.wav", i))
		stems[i] = object{"track": i, "output_wav": paths[i]}
	}
	addClipTracks(legacy, source, offsets)
	batch, err := json.Marshal(object{"input": source, "workers": 1, "stems": stems})
	require(err == nil, err)
	manifestPath := filepath.Join(folder, "stem-cancel.json")
	writeFile(manifestPath, batch)

	cmd := exec.Command(s.cli, "stems", manifestPath)
	var stdout, stderr bytes.Buffer
	cmd.Env, cmd.Stdout, cmd.Stderr = s.env, &stdout, &stderr
	must(cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	ticker := time.NewTicker(2 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(90 * time.Second)
	defer deadline.Stop()
	waiting := true
	for !exists(paths[0]) && waiting {
		select {
		case <-ticker.C:
		case err = <-done:
			waiting = false
		case <-deadline.C:
			_ = cmd.Process.Kill()
			<-done
			require(false, "first stem was not published after 90 seconds", stderr.String())
		}
	}

	if waiting {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		termination := time.NewTimer(30 * time.Second)
		defer termination.Stop()
		select {
		case err = <-done:
		case <-termination.C:
			_ = cmd.Process.Kill()
			<-done
			require(false, "stem process did not stop after SIGTERM", stderr.String())
		}
	}
	var result object
	decodeError := json.Unmarshal(stdout.Bytes(), &result)
	exit, ok := err.(*exec.ExitError)
	require(decodeError == nil && ok && exit.ExitCode() == 1 && result["status"] == "partial",
		"stem cancellation result", err, decodeError, stdout.String(), stderr.String())
	require(exists(paths[0]) && !exists(paths[len(paths)-1]), result)
	jobs := objects(result["jobs"])
	require(len(jobs) == len(paths), result)
	for i, job := range jobs {
		if exists(paths[i]) {
			require(job["status"] == "succeeded" && equal(job["published"], object{"wav": paths[i]}), job)
		} else {
			require(job["status"] == "canceled" && len(obj(job["published"])) == 0, job)
		}
	}
	temporary, err := filepath.Glob(filepath.Join(folder, ".audacity-project-*"))
	require(err == nil && len(temporary) == 0, "unexpected stem temporary files after cancel", err, temporary)
}
