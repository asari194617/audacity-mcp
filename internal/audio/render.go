package audio

import (
	"context"
	"errors"
	"io"
	"math"

	"github.com/asari194617/audacity-mcp/internal/progress"
)

func render(ctx context.Context, in io.Reader, out io.Writer, w wave, frames int64, chain []stage) error {
	if err := writeWaveHeader(out, w, frames); err != nil {
		return err
	}
	const blockFrames = 4096
	raw := make([]byte, blockFrames*w.frameBytes())
	samples := make([]float32, blockFrames*w.channels)
	written := make([]byte, len(samples)*4)
	report := progress.Enabled(ctx)
	lastPercent := 0
	for offset := int64(0); offset < frames; {
		if err := ctx.Err(); err != nil {
			return err
		}
		count := int(min(blockFrames, frames-offset))
		input := raw[:count*w.frameBytes()]
		block := samples[:count*w.channels]
		if _, err := io.ReadFull(in, input); err != nil {
			return err
		}
		if err := decodeSamples(input, block, w); err != nil {
			return err
		}
		for _, step := range chain {
			step.apply(block, offset)
		}
		for index, value := range block {
			if !finite(float64(value)) {
				return errors.New("effects produced a non-finite sample")
			}
			le.PutUint32(written[index*4:], math.Float32bits(value))
		}
		if _, err := out.Write(written[:len(block)*4]); err != nil {
			return err
		}
		offset += int64(count)
		if report {
			percent := int(offset * 100 / frames)
			if percent > lastPercent {
				progress.Report(ctx, progress.RenderingWAV, percent)
				lastPercent = percent
			}
		}
	}
	return nil
}
