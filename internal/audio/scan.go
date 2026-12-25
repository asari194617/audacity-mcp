package audio

import (
	"context"
	"io"

	"github.com/asari194617/audacity-tools/internal/batchrun"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

// scanAudio visits blocks of interleaved samples, reusing the buffer after
// each call. Offsets count complete frames from the start of the data.
func (e *Engine) scanAudio(ctx context.Context, path string, visit func(w wave, offset int64, samples []float64) error) error {
	_, err := batchrun.WithSlot(ctx, e.slots, func(ctx context.Context) (struct{}, error) {
		ctx, cancel := context.WithTimeout(ctx, e.jobTimeout)
		defer cancel()
		file, w, closeInput, err := e.openAudio(ctx, path)
		if err != nil {
			return struct{}{}, err
		}
		defer closeInput()
		data := io.NewSectionReader(file, w.dataOffset, w.dataSize)
		return struct{}{}, scanSamples(ctx, data, w, visit)
	})
	return err
}

const scanBlockFrames = 4096

func scanSamples[T float32 | float64](ctx context.Context, in io.Reader, w wave, visit func(w wave, offset int64, samples []T) error) error {
	raw := make([]byte, scanBlockFrames*w.frameBytes())
	samples := make([]T, scanBlockFrames*w.channels)
	for offset := int64(0); offset < w.frames(); offset += scanBlockFrames {
		if err := ctx.Err(); err != nil {
			return err
		}
		frames := int(min(scanBlockFrames, w.frames()-offset))
		input := raw[:frames*w.frameBytes()]
		block := samples[:frames*w.channels]
		if _, err := io.ReadFull(in, input); err != nil {
			return jobs.WithCode(jobs.InputUnreadable, wavReadWriteError(err))
		}
		if err := decodeSamples(input, block, w); err != nil {
			return jobs.WithCode(jobs.InvalidWAV, err)
		}
		if err := visit(w, offset, block); err != nil {
			return err
		}
	}
	return ctx.Err()
}
