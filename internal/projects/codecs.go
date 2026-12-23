package projects

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/asari194617/audacity-tools/internal/codecs"
)

// The legacy output_wav field remains WAV-only. Compressed output uses a
// separate field and the same project mix and publication semantics.
func (job Job) audioDestination() string {
	if job.OutputAudio != "" {
		return job.OutputAudio
	}
	return job.OutputWAV
}

// Convert a worker's private WAV into an output staged on the same filesystem.
// Finish encoding before publishing any of the job's requested artifacts.
func encodeProjectAudio(ctx context.Context, wavPath, destination string, options codecs.EncodeOptions) (string, error) {
	input, err := os.Open(wavPath)
	if err != nil {
		return "", errors.New("cannot open the private project WAV for encoding")
	}
	defer input.Close()
	encodedPath := filepath.Join(filepath.Dir(wavPath), "encoded"+strings.ToLower(filepath.Ext(destination)))
	output, err := os.OpenFile(encodedPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", errors.New("cannot stage compressed project audio")
	}
	err = codecs.Encode(ctx, input, destination, output, options)
	closeErr := output.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", errors.New("cannot finish staging compressed project audio")
	}
	return encodedPath, nil
}
