package audio

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/timeline"
)

func TestOrderedRangeEdits(t *testing.T) {
	dir := t.TempDir()
	input, output := filepath.Join(dir, "source.wav"), filepath.Join(dir, "edit.wav")
	const rate = 8000
	// Distinct packed stereo frames expose any channel misalignment.
	var original []float32
	for i := 1; i <= 8; i++ {
		original = append(original, float32(i)/16, -float32(i)/16)
	}
	makeWave(t, input, rate, 2, original)
	sec := func(frames float64) *float64 { return ptr(frames / rate) }
	job := Job{Input: input, Output: output, StartSeconds: sec(1),
		RangeEdits: []timeline.Edit{
			{Type: timeline.Delete, StartSeconds: sec(1.4), EndSeconds: sec(3.4)},                       // 2,5,6,7,8
			{Type: timeline.Silence, StartSeconds: sec(2), EndSeconds: sec(3)},                          // 2,5,0,7,8
			{Type: timeline.InsertSilence, AtSeconds: sec(1), DurationSeconds: sec(1)},                  // 2,0,5,0,7,8
			{Type: timeline.CopyFromRange, StartSeconds: sec(2), EndSeconds: sec(4), AtSeconds: sec(6)}, // 2,0,5,0,7,8,5,0
			{Type: timeline.CutAndPaste, StartSeconds: sec(4), EndSeconds: sec(6), AtSeconds: sec(0)},   // 7,8,2,0,5,0,5,0
			{Type: timeline.SplitDelete, StartSeconds: sec(1), EndSeconds: sec(2)},                      // 7,0,2,0,5,0,5,0
		},
	}
	engine := NewEngine()
	dry, err := engine.Run(t.Context(), Batch{DryRun: true, Jobs: []Job{job}})
	if err != nil || dry.Status != jobs.Succeeded || dry.Jobs[0].Frames != 8 ||
		checkNamed(t, dry.Jobs[0].Checks, "range_edits").Status != "passed" {
		t.Fatal(dry, err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("dry run published output", err)
	}
	job.Effects = []Effect{{Type: "invert"}}
	job.Preview = &Preview{StartSeconds: sec(1), EndSeconds: sec(7)}
	render, err := engine.Run(t.Context(), Batch{Jobs: []Job{job}})
	if err != nil || render.Status != jobs.Succeeded || render.Jobs[0].Frames != 6 {
		t.Fatal(render, err)
	}
	_, samples := readSamples(t, output)
	var want []float32
	for _, frame := range []int{0, 2, 0, 5, 0, 5} {
		want = append(want, -float32(frame)/16, float32(frame)/16)
	}
	if !slices.Equal(samples, want) {
		t.Fatalf("edited stereo samples = %v, want %v", samples, want)
	}
	_, unchanged := readSamples(t, input)
	if !slices.Equal(unchanged, original) {
		t.Fatal("source changed")
	}
}

func TestInvalidRangePlansAndPublication(t *testing.T) {
	dir := t.TempDir()
	input, output := filepath.Join(dir, "in.wav"), filepath.Join(dir, "out.wav")
	makeWave(t, input, 8000, 1, []float32{.5, -.5, .5})
	const rate = 8000
	sec := func(frames float64) *float64 { return ptr(frames / rate) }
	invalid := [][]timeline.Edit{
		{{Type: timeline.Delete, StartSeconds: sec(0), EndSeconds: sec(3)}},
		{{Type: timeline.Delete, StartSeconds: sec(0), EndSeconds: sec(.49)}},
		{{Type: timeline.InsertSilence, AtSeconds: sec(4), DurationSeconds: sec(1)}},
		{{Type: timeline.CutAndPaste, StartSeconds: sec(0), EndSeconds: sec(2), AtSeconds: sec(2)}},
		{{Type: timeline.InsertSilence, AtSeconds: sec(0), DurationSeconds: ptr(math.Inf(1))}},
	}
	engine := NewEngine()
	for _, edits := range invalid {
		for _, dry := range []bool{false, true} {
			result, err := engine.Run(t.Context(), Batch{DryRun: dry, Jobs: []Job{{Input: input, Output: output, RangeEdits: edits}}})
			if err != nil || result.Jobs[0].ErrorCode != jobs.InvalidJob || result.Jobs[0].Published != (jobs.Artifacts{}) {
				t.Fatal(result, err)
			}
		}
	}
	valid := Job{Input: input, Output: output, RangeEdits: []timeline.Edit{{Type: timeline.InsertSilence, AtSeconds: sec(0), DurationSeconds: sec(1)}}}
	if err := os.WriteFile(output, []byte("occupied"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := engine.Run(t.Context(), Batch{Jobs: []Job{valid}})
	if err != nil || result.Jobs[0].ErrorCode != jobs.OutputExists {
		t.Fatal(result, err)
	}
	if raw, err := os.ReadFile(output); err != nil || string(raw) != "occupied" {
		t.Fatal(raw, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result, err = engine.Run(ctx, Batch{Jobs: []Job{valid}})
	if err != nil || result.Status != jobs.Canceled {
		t.Fatal(result, err)
	}
}
