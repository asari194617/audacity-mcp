package audio

import (
	"context"
	"io"

	"github.com/asari194617/audacity-tools/internal/diagnostic"

	"github.com/asari194617/audacity-tools/internal/batchrun"
)

// WAVInfo describes a supported WAV file based on its headers.
type WAVInfo struct {
	Frames          int64    `json:"frames" jsonschema:"Number of sample frames."`
	DurationSeconds float64  `json:"duration_seconds" jsonschema:"WAV duration in seconds."`
	SampleRate      int      `json:"sample_rate" jsonschema:"Sample rate in Hz."`
	Channels        int      `json:"channels" jsonschema:"Number of channels."`
	Encoding        string   `json:"encoding" jsonschema:"Sample encoding, pcm or ieee_float."`
	BitDepth        int      `json:"bit_depth" jsonschema:"Bits per sample."`
	ChannelMask     uint32   `json:"channel_mask,omitempty" jsonschema:"Nonzero speaker mask declared by WAVE_FORMAT_EXTENSIBLE."`
	ChannelLayout   []string `json:"channel_layout,omitempty" jsonschema:"Speaker positions in interleaved channel order, when known."`
}

// ProbeWAV reads WAV headers without decoding samples or creating files.
func (e *Engine) ProbeWAV(ctx context.Context, path string) (WAVInfo, error) {
	return batchrun.WithSlot(ctx, e.slots, func(ctx context.Context) (WAVInfo, error) {
		probeCtx, cancel := context.WithTimeout(ctx, e.jobTimeout)
		defer cancel()
		file, w, err := e.openWAV(probeCtx, path)
		if err != nil {
			return WAVInfo{}, err
		}
		defer file.Close()
		encoding := "pcm"
		if w.format == waveFormatFloat {
			encoding = "ieee_float"
		}
		frames := w.frames()
		return WAVInfo{
			Frames:          frames,
			DurationSeconds: float64(frames) / float64(w.rate),
			SampleRate:      w.rate,
			Channels:        w.channels,
			Encoding:        encoding,
			BitDepth:        w.bits,
			ChannelMask:     w.channelMask,
			ChannelLayout:   w.speakerLayout(),
		}, nil
	})
}

func (w wave) speakerLayout() []string {
	if !w.hasValidChannelMask() {
		return nil
	}
	// WAVEFORMATEXTENSIBLE assigns speakers in increasing mask bit order.
	positions := [waveSpeakerCount]string{
		"front_left", "front_right", "front_center", "low_frequency",
		"back_left", "back_right", "front_left_of_center", "front_right_of_center",
		"back_center", "side_left", "side_right", "top_center",
		"top_front_left", "top_front_center", "top_front_right",
		"top_back_left", "top_back_center", "top_back_right",
	}
	layout := make([]string, 0, w.channels)
	for index, position := range positions {
		if w.channelMask&(1<<index) != 0 {
			layout = append(layout, position)
		}
	}
	return layout
}

// ValidateWAV checks the headers of a WAV opened through a caller's filesystem policy.
func ValidateWAV(ctx context.Context, file io.ReadSeeker, size int64) error {
	_, err := readWaveContext(ctx, file, size)
	if err != nil && ctx.Err() == nil {
		return diagnostic.Wrap("invalid or unsupported measurement WAV", err)
	}
	return err
}
