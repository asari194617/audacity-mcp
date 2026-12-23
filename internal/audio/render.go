package audio

import (
	"context"
	"errors"
	"io"
	"math"

	"github.com/asari194617/audacity-tools/internal/progress"
)

type wavClip struct {
	source        io.ReaderAt
	format        wave
	start, frames int64
	effects       []Effect
}

func (c wavClip) render(ctx context.Context, out io.Writer, start, end int64, settings *Normalization, export *exportPlan) (*NormalizationResult, error) {
	var writer *exportWriter
	if export != nil {
		var err error
		writer, err = newExportWriter(out, *export)
		if err != nil {
			return nil, err
		}
		start, end = export.start, export.end
	} else if err := writeWaveHeader(out, c.format, end-start); err != nil {
		return nil, err
	}
	var norm *normalizer
	startPercent := 0
	if settings != nil {
		meter := settings.meter(c.format)
		err := c.process(ctx, 0, c.frames, 0, 50, func(block []float32) error {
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
	err := c.process(ctx, start, end, startPercent, 100, func(block []float32) error {
		if norm != nil {
			if err := norm.apply(block); err != nil {
				return err
			}
		}
		if writer != nil {
			return writer.add(ctx, block)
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
	if writer != nil {
		if err := writer.finish(ctx); err != nil {
			return nil, err
		}
	}
	return norm.result(), nil
}

// Start each pass at the same trim boundary with fresh filter state. Both
// passes read the same open file and keep only a block of audio in memory.
func (c wavClip) process(ctx context.Context, start, end int64, from, to int, consume func([]float32) error) error {
	w := c.format
	chain, err := buildEffectChain(ctx, c.effects, w, c.frames)
	if err != nil {
		return err
	}
	defer closeEffectChain(chain)
	for _, step := range chain {
		if step.prepare != nil {
			if err := step.prepare(ctx, c); err != nil {
				return err
			}
		}
	}
	w.dataOffset += c.start * int64(w.frameBytes())
	w.dataSize = end * int64(w.frameBytes())
	in := io.NewSectionReader(c.source, w.dataOffset, w.dataSize)
	report := progress.Enabled(ctx)
	lastPercent := from
	return scanSamples(ctx, in, w, func(_ wave, offset int64, block []float32) error {
		for _, step := range chain {
			step.apply(block, offset)
		}
		// Process the prefix for filter history. Only the selected frames
		// contribute to the output and its achieved level.
		count := int64(len(block) / w.channels)
		skip := min(count, max(0, start-offset))
		block = block[skip*int64(w.channels):]
		for _, value := range block {
			if !finite(float64(value)) {
				return errors.New("effects produced a non-finite sample")
			}
		}
		if len(block) > 0 {
			if err := consume(block); err != nil {
				return err
			}
		}
		if report {
			done := offset + count
			percent := from + int(done*int64(to-from)/end)
			if percent > lastPercent {
				progress.Report(ctx, progress.RenderingWAV, percent)
				lastPercent = percent
			}
		}
		return nil
	})
}
