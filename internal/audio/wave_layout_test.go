package audio

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestBatchPreservesWaveSpeakerLayout(t *testing.T) {
	for _, tc := range []struct {
		name           string
		channels       int
		inputMask      *uint32
		wantExtensible bool
		wantMask       uint32
	}{
		{"5.1 with back speakers", 6, ptr(uint32(0x3f)), true, 0x3f},
		{"5.1 with side speakers", 6, ptr(uint32(0x60f)), true, 0x60f},
		{"classic mono", 1, nil, false, 0},
		{"classic stereo", 2, nil, false, 0},
		{"explicit stereo", 2, ptr(uint32(0x30)), true, 0x30},
		{"unspecified extensible stereo", 2, ptr(uint32(0)), true, 0},
		{"classic multichannel", 6, nil, true, 0},
		{"incomplete mask", 6, ptr(uint32(0x1f)), true, 0},
		{"reserved speaker bit", 6, ptr(uint32(0x4001f)), true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			input, output := filepath.Join(dir, "input.wav"), filepath.Join(dir, "output.wav")
			const rate = 48000
			frames := tc.channels
			writePCM16ImpulseFixture(t, input, rate, tc.channels, tc.inputMask)

			result, err := NewEngine().Run(t.Context(), Batch{Jobs: []Job{{Input: input, Output: output}}})
			if err != nil || result.Failed() {
				t.Fatalf("render failed: %v %+v", err, result)
			}

			data, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			formatSize, formatTag := 16, uint16(3)
			if tc.wantExtensible {
				formatSize, formatTag = 40, 0xfffe
			}
			trailerOffset := 20 + formatSize
			audioOffset := trailerOffset + 20
			audioSize := frames * tc.channels * 4
			if len(data) != audioOffset+audioSize {
				t.Fatalf("file length = %d, want %d", len(data), audioOffset+audioSize)
			}
			if string(data[:4]) != "RIFF" || int(le.Uint32(data[4:8])) != len(data)-8 ||
				string(data[8:16]) != "WAVEfmt " || int(le.Uint32(data[16:20])) != formatSize ||
				le.Uint16(data[20:22]) != formatTag || int(le.Uint16(data[22:24])) != tc.channels ||
				le.Uint32(data[24:28]) != rate || int(le.Uint32(data[28:32])) != rate*tc.channels*4 ||
				int(le.Uint16(data[32:34])) != tc.channels*4 || le.Uint16(data[34:36]) != 32 {
				t.Fatalf("unexpected RIFF and fmt headers: %x", data[:trailerOffset])
			}
			if tc.wantExtensible {
				floatGUID := []byte{3, 0, 0, 0, 0, 0, 0x10, 0, 0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71}
				if le.Uint16(data[36:38]) != 22 || le.Uint16(data[38:40]) != 32 ||
					le.Uint32(data[40:44]) != tc.wantMask || !bytes.Equal(data[44:60], floatGUID) {
					t.Fatalf("unexpected fmt extension: %x, want IEEE float with mask %#x", data[36:60], tc.wantMask)
				}
			}
			trailer := data[trailerOffset:audioOffset]
			if string(trailer[:4]) != "fact" || le.Uint32(trailer[4:8]) != 4 ||
				int(le.Uint32(trailer[8:12])) != frames || string(trailer[12:16]) != "data" ||
				int(le.Uint32(trailer[16:20])) != audioSize {
				t.Fatalf("unexpected fact or data header: %x", trailer)
			}
			for frame := range frames {
				for channel := range tc.channels {
					offset := audioOffset + (frame*tc.channels+channel)*4
					got := math.Float32frombits(le.Uint32(data[offset:]))
					var want float32
					if frame == channel {
						want = float32(channel+1) / 16
					}
					if got != want {
						t.Errorf("frame %d channel %d = %g, want %g", frame, channel, got, want)
					}
				}
			}
		})
	}
}

func writePCM16ImpulseFixture(t *testing.T, path string, rate, channels int, mask *uint32) {
	t.Helper()
	formatSize := 16
	if mask != nil {
		formatSize = 40
	}
	dataOffset := 20 + formatSize
	sampleBytes := channels * channels * 2
	data := make([]byte, dataOffset+8+sampleBytes)
	copy(data[:4], "RIFF")
	le.PutUint32(data[4:8], uint32(len(data)-8))
	copy(data[8:16], "WAVEfmt ")
	le.PutUint32(data[16:20], uint32(formatSize))
	le.PutUint16(data[20:22], 1)
	le.PutUint16(data[22:24], uint16(channels))
	le.PutUint32(data[24:28], uint32(rate))
	le.PutUint32(data[28:32], uint32(rate*channels*2))
	le.PutUint16(data[32:34], uint16(channels*2))
	le.PutUint16(data[34:36], 16)
	if mask != nil {
		le.PutUint16(data[20:22], 0xfffe)
		le.PutUint16(data[36:38], 22)
		le.PutUint16(data[38:40], 16)
		le.PutUint32(data[40:44], *mask)
		copy(data[44:60], []byte{1, 0, 0, 0, 0, 0, 0x10, 0, 0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71})
	}
	copy(data[dataOffset:], "data")
	le.PutUint32(data[dataOffset+4:], uint32(sampleBytes))
	for channel := range channels {
		// Each channel has a distinct amplitude at a distinct frame.
		offset := dataOffset + 8 + (channel*channels+channel)*2
		le.PutUint16(data[offset:], uint16((channel+1)*2048))
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}
