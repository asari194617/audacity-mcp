package projects

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/asari194617/audacity-tools/internal/batchrun"
	"github.com/asari194617/audacity-tools/internal/diagnostic"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

// stagedOutput keeps the worker path and its destination capability together.
// Its cleanup must run after publication, including when another output fails.
type stagedOutput struct {
	path  string
	scope *filescope.Output
	close func()
}

func prepareOutput(policy *filescope.Policy, scratch, destination, basename, checkAction string, sidecars ...string) (stagedOutput, error) {
	if policy == nil || destination == "" {
		return stageLocalOutput(scratch, destination, basename, sidecars...)
	}
	output, err := policy.OpenOutput(destination)
	if err != nil {
		return stagedOutput{}, err
	}
	if err := output.CheckNew(sidecars...); err != nil {
		output.Close()
		return stagedOutput{}, diagnostic.FileError(checkAction, err)
	}
	return stagedOutput{path: filepath.Join(scratch, basename), scope: output, close: output.Close}, nil
}

func stageLocalOutput(scratch, output, basename string, sidecars ...string) (stagedOutput, error) {
	if output == "" {
		return stagedOutput{path: filepath.Join(scratch, basename), close: func() {}}, nil
	}
	if err := filescope.CheckNewLocal(output, sidecars...); err != nil {
		return stagedOutput{}, diagnostic.FileError("stage project output", err)
	}
	dir, err := os.MkdirTemp(filepath.Dir(output), ".audacity-project-")
	if err != nil {
		return stagedOutput{}, diagnostic.FileError("create project staging directory", err)
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		os.RemoveAll(dir)
		return stagedOutput{}, diagnostic.FileError("resolve project staging path", err)
	}
	return stagedOutput{path: filepath.Join(absolute, basename), close: func() { os.RemoveAll(dir) }}, nil
}

func closedProject(path string) error {
	if pending, err := os.Stat(path + "-wal"); err == nil {
		if pending.Size() != 0 {
			return errors.New("Audacity did not checkpoint the saved project")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return diagnostic.FileError("check saved project journal", err)
	}
	return nil
}

func publishWorkerOutput(ctx context.Context, staged, destination string, output *filescope.Output, sidecars ...string) error {
	info, err := os.Lstat(staged)
	if err != nil {
		return diagnostic.FileError("check staged project output", err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("Audacity did not finish writing its output")
	}
	if output != nil {
		file, err := os.Open(staged)
		if err != nil {
			return diagnostic.FileError("open staged project output", err)
		}
		defer file.Close()
		if err := output.Publish(ctx, func(dst io.Writer) error {
			return copyWithContext(ctx, dst, file)
		}, sidecars...); err != nil {
			return diagnostic.FileError("publish scoped project output without overwriting", err)
		}
		return nil
	}
	// The no-overwrite link only protects the destination itself. SQLite may
	// also read companion files that appeared while the worker was running.
	if len(sidecars) != 0 {
		if err := filescope.CheckNewLocal(destination, sidecars...); err != nil {
			return diagnostic.FileError("recheck project output", err)
		}
	}
	if err := batchrun.PublishNewFile(ctx, staged, destination); err != nil {
		return diagnostic.FileError("publish project output without overwriting", err)
	}
	return nil
}

func publicationError(err error) error {
	if errors.Is(err, os.ErrExist) {
		return jobs.WithCode(jobs.OutputExists, err)
	}
	return jobs.WithCode(jobs.PublicationFailed, err)
}
