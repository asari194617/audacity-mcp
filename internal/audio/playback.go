package audio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"

	"github.com/asari194617/audacity-tools/internal/batchrun"
)

// MaxPlaybackPCMBytes bounds the decoded in-memory playback snapshot.
const MaxPlaybackPCMBytes = 64 << 20

// PlaybackSource holds immutable audio, independent of later source-file changes.
type PlaybackSource struct {
	format  wave
	samples []float32
}

func (s *PlaybackSource) Frames() int64 { return int64(len(s.samples) / s.format.channels) }
func (s *PlaybackSource) Rate() int     { return s.format.rate }
func (s *PlaybackSource) Channels() int { return s.format.channels }

// LoadPlaybackWAV uses the same scope and decoder as other WAV operations.
func (e *Engine) LoadPlaybackWAV(ctx context.Context, path string) (*PlaybackSource, error) {
	return batchrun.WithSlot(ctx, e.slots, func(ctx context.Context) (*PlaybackSource, error) {
		ctx, cancel := context.WithTimeout(ctx, e.jobTimeout)
		defer cancel()
		in, w, err := e.openWAV(ctx, path)
		if err != nil {
			return nil, err
		}
		defer in.Close()
		if w.channels > 2 {
			return nil, errors.New("headless playback supports mono and stereo WAV")
		}
		if w.frames() > MaxPlaybackPCMBytes/int64(4*w.channels) {
			return nil, errors.New("decoded playback audio exceeds the 64 MiB limit; render a shorter preview")
		}
		s := &PlaybackSource{format: w, samples: make([]float32, 0, w.frames()*int64(w.channels))}
		reader := io.NewSectionReader(in, w.dataOffset, w.dataSize)
		err = scanSamples(ctx, reader, w, func(_ wave, _ int64, block []float32) error {
			s.samples = append(s.samples, block...)
			return nil
		})
		if err != nil {
			return nil, err
		}
		return s, ctx.Err()
	})
}

// WAV generates a standalone WAV of the exact playback frame interval, allowing
// the native player to loop a selection without a polling timer.
func (s *PlaybackSource) WAV(ctx context.Context, first, last int64) ([]byte, error) {
	if first < 0 || last <= first || last > s.Frames() {
		return nil, errors.New("invalid playback frame interval")
	}
	var result bytes.Buffer
	result.Grow(int((last-first)*int64(4*s.Channels())) + 80)
	if err := writeWaveHeader(&result, s.format, last-first); err != nil {
		return nil, err
	}
	// Fill in bounded blocks so cancellation can interrupt encoding.
	data := make([]byte, scanBlockFrames*s.Channels()*4)
	for first < last {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := min(last, first+scanBlockFrames)
		samples := s.samples[first*int64(s.Channels()) : end*int64(s.Channels())]
		for i, sample := range samples {
			le.PutUint32(data[4*i:], math.Float32bits(sample))
		}
		result.Write(data[:4*len(samples)])
		first = end
	}
	return result.Bytes(), ctx.Err()
}

// CopyPlaybackFrames writes an exact interleaved range into the caller's PCM32
// storage. It keeps the playback snapshot immutable.
func (s *PlaybackSource) CopyPlaybackFrames(dst []float32, first, last int64) {
	channels := int64(s.Channels())
	copy(dst, s.samples[first*channels:last*channels])
}
