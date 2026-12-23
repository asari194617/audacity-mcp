package audio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"sort"
)

func writeExportHeader(out io.Writer, p exportPlan) error {
	w := p.output
	var metadata bytes.Buffer
	if len(p.tags) > 0 {
		metadata.WriteString("INFO")
		keys := make([]string, 0, len(p.tags))
		for tag := range p.tags {
			keys = append(keys, tag)
		}
		sort.Strings(keys)
		for _, tag := range keys {
			value := p.tags[tag]
			metadata.WriteString(wavTagIDs[tag])
			var size [4]byte
			le.PutUint32(size[:], uint32(len(value)+1))
			metadata.Write(size[:])
			metadata.WriteString(value)
			metadata.WriteByte(0)
			if (len(value)+1)%2 != 0 {
				metadata.WriteByte(0)
			}
		}
	}
	formatSize := 16
	if w.extensible || w.channels > 2 {
		formatSize = 40
	}
	var header bytes.Buffer
	header.WriteString("RIFF")
	header.Write(make([]byte, 4))
	header.WriteString("WAVEfmt ")
	var format [44]byte
	le.PutUint32(format[0:4], uint32(formatSize))
	le.PutUint16(format[4:6], uint16(w.format))
	le.PutUint16(format[6:8], uint16(w.channels))
	le.PutUint32(format[8:12], uint32(w.rate))
	le.PutUint32(format[12:16], uint32(w.rate*w.frameBytes()))
	le.PutUint16(format[16:18], uint16(w.frameBytes()))
	le.PutUint16(format[18:20], uint16(w.bits))
	if formatSize == 40 {
		le.PutUint16(format[4:6], waveFormatExtensible)
		le.PutUint16(format[20:22], 22)
		le.PutUint16(format[22:24], uint16(w.bits))
		if w.hasValidChannelMask() {
			le.PutUint32(format[24:28], w.channelMask)
		}
		le.PutUint32(format[28:32], uint32(w.format))
		copy(format[32:44], waveSubformatGUIDTail[:])
	}
	header.Write(format[:formatSize+4])
	writeSize := func(value int64) {
		var size [4]byte
		le.PutUint32(size[:], uint32(value))
		header.Write(size[:])
	}
	if w.format == waveFormatFloat {
		header.WriteString("fact")
		writeSize(4)
		writeSize(p.frames)
	}
	if metadata.Len() > 0 {
		header.WriteString("LIST")
		writeSize(int64(metadata.Len()))
		header.Write(metadata.Bytes())
	}
	dataSize := p.frames * int64(w.frameBytes())
	header.WriteString("data")
	writeSize(dataSize)
	total := int64(header.Len()-8) + dataSize + dataSize%2
	if total > math.MaxUint32 {
		return errors.New("output is too large for a RIFF/WAVE file")
	}
	le.PutUint32(header.Bytes()[4:8], uint32(total))
	_, err := out.Write(header.Bytes())
	return err
}

// exportWriter converts blocks from the render pass with bounded memory. The
// resampler retains only the next window plus one block of mapped input.
type exportWriter struct {
	out io.Writer
	p   exportPlan

	input    []float64
	base     int64
	received int64
	written  int64
	radius   int64
	cutoff   float64
	pending  []byte
	state    uint64
}

func newExportWriter(out io.Writer, p exportPlan) (*exportWriter, error) {
	if err := writeExportHeader(out, p); err != nil {
		return nil, err
	}
	writer := &exportWriter{out: out, p: p, state: 0x9e3779b97f4a7c15}
	if p.inputRate != p.output.rate {
		// Windowed sinc at the lower Nyquist rate avoids foldover on
		// downsampling. Keep a fixed number of lobes per cutoff period.
		writer.cutoff = min(1., float64(p.output.rate)/float64(p.inputRate))
		writer.radius = int64(math.Ceil(16 / writer.cutoff))
	}
	writer.pending = make([]byte, 0, scanBlockFrames*p.output.frameBytes())
	return writer, nil
}

func (w *exportWriter) add(ctx context.Context, block []float32) error {
	n := w.p.inputChannels
	ch := w.p.output.channels
	frames := len(block) / n
	for i := 0; i < frames; i++ {
		source := block[i*n : (i+1)*n]
		if w.p.matrix == nil {
			for _, value := range source {
				w.input = append(w.input, float64(value))
			}
		} else {
			for _, row := range w.p.matrix {
				value := 0.
				for c := range row {
					value += row[c] * float64(source[c])
				}
				w.input = append(w.input, value)
			}
		}
	}
	w.received += int64(frames)
	if w.radius == 0 {
		for i := 0; i < len(w.input); i += ch {
			if err := w.putFrame(w.input[i : i+ch]); err != nil {
				return err
			}
		}
		w.base = w.received
		w.input = w.input[:0]
		return ctx.Err()
	}
	return w.resample(ctx, false)
}

func sinc(x float64) float64 {
	if math.Abs(x) < 1e-12 {
		return 1
	}
	x *= math.Pi
	return math.Sin(x) / x
}

func (w *exportWriter) resample(ctx context.Context, finish bool) error {
	ch := w.p.output.channels
	ratio := float64(w.p.inputRate) / float64(w.p.output.rate)
	for w.written < w.p.frames {
		if w.written%256 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		position := float64(w.written) * ratio
		centre := int64(math.Floor(position))
		first, last := centre-w.radius+1, centre+w.radius
		if !finish && last >= w.received {
			break
		}
		var values [maxWaveChannels]float64
		var weights float64
		for i := first; i <= last; i++ {
			distance := position - float64(i)
			window := 0.5 + 0.5*math.Cos(math.Pi*distance/float64(w.radius))
			weight := w.cutoff * sinc(distance*w.cutoff) * window
			index := (min(w.received-1, max(0, i)) - w.base) * int64(ch)
			for c := 0; c < ch; c++ {
				values[c] += w.input[index+int64(c)] * weight
			}
			weights += weight
		}
		for c := range values[:ch] {
			values[c] /= weights
		}
		if err := w.putFrame(values[:ch]); err != nil {
			return err
		}
	}
	next := int64(math.Floor(float64(w.written)*ratio)) - w.radius + 1
	discard := min(w.received-w.base, max(0, next-w.base))
	offset := int(discard) * ch
	copy(w.input, w.input[offset:])
	w.input = w.input[:len(w.input)-offset]
	w.base += discard
	return nil
}

func (w *exportWriter) random() float64 {
	w.state ^= w.state << 13
	w.state ^= w.state >> 7
	w.state ^= w.state << 17
	return float64(w.state>>11) / (1 << 53)
}

func (w *exportWriter) putFrame(values []float64) error {
	for _, value := range values {
		if !finite(value) {
			return errors.New("export produced a non-finite sample")
		}
		var sample [4]byte
		if w.p.output.format == waveFormatFloat {
			v := float32(value)
			if !finite(float64(v)) {
				return errors.New("export exceeds float32 sample range")
			}
			le.PutUint32(sample[:], math.Float32bits(v))
		} else {
			scale := math.Ldexp(1, w.p.output.bits-1)
			value *= scale
			if w.p.dither {
				value += w.random() - w.random()
			}
			quantized := int64(math.Round(max(-scale, min(scale-1, value))))
			le.PutUint32(sample[:], uint32(quantized))
		}
		w.pending = append(w.pending, sample[:w.p.output.bits/8]...)
	}
	w.written++
	if len(w.pending) >= cap(w.pending) {
		return w.flush()
	}
	return nil
}

func (w *exportWriter) flush() error {
	_, err := w.out.Write(w.pending)
	w.pending = w.pending[:0]
	return err
}

func (w *exportWriter) finish(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.received != w.p.end-w.p.start {
		return errors.New("rendered frame count does not match the export plan")
	}
	if w.radius != 0 {
		if err := w.resample(ctx, true); err != nil {
			return err
		}
	}
	if w.written != w.p.frames {
		return errors.New("resampler did not produce the expected frame count")
	}
	if w.written*int64(w.p.output.frameBytes())%2 != 0 {
		w.pending = append(w.pending, 0)
	}
	return w.flush()
}
