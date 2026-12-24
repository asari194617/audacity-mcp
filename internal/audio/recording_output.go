package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"path/filepath"
	"strings"

	"github.com/asari194617/audacity-tools/internal/filescope"
)

// RecordingOutput checks a new recording destination and pins it in a
// filesystem scope for the duration of capture. No file is created until
// Publish is called.
type RecordingOutput struct {
	path   string
	scoped *filescope.Output
}

func (e *Engine) PrepareRecordingOutput(path string) (*RecordingOutput, error) {
	if !strings.EqualFold(filepath.Ext(path), ".wav") {
		return nil, errors.New("recording output must be a new .wav path")
	}
	output := &RecordingOutput{path: path}
	if e.policy == nil {
		if err := e.policy.CheckDestination(path); err != nil {
			return nil, err
		}
		return output, nil
	}
	var err error
	output.scoped, err = e.policy.OpenOutput(path)
	if err != nil {
		return nil, err
	}
	if err := output.scoped.CheckNew(); err != nil {
		output.Close()
		return nil, err
	}
	return output, nil
}

func (o *RecordingOutput) Close() {
	if o.scoped != nil {
		o.scoped.Close()
	}
}

// Publish stores interleaved signed little-endian PCM16 samples without
// replacing an existing destination.
func (o *RecordingOutput) Publish(ctx context.Context, sampleRate, channels int, data []byte) error {
	if channels < 1 || channels > 2 || sampleRate < 1 || sampleRate > maxWaveSampleRate ||
		len(data) == 0 || len(data)%(2*channels) != 0 || uint64(len(data)) > (1<<32)-37 {
		return errors.New("invalid PCM16 recording")
	}
	build := func(w io.Writer) error {
		var header [44]byte
		copy(header[:], "RIFF")
		binary.LittleEndian.PutUint32(header[4:], uint32(36+len(data)))
		copy(header[8:], "WAVEfmt ")
		binary.LittleEndian.PutUint32(header[16:], 16)
		binary.LittleEndian.PutUint16(header[20:], 1)
		binary.LittleEndian.PutUint16(header[22:], uint16(channels))
		binary.LittleEndian.PutUint32(header[24:], uint32(sampleRate))
		binary.LittleEndian.PutUint32(header[28:], uint32(sampleRate*channels*2))
		binary.LittleEndian.PutUint16(header[32:], uint16(channels*2))
		binary.LittleEndian.PutUint16(header[34:], 16)
		copy(header[36:], "data")
		binary.LittleEndian.PutUint32(header[40:], uint32(len(data)))
		if _, err := w.Write(header[:]); err != nil {
			return err
		}
		for len(data) > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			size := min(len(data), 64<<10)
			if _, err := w.Write(data[:size]); err != nil {
				return err
			}
			data = data[size:]
		}
		return nil
	}
	if o.scoped != nil {
		return publishScopedWAV(ctx, o.scoped, build)
	}
	return publishWAV(ctx, o.path, build)
}
