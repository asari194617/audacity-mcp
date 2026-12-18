package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/asari194617/audacity-mcp/internal/headless"
	"github.com/asari194617/audacity-mcp/internal/jobs"
)

func (app App) runBatch(ctx context.Context, args []string, in io.Reader, out, diagnostics io.Writer) int {
	if len(args) > 2 {
		return inputError(diagnostics, args[0]+" accepts one manifest path or stdin")
	}
	if len(args) == 2 && args[1] != "-" {
		file, err := os.Open(args[1])
		if err != nil {
			return batchManifestError(out, diagnostics, jobs.WithCode(jobs.ManifestUnreadable, err))
		}
		defer file.Close()
		in = file
	}
	if args[0] == "projects" {
		return runManifest(ctx, in, out, diagnostics, app.Projects.Run)
	}
	return runManifest(ctx, in, out, diagnostics, app.Audio.Run)
}

func runManifest[B any, R interface{ ResultStatus() jobs.Status }](ctx context.Context, in io.Reader, out, diagnostics io.Writer, run func(context.Context, B) (R, error)) int {
	batch, err := readManifest[B](in)
	if err != nil {
		return batchManifestError(out, diagnostics, err)
	}
	result, _ := run(ctx, batch)
	return writeJSON(out, diagnostics, result, batchExit(result.ResultStatus()))
}

func batchManifestError(out, diagnostics io.Writer, err error) int {
	outcome := jobs.NewOutcome(err)
	value := struct {
		jobs.Outcome
		Jobs []struct{} `json:"jobs"`
	}{Outcome: outcome, Jobs: []struct{}{}}
	return writeJSON(out, diagnostics, value, batchExit(outcome.Status))
}

func batchExit(status jobs.Status) int {
	switch status {
	case jobs.Succeeded:
		return 0
	case jobs.Invalid:
		return 2
	default:
		return 1
	}
}

func readManifest[T any](reader io.Reader) (T, error) {
	var batch T
	data, err := io.ReadAll(io.LimitReader(reader, headless.RequestBytes+1))
	if err != nil {
		return batch, jobs.WithCode(jobs.ManifestUnreadable, err)
	}
	if len(data) > headless.RequestBytes {
		return batch, jobs.WithCode(jobs.InvalidBatch, errors.New("manifest exceeds 1 MiB"))
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&batch); err != nil {
		return batch, jobs.WithCode(jobs.InvalidBatch, fmt.Errorf("invalid manifest: %w", err))
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return batch, jobs.WithCode(jobs.InvalidBatch, errors.New("manifest must contain one JSON object"))
	}
	return batch, nil
}
