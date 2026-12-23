package projects

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/asari194617/audacity-tools/internal/codecs"
	"github.com/asari194617/audacity-tools/internal/diagnostic"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

const (
	MinProjectRate = 1000
	MaxProjectRate = 768000
	MaxImports     = 128
	// Keep sample-snapped import positions exactly representable as integers.
	MaxImportStartSeconds = 1e9
)

const (
	invalidImportAudio jobs.Code = "invalid_import_audio"
	invalidImportTrack jobs.Code = "invalid_import_track"
	importOverlap      jobs.Code = "import_overlap"
)

type workerImport struct {
	Input        string  `json:"input"`
	Track        *int    `json:"track,omitempty"`
	StartSeconds float64 `json:"start_seconds"`
	Name         string  `json:"name"`
}

func validateImports(job Job) error {
	if len(job.Imports) > MaxImports || (len(job.Imports) > 0 && job.OutputProject == "" && job.audioDestination() == "") {
		return fmt.Errorf("up to %d imports are supported, and imports require an output path", MaxImports)
	}
	for _, spec := range job.Imports {
		if (!strings.EqualFold(filepath.Ext(spec.Input), ".wav") && !codecs.IsCompressedInput(spec.Input)) || strings.ContainsRune(spec.Input, '\x00') {
			return errors.New("each import requires a supported audio input path (.wav, .mp3, .flac, .ogg, .oga, .opus, .aac or .m4a)")
		}
		if spec.Track != nil && (*spec.Track < 0 || *spec.Track > math.MaxInt32) {
			return errors.New("import track must be a nonnegative audio track index")
		}
		if !between(&spec.StartSeconds, 0, MaxImportStartSeconds) {
			return errors.New("import start_seconds is outside the supported range")
		}
		if spec.Name != "" && (strings.TrimSpace(spec.Name) == "" || len(spec.Name) > MaxTrackNameBytes || strings.ContainsRune(spec.Name, '\x00')) {
			return errors.New("import name must be nonblank, NUL-free and at most 1024 bytes")
		}
	}
	return nil
}

// Copy through the authorized descriptor, even for unrestricted requests, so
// the worker never follows caller-controlled audio paths or sees their names.
func stageImport(ctx context.Context, policy *filescope.Policy, scratch string, index int, spec Import) (workerImport, error) {
	file, _, err := policy.OpenInput(spec.Input)
	if err != nil {
		return workerImport{}, jobs.InputError(err)
	}
	defer file.Close()
	path := filepath.Join(scratch, fmt.Sprintf("import-%d.wav", index))
	name := spec.Name
	if name == "" {
		name = strings.TrimSpace(strings.TrimSuffix(filepath.Base(spec.Input), filepath.Ext(spec.Input)))
		if name == "" || len(name) > MaxTrackNameBytes {
			name = fmt.Sprintf("Audio %d", index+1)
		}
	}
	staged := workerImport{Input: path, Track: spec.Track, StartSeconds: spec.StartSeconds, Name: name}
	if codecs.IsCompressedInput(spec.Input) {
		if err := codecs.Decode(ctx, file, spec.Input, path); err != nil {
			return workerImport{}, err
		}
		return staged, nil
	}
	dst, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return workerImport{}, diagnostic.FileError("create private audio import", err)
	}
	defer dst.Close()
	if err := copyWithContext(ctx, dst, file); err != nil {
		return workerImport{}, diagnostic.FileError("copy private audio import", err)
	}
	if err := dst.Close(); err != nil {
		return workerImport{}, diagnostic.FileError("close private audio import", err)
	}
	return staged, nil
}

func decodeWorkerImportError(data []byte, imports []workerImport) (*int, error) {
	var response struct {
		Error struct {
			Reason jobs.Code `json:"reason"`
			Index  *int      `json:"import_index"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &response) != nil || response.Error.Index == nil {
		return nil, nil
	}
	index := response.Error.Index
	if *index < 0 || *index >= len(imports) {
		return nil, nil
	}
	var message string
	switch response.Error.Reason {
	case invalidImportAudio:
		message = "import requires a readable, nonempty WAV with one or two audio channels and finite samples"
	case invalidImportTrack:
		message = "import target must be an existing audio track with the same channel count"
	case importOverlap:
		message = "import overlaps an existing clip on the selected track"
	default:
		return nil, nil
	}
	return index, jobs.WithCode(response.Error.Reason, errors.New(message))
}
