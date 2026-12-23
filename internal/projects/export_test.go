package projects

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/jobs"
)

func TestConfigurableExportWorker(t *testing.T) {
	separator := slices.Index(os.Args, "--")
	if separator < 0 {
		return
	}
	args := os.Args[separator+1:]
	if slices.Equal(args, []string{"--protocol-version"}) {
		fmt.Println("1")
		os.Exit(0)
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		t.Fatal(err)
	}
	var request workerRequest
	if err := json.Unmarshal(data, &request); err != nil {
		t.Fatal(err)
	}
	if request.StagedWAV != "" {
		if !request.FloatWave {
			t.Fatal("explicit export did not request float32")
		}
		var out bytes.Buffer
		out.WriteString("RIFF")
		binary.Write(&out, binary.LittleEndian, uint32(36+8*4))
		out.WriteString("WAVEfmt ")
		binary.Write(&out, binary.LittleEndian, uint32(16))
		binary.Write(&out, binary.LittleEndian, []uint16{3, 1})
		binary.Write(&out, binary.LittleEndian, []uint32{8000, 32000})
		binary.Write(&out, binary.LittleEndian, []uint16{4, 32})
		out.WriteString("data")
		binary.Write(&out, binary.LittleEndian, uint32(8*4))
		binary.Write(&out, binary.LittleEndian, []float32{.25, .25, .25, .25, .25, .25, .25, .25})
		if err := os.WriteFile(request.StagedWAV, out.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if request.SaveProject {
		if err := os.WriteFile(request.StagedProject, []byte("private edited project"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	response := workerResponse{
		SampleRate: 8000, Tracks: []workerTrack{{Index: 0, Channels: 1}},
		Eligibility: &Eligibility{SaveProject: OutputEligibility{Supported: true}, ExportWAV: OutputEligibility{Supported: true}},
	}
	if os.Getenv("EXPORT_TEST_LEGACY") == "" {
		response.ExportSource = &audio.ExportInfo{Frames: 8, Channels: 1, SampleRate: 8000, Encoding: audio.EncodingFloat32}
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(args[1], encoded, 0600); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}

func TestConfiguredProjectExport(t *testing.T) {
	dir := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	worker := filepath.Join(dir, "worker")
	command := "#!/bin/sh\nexec '" + strings.ReplaceAll(executable, "'", "'\"'\"'") + "' -test.run='^TestConfigurableExportWorker$' -- \"$@\"\n"
	if err := os.WriteFile(worker, []byte(command), 0700); err != nil {
		t.Fatal(err)
	}
	input, output, saved := filepath.Join(dir, "input.aup3"), filepath.Join(dir, "output.wav"), filepath.Join(dir, "output.aup4")
	if err := os.WriteFile(input, []byte("input project"), 0600); err != nil {
		t.Fatal(err)
	}
	start, end := 2./8000, 6./8000
	plan := Batch{Jobs: []Job{{Input: input, OutputProject: saved, OutputWAV: output, Export: &audio.ExportSettings{
		StartSeconds: &start, EndSeconds: &end, SampleRate: 16000, Channels: 2, Encoding: audio.EncodingPCM24,
	}}}}
	engine := NewEngine(worker)
	plan.DryRun = true
	result, err := engine.Run(t.Context(), plan)
	want := audio.ExportInfo{Frames: 8, Channels: 2, SampleRate: 16000, Encoding: audio.EncodingPCM24}
	if err != nil || result.Failed() || result.Jobs[0].Export == nil || *result.Jobs[0].Export != want ||
		dryRunCheck(t, result.Jobs[0], "export_format").Status != "passed" {
		t.Fatal(result, err)
	}
	for _, path := range []string{saved, output} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(path, err)
		}
	}
	plan.DryRun = false
	t.Setenv("EXPORT_TEST_LEGACY", "1")
	legacy, err := engine.Run(t.Context(), plan)
	if err != nil || !legacy.Failed() || legacy.Jobs[0].ErrorCode != jobs.WorkerUnavailable {
		t.Fatal(legacy, err)
	}
	for _, path := range []string{saved, output} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("legacy worker published output", path, err)
		}
	}
	t.Setenv("EXPORT_TEST_LEGACY", "")
	result, err = engine.Run(t.Context(), plan)
	if err != nil || result.Failed() || result.Jobs[0].Export == nil || *result.Jobs[0].Export != want {
		t.Fatal(result, err)
	}
	info, err := audio.NewEngine().ProbeWAV(t.Context(), output)
	if err != nil || info.Frames != 8 || info.Channels != 2 || info.SampleRate != 16000 || info.BitDepth != 24 {
		t.Fatal(info, err)
	}
	data, err := os.ReadFile(input)
	if err != nil || string(data) != "input project" {
		t.Fatal("input changed", err)
	}
}
