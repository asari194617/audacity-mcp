package audio

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProbeAndRenderMonoPCM24Padding(t *testing.T) {
	for _, tc := range []struct {
		name   string
		frames int
		suffix string
	}{
		{"even frame count", 48000, ""},
		{"odd frame count without pad", 48001, ""},
		{"odd frame count with pad", 48001, "\x00"},
		{"pad before another chunk", 48001, "\x00JUNK\x00\x00\x00\x00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			input, output := filepath.Join(dir, "input.wav"), filepath.Join(dir, "output.wav")
			data := probeFixture(1, 1, 48000, 24, tc.frames, false, 0)
			data[len(data)-1] = 0x40 // Last sample is +0.5.
			data = append(data, tc.suffix...)
			le.PutUint32(data[4:], uint32(len(data)-8))
			if err := os.WriteFile(input, data, 0600); err != nil {
				t.Fatal(err)
			}

			engine := NewEngine()
			info, err := engine.ProbeWAV(t.Context(), input)
			if err != nil || info.Frames != int64(tc.frames) {
				t.Fatalf("probe = %+v, %v, want %d frames", info, err, tc.frames)
			}
			result, err := engine.Run(t.Context(), Batch{Jobs: []Job{{Input: input, Output: output}}})
			if err != nil || result.Failed() || result.Jobs[0].Frames != info.Frames {
				t.Fatalf("render = %+v, %v, want %d frames", result, err, tc.frames)
			}
			_, samples := readSamples(t, output)
			if len(samples) != tc.frames || samples[tc.frames-1] != 0.5 {
				t.Fatalf("expected %d mono samples ending in +0.5", tc.frames)
			}
		})
	}
}

func TestWaveRejectsMalformedChunkPadding(t *testing.T) {
	header := probeFixture(1, 1, 48000, 24, 0, false, 0)[:36]
	const sample = "data\x03\x00\x00\x00abc"
	for _, tc := range []struct {
		name, chunks, want string
	}{
		{"short odd payload", "data\x03\x00\x00\x00ab", "truncated WAVE chunk"},
		{"short even payload", "data\x06\x00\x00\x00abcde", "truncated WAVE chunk"},
		{"incomplete frame", "data\x05\x00\x00\x00abcde", "incomplete frame"},
		{"missing intermediate pad", sample + "JUNK\x00\x00\x00\x00", "truncated WAVE chunk header"},
		{"missing final metadata pad", sample + "\x00JUNK\x01\x00\x00\x00x", "truncated WAVE chunk"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := append(header, tc.chunks...)
			le.PutUint32(data[4:], uint32(len(data)-8))
			if _, err := readWave(bytes.NewReader(data), int64(len(data))); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("readWave error = %v, want %q", err, tc.want)
			}
		})
	}
}
