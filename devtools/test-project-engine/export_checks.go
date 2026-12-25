package main

import (
	"bytes"
	"path/filepath"

	"github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
)

func checkConfigurableExport(s suite, source, folder string) {
	output := filepath.Join(folder, "configured-mix.wav")
	settings := object{
		"sample_rate": 16000, "channels": 2, "encoding": "pcm24",
		"start_seconds": 0.05, "end_seconds": 0.15, "tags": object{"title": "Selected mix"},
	}
	job := object{"input": source, "output_wav": output, "export": settings}
	batch := object{"jobs": []object{job}}
	expected := object{"frames": 1600, "channels": 2, "sample_rate": 16000, "encoding": "pcm24"}

	checked := s.cliJSON([]string{"projects", "-"}, testworkflow.CLIOptions{
		Input: jsonText(object{"jobs": []object{job}, "dry_run": true}),
	})
	require(equal(objects(checked["jobs"])[0]["export"], expected) && !exists(output), checked)

	reply := s.mcp(batch)[0]
	require(reply["status"] == "succeeded" && equal(reply["export"], expected), reply)

	wav := readWAV(output)
	require(wav.channels == 2 && wav.rate == 16000 && wav.sampleBytes == 3 && len(wav.data) == 1600*6,
		"unexpected configured WAV format", output)
	anySignal := false
	for i := 0; i < len(wav.data); i += 6 {
		left, right := wav.data[i:i+3], wav.data[i+3:i+6]
		require(bytes.Equal(left, right), "configured mono source differs between channels at frame", i/6)
		anySignal = anySignal || left[0] != 0 || left[1] != 0 || left[2] != 0
	}
	require(anySignal, "configured export was silent", output)
	require(bytes.Contains(readFile(output), []byte("INAM\x0d\x00\x00\x00Selected mix\x00")), "configured title missing", output)

	floating := filepath.Join(folder, "configured-float.wav")
	job["output_wav"], settings["encoding"], expected["encoding"] = floating, "float32", "float32"
	actual := s.cliJSON([]string{"projects", "-"}, testworkflow.CLIOptions{Input: jsonText(batch)})
	require(equal(objects(actual["jobs"])[0]["export"], expected), actual)
	probe := s.cliJSON([]string{"probe", floating}, testworkflow.CLIOptions{})
	require(probe["encoding"] == "ieee_float" && integer(probe["bit_depth"]) == 32, probe)
}
