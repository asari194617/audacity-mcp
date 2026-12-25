package command

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
)

func TestDetectSilenceCLI(t *testing.T) {
	app := App{Audio: audio.NewEngine()}
	var out, diagnostics bytes.Buffer
	args := []string{"detect-silence", "--threshold-dbfs", "-60", "--min-duration-seconds", "0.00001", "../../testdata/wavs/stereo-pcm16.wav"}
	if code := app.Run(t.Context(), args, nil, &out, &diagnostics); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, &diagnostics)
	}
	var got audio.SilenceResult
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := audio.SilenceResult{
		Frames: 2, SampleRate: 22050, ThresholdDBFS: -60, MinDurationSeconds: 0.00001,
		TotalIntervals: 1, Intervals: []audio.SilenceInterval{{EndFrame: 1, EndSeconds: 1.0 / 22050}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("detect-silence = %+v, want %+v", got, want)
	}
}

func TestDetectSilenceCLIArguments(t *testing.T) {
	app := App{Audio: audio.NewEngine()}
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{nil, 2, "requires one audio path"},
		{[]string{"one.wav", "two.wav"}, 2, "requires one audio path"},
		{[]string{"--help"}, 0, "-threshold-dbfs"},
		{[]string{"--unknown"}, 2, "not defined"},
		{[]string{"--min-duration-seconds", "0", "one.wav"}, 2, "min_duration_seconds"},
		{[]string{"--threshold-dbfs", "NaN", "one.wav"}, 2, "threshold_dbfs"},
		{[]string{"missing.wav"}, 1, "WAV input"},
	} {
		var out, diagnostics bytes.Buffer
		code := app.Run(t.Context(), append([]string{"detect-silence"}, tc.args...), nil, &out, &diagnostics)
		if code != tc.code || out.Len() != 0 || !strings.Contains(diagnostics.String(), tc.want) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", tc.args, code, &out, &diagnostics)
		}
	}
}
