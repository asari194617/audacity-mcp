package audio

import (
	"context"
	"errors"
	"math/bits"
	"os"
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
	if err := ctx.Err(); err != nil {
		return WAVInfo{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return WAVInfo{}, err
	}
	if !info.Mode().IsRegular() {
		return WAVInfo{}, errors.New("input must be a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return WAVInfo{}, err
	}
	defer file.Close()

	w, err := readWave(file, info.Size())
	if err != nil {
		return WAVInfo{}, err
	}
	encoding := "pcm"
	if w.format == 3 {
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
}

func (w wave) speakerLayout() []string {
	// WAVEFORMATEXTENSIBLE assigns speakers in increasing mask bit order.
	positions := [...]string{
		"front_left", "front_right", "front_center", "low_frequency",
		"back_left", "back_right", "front_left_of_center", "front_right_of_center",
		"back_center", "side_left", "side_right", "top_center",
		"top_front_left", "top_front_center", "top_front_right",
		"top_back_left", "top_back_center", "top_back_right",
	}
	if w.channelMask>>len(positions) != 0 || bits.OnesCount32(w.channelMask) != w.channels {
		return nil
	}
	layout := make([]string, 0, w.channels)
	for index, position := range positions {
		if w.channelMask&(1<<index) != 0 {
			layout = append(layout, position)
		}
	}
	return layout
}
