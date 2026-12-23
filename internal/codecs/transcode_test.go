package codecs

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

func TestMissingCodec(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, format := range Discover(t.Context()) {
		if format.Encode || format.Decode || format.Reason != "ffmpeg_unavailable" || format.SetupHint == "" {
			t.Fatalf("unexpected format: %+v", format)
		}
	}
	if err := ValidateOutput(t.Context(), "out.flac"); jobs.NewOutcome(err).ErrorCode != "codec_unavailable" {
		t.Fatal(err)
	}
}

func TestSupportedCodecsRoundTrip(t *testing.T) {
	formats := Discover(t.Context())
	for _, format := range formats {
		if !(format.Encode && format.Decode) {
			t.Logf("skip unavailable %s", format.Name)
			continue
		}
		t.Run(format.Name, func(t *testing.T) {
			dir := t.TempDir()
			source, err := os.Open(makeTone(t, dir))
			if err != nil {
				t.Fatal(err)
			}
			defer source.Close()
			var encoded bytes.Buffer
			name := "out" + format.Extensions[0]
			if err := Encode(t.Context(), source, name, &encoded, EncodeOptions{}); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, name)
			if err := os.WriteFile(file, encoded.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			input, err := os.Open(file)
			if err != nil {
				t.Fatal(err)
			}
			defer input.Close()
			wav := filepath.Join(dir, "result.wav")
			if err := Decode(t.Context(), input, name, wav); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(wav)
			if err != nil || len(data) < 44 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
				t.Fatalf("invalid round trip: %d bytes, %v", len(data), err)
			}
		})
	}
}

func makeTone(t *testing.T, dir string) string {
	t.Helper()
	const rate, frames, channels = 48000, 12000, 2
	dataSize := frames * channels * 2
	data := make([]byte, 44+dataSize)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], channels)
	binary.LittleEndian.PutUint32(data[24:], rate)
	binary.LittleEndian.PutUint32(data[28:], rate*channels*2)
	binary.LittleEndian.PutUint16(data[32:], channels*2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], uint32(dataSize))
	for index := 0; index < frames; index++ {
		sample := int16(16000 * math.Sin(2*math.Pi*440*float64(index)/rate))
		binary.LittleEndian.PutUint16(data[44+index*4:], uint16(sample))
		binary.LittleEndian.PutUint16(data[46+index*4:], uint16(sample/2))
	}
	path := filepath.Join(dir, "tone.wav")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
