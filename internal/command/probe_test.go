package command

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
)

func TestWAVProbeCLI(t *testing.T) {
	app := App{Audio: audio.NewEngine()}
	for _, args := range [][]string{{"probe"}, {"probe", "first.wav", "second.wav"}} {
		var out, diagnostics bytes.Buffer
		if code := app.Run(t.Context(), args, nil, &out, &diagnostics); code != 2 ||
			!strings.Contains(diagnostics.String(), "probe requires one WAV path") {
			t.Fatalf("probe arguments %v: exit %d, stdout %q, stderr %q", args, code, &out, &diagnostics)
		}
	}
	var out, diagnostics bytes.Buffer
	path := filepath.Join("..", "..", "testdata", "wavs", "stereo-pcm16.wav")
	if code := app.Run(t.Context(), []string{"probe", path}, nil, &out, &diagnostics); code != 0 {
		t.Fatalf("probe exited %d: %s", code, &diagnostics)
	}
	var info audio.WAVInfo
	if err := json.Unmarshal(out.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	want := audio.WAVInfo{Frames: 2, DurationSeconds: 2.0 / 22050, SampleRate: 22050, Channels: 2, Encoding: "pcm", BitDepth: 16}
	if !reflect.DeepEqual(info, want) {
		t.Fatalf("probe = %+v; want %+v", info, want)
	}
}
