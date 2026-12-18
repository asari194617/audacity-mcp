package audio

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/asari194617/audacity-mcp/internal/batchrun"
	"github.com/asari194617/audacity-mcp/internal/diagnostic"
	"github.com/asari194617/audacity-mcp/internal/filescope"
	"github.com/asari194617/audacity-mcp/internal/jobs"
	"github.com/asari194617/audacity-mcp/internal/progress"
)

func publishWAV(ctx context.Context, path string, build func(io.Writer) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Avoid rendering for an occupied name. The final link still arbitrates
	// races with writers that arrive after this check.
	if _, err := os.Lstat(path); err == nil {
		return wavPublicationError(os.ErrExist)
	} else if !errors.Is(err, os.ErrNotExist) {
		return wavPublicationError(err)
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".audacity-mcp-*.wav")
	if err != nil {
		return wavPublicationError(err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := build(file); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return wavPublicationError(err)
	}
	progress.Report(ctx, progress.Publishing, 0)
	return wavPublicationError(batchrun.PublishNewFile(ctx, file.Name(), path))
}

func publishScopedWAV(ctx context.Context, output *filescope.Output, build func(io.Writer) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := output.CheckNew(); err != nil {
		return wavPublicationError(err)
	}
	var buildErr error
	err := output.PublishWithHook(ctx, func(out io.Writer) error {
		buildErr = build(out)
		return buildErr
	}, func() { progress.Report(ctx, progress.Publishing, 0) })
	if buildErr != nil {
		return buildErr
	}
	return wavPublicationError(err)
}

func wavPublicationError(err error) error {
	switch {
	case err == nil, errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, os.ErrExist):
		return jobs.WithCode(jobs.OutputExists, diagnostic.FileError("publish WAV output", err))
	default:
		return jobs.WithCode(jobs.PublicationFailed, diagnostic.FileError("publish WAV output", err))
	}
}
