package audio

import (
	"context"
	"errors"
	"io"
	"math"

	"github.com/asari194617/audacity-mcp/internal/progress"
)

type wavClip struct {
	source        io.ReaderAt
	format        wave
	start, frames int64
	effects       []Effect
}

func (c wavClip) render(ctx context.Context, out io.Writer, settings *Normalization) (*NormalizationResult, error) {
	if err := writeWaveHeader(out, c.format, c.frames); err != nil {
		return nil, err
	}
	var norm *normalizer
	startPercent := 0
	if settings != nil {
		meter := settings.meter(c.format)
		err := c.process(ctx, 0, 50, func(block []float32) error {
			meter.add(block)
			return nil
		})
		if err != nil {
			return nil, err
		}
		norm, err = settings.plan(c.format, meter.result())
		if err != nil {
			return nil, err
		}
		startPercent = 50
	}

	written := make([]byte, scanBlockFrames*c.format.channels*4)
	err := c.process(ctx, startPercent, 100, func(block []float32) error {
		if norm != nil {
			if err := norm.apply(block); err != nil {
				return err
			}
		}
		for index, value := range block {
			le.PutUint32(written[index*4:], math.Float32bits(value))
		}
		_, err := out.Write(written[:len(block)*4])
		return err
	})
	if err != nil {
		return nil, err
	}
	return norm.result(), nil
}

// Start each pass at the same trim boundary with fresh filter state. Both
// passes read the same open file and keep only a block of audio in memory.
func (c wavClip) process(ctx context.Context, from, to int, consume func([]float32) error) error {
	w := c.format
	chain, err := buildEffectChain(ctx, c.effects, w, c.frames)
	if err != nil {
		return err
	}
	defer closeEffectChain(chain)
	w.dataOffset += c.start * int64(w.frameBytes())
	w.dataSize = c.frames * int64(w.frameBytes())
	in := io.NewSectionReader(c.source, w.dataOffset, w.dataSize)
	report := progress.Enabled(ctx)
	lastPercent := from
	return scanSamples(ctx, in, w, func(_ wave, offset int64, block []float32) error {
		for _, step := range chain {
			step.apply(block, offset)
		}
		for _, value := range block {
			if !finite(float64(value)) {
				return errors.New("effects produced a non-finite sample")
			}
		}
		if err := consume(block); err != nil {
			return err
		}
		if report {
			done := offset + int64(len(block)/w.channels)
			percent := from + int(done*int64(to-from)/c.frames)
			if percent > lastPercent {
				progress.Report(ctx, progress.RenderingWAV, percent)
				lastPercent = percent
			}
		}
		return nil
	})
}
