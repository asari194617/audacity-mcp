package audio

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/asari194617/audacity-tools/internal/filescope"
)

func TestProbeWAVFormats(t *testing.T) {
	for _, tc := range []struct {
		name        string
		format      uint16
		channels    uint16
		sampleRate  uint32
		bitDepth    uint16
		extensible  bool
		channelMask uint32
		encoding    string
		layout      []string
	}{
		{name: "mono PCM", format: 1, channels: 1, sampleRate: 8000, bitDepth: 16, encoding: "pcm"},
		{name: "stereo float", format: 3, channels: 2, sampleRate: 44100, bitDepth: 32, encoding: "ieee_float"},
		{
			name: "surround PCM", format: 1, channels: 6, sampleRate: 48000, bitDepth: 24,
			extensible: true, channelMask: 0x60f, encoding: "pcm",
			layout: []string{"front_left", "front_right", "front_center", "low_frequency", "side_left", "side_right"},
		},
		{
			name: "unspecified layout", format: 1, channels: 3, sampleRate: 48000, bitDepth: 16,
			extensible: true, encoding: "pcm",
		},
		{
			name: "unknown speaker bit", format: 1, channels: 2, sampleRate: 48000, bitDepth: 16,
			extensible: true, channelMask: 0x40001, encoding: "pcm",
		},
		{
			name: "incomplete layout", format: 1, channels: 2, sampleRate: 48000, bitDepth: 16,
			extensible: true, channelMask: 0x4, encoding: "pcm",
		},
		{name: "unsupported encoding", format: 6, channels: 1, sampleRate: 8000, bitDepth: 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const frames = 240
			path := filepath.Join(t.TempDir(), "source.wav")
			data := probeFixture(tc.format, tc.channels, tc.sampleRate, tc.bitDepth, frames, tc.extensible, tc.channelMask)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			got, err := NewEngine().ProbeWAV(t.Context(), path)
			if tc.encoding == "" {
				if err == nil || !strings.Contains(err.Error(), "unsupported WAVE encoding (format 6, 8 bits)") {
					t.Fatalf("ProbeWAV error = %v", err)
				}
				return
			}
			want := WAVInfo{
				Frames: frames, DurationSeconds: frames / float64(tc.sampleRate),
				SampleRate: int(tc.sampleRate), Channels: int(tc.channels),
				Encoding: tc.encoding, BitDepth: int(tc.bitDepth),
				ChannelMask: tc.channelMask, ChannelLayout: tc.layout,
			}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("ProbeWAV = %+v, %v; want %+v", got, err, want)
			}
		})
	}
}

func TestProbeWAVUsesFilesystemScope(t *testing.T) {
	read, outside := t.TempDir(), t.TempDir()
	source := filepath.Join(read, "source.wav")
	external := filepath.Join(outside, "external.wav")
	makeWave(t, source, 8000, 1, []float32{.25})
	makeWave(t, external, 8000, 1, []float32{.5})
	alias := filepath.Join(read, "alias.wav")
	if err := os.Symlink(external, alias); err != nil {
		t.Fatal(err)
	}
	policy, err := filescope.New([]string{read}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()

	engine := NewEngineWithScope(policy)
	if info, err := engine.ProbeWAV(t.Context(), source); err != nil || info.Frames != 1 {
		t.Fatalf("probe inside the read root = %+v, %v", info, err)
	}
	for _, path := range []string{external, alias} {
		if _, err := engine.ProbeWAV(t.Context(), path); err == nil || strings.Contains(err.Error(), path) {
			t.Fatalf("expected a scoped error without the input path, got %v", err)
		}
	}
}

func TestProbeWAVCanBeCanceledWhileWaitingForSlot(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source.wav")
	makeWave(t, source, 8000, 1, []float32{.25})
	engine := NewEngine()
	engine.slots = make(chan struct{}, 1)
	engine.slots <- struct{}{}
	defer func() { <-engine.slots }()

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := engine.ProbeWAV(ctx, source); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked probe returned %v, want context.DeadlineExceeded", err)
	}
}

func probeFixture(format, channels uint16, rate uint32, depth uint16, frames int, extensible bool, mask uint32) []byte {
	formatSize := 16
	formatTag := format
	if extensible {
		formatSize = 40
		formatTag = 0xfffe
	}
	blockSize := channels * (depth / 8)
	dataStart := 20 + formatSize + 8
	data := make([]byte, dataStart+frames*int(blockSize))
	copy(data, "RIFF")
	le.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	le.PutUint32(data[16:], uint32(formatSize))
	le.PutUint16(data[20:], formatTag)
	le.PutUint16(data[22:], channels)
	le.PutUint32(data[24:], rate)
	le.PutUint32(data[28:], rate*uint32(blockSize))
	le.PutUint16(data[32:], blockSize)
	le.PutUint16(data[34:], depth)
	if extensible {
		le.PutUint16(data[36:], 22)
		le.PutUint16(data[38:], depth)
		le.PutUint32(data[40:], mask)
		le.PutUint16(data[44:], format)
		copy(data[48:], "\x00\x00\x10\x00\x80\x00\x00\xaa\x00\x38\x9b\x71")
	}
	copy(data[dataStart-8:], "data")
	le.PutUint32(data[dataStart-4:], uint32(len(data)-dataStart))
	if format == 3 {
		// The batch decoder rejects a non-finite sample; the probe skips samples.
		le.PutUint32(data[dataStart:], 0x7fc00000)
	}
	return data
}
