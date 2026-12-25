package audio

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/asari194617/audacity-tools/internal/codecs"
	"github.com/asari194617/audacity-tools/internal/diagnostic"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

func isWAVOutput(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".wav")
}

func audioArtifact(path string) jobs.Artifacts {
	if path == "" {
		return jobs.Artifacts{}
	}
	if codecs.IsCompressedOutput(path) {
		return jobs.Artifacts{Audio: path}
	}
	return jobs.Artifacts{WAV: path}
}

// openAudio opens native WAV directly and decodes supported compressed input
// into private WAV scratch storage. The callback closes and removes temporary resources.
func (e *Engine) openAudio(ctx context.Context, path string) (*os.File, wave, func(), error) {
	if !codecs.IsCompressedInput(path) {
		file, w, err := e.openWAV(ctx, path)
		if err != nil {
			return nil, wave{}, nil, err
		}
		return file, w, func() { file.Close() }, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, wave{}, nil, err
	}
	input, _, err := e.policy.OpenInput(path)
	if err != nil {
		if e.policy == nil {
			err = diagnostic.FileError("inspect compressed audio input", err)
		}
		return nil, wave{}, nil, jobs.InputError(err)
	}
	defer input.Close()
	scratch, err := os.MkdirTemp("", "audacity-decode-")
	if err != nil {
		return nil, wave{}, nil, errors.New("cannot create private audio decode directory")
	}
	staged := filepath.Join(scratch, "decoded.wav")
	if err := codecs.Decode(ctx, input, path, staged); err != nil {
		os.RemoveAll(scratch)
		return nil, wave{}, nil, err
	}
	file, err := os.Open(staged)
	if err != nil {
		os.RemoveAll(scratch)
		return nil, wave{}, nil, errors.New("cannot open private decoded WAV")
	}
	closeInput := func() {
		file.Close()
		os.RemoveAll(scratch)
	}
	info, err := file.Stat()
	if err != nil {
		closeInput()
		return nil, wave{}, nil, errors.New("cannot inspect private decoded WAV")
	}
	w, err := readWaveContext(ctx, file, info.Size())
	if err != nil {
		closeInput()
		return nil, wave{}, nil, jobs.WithCode(jobs.Code("invalid_audio"), err)
	}
	return file, w, closeInput, nil
}

// A compressed output is encoded from the fully rendered private WAV. The
// existing publication helpers decide when and where a result is visible.
func audioOutputBuilder(ctx context.Context, filename string, settings *ExportSettings, build func(io.Writer) error) func(io.Writer) error {
	if !codecs.IsCompressedOutput(filename) {
		return build
	}
	return func(out io.Writer) error {
		file, err := os.CreateTemp("", "audacity-render-*.wav")
		if err != nil {
			return errors.New("cannot stage rendered WAV for encoding")
		}
		defer os.Remove(file.Name())
		defer file.Close()
		if err := build(file); err != nil {
			return err
		}
		return codecs.Encode(ctx, file, filename, out, settings.CodecOptions())
	}
}
