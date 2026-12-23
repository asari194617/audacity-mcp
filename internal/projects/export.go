package projects

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/codecs"
	"github.com/asari194617/audacity-tools/internal/diagnostic"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

// validateProjectExportSource requires a worker that advertises the native
// high-precision render path and describes the post-edit, pre-tail timeline.
func validateProjectExportSource(settings *audio.ExportSettings, destination string, result *JobResult) error {
	source := result.exportSource
	if source == nil || source.Encoding != audio.EncodingFloat32 {
		return jobs.WithCode(jobs.WorkerUnavailable, errors.New("the project worker does not support configurable WAV export; update the project worker"))
	}
	requested := settings
	encoding := audio.EncodingPCM16
	if codecs.IsCompressedOutput(destination) {
		settings = audio.IntermediateWAVSettings(settings)
		encoding = audio.EncodingFloat32
	}
	info, err := audio.PlanExport(source.SampleRate, source.Channels, source.Frames, settings, encoding)
	if err != nil {
		return jobs.WithCode(jobs.InvalidJob, err)
	}
	if err := audio.ValidateCodecDimensions(info, requested, destination); err != nil {
		return jobs.WithCode(jobs.InvalidJob, err)
	}
	info = info.ForDestination(destination)
	result.Export = &info
	return nil
}

// Re-encode the private high-precision mix next to the staged worker output.
// Both render and conversion must finish before either caller output is published.
func convertProjectWAV(ctx context.Context, path string, settings *audio.ExportSettings, destination string) (audio.ExportInfo, error) {
	probe, err := audio.NewEngine().ProbeWAV(ctx, path)
	if err != nil {
		return audio.ExportInfo{}, diagnostic.Wrap("invalid staged project mix", err)
	}
	if probe.Encoding != "ieee_float" || probe.BitDepth != 32 {
		return audio.ExportInfo{}, jobs.WithCode(jobs.WorkerFailed, errors.New("the project worker did not produce a float32 render"))
	}
	source, err := os.Open(path)
	if err != nil {
		return audio.ExportInfo{}, diagnostic.FileError("open staged project mix", err)
	}
	defer source.Close()
	dest, err := os.CreateTemp(filepath.Dir(path), "converted-*.wav")
	if err != nil {
		return audio.ExportInfo{}, diagnostic.FileError("stage configurable project export", err)
	}
	defer os.Remove(dest.Name())
	defer dest.Close()
	encoding := audio.EncodingPCM16
	if codecs.IsCompressedOutput(destination) {
		settings = audio.IntermediateWAVSettings(settings)
		encoding = audio.EncodingFloat32
	}
	info, err := audio.TransformWAV(ctx, source, dest, settings, encoding)
	if err != nil {
		return audio.ExportInfo{}, err
	}
	if err := dest.Close(); err != nil {
		return audio.ExportInfo{}, diagnostic.FileError("finish configurable project export", err)
	}
	if err := source.Close(); err != nil {
		return audio.ExportInfo{}, diagnostic.FileError("close staged project mix", err)
	}
	if err := os.Rename(dest.Name(), path); err != nil {
		return audio.ExportInfo{}, diagnostic.FileError("replace staged project mix", err)
	}
	return info, nil
}
