package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/asari194617/audacity-tools/internal/headless"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

func (app App) runBatch(ctx context.Context, args []string, in io.Reader, out, diagnostics io.Writer) int {
	if len(args) > 2 {
		return inputError(diagnostics, args[0]+" accepts one manifest path or stdin")
	}
	switch args[0] {
	case "project-history":
		return runManifest(ctx, args[1:], in, out, diagnostics, app.Projects.History)
	case "stems":
		return runManifest(ctx, args[1:], in, out, diagnostics, app.Projects.ExportStems)
	case "projects":
		return runManifest(ctx, args[1:], in, out, diagnostics, app.Projects.Run)
	}
	return runManifest(ctx, args[1:], in, out, diagnostics, app.Audio.Run)
}

func runManifest[B any, R interface{ ResultStatus() jobs.Status }](
	ctx context.Context, args []string, in io.Reader, out, diagnostics io.Writer,
	run func(context.Context, B) (R, error),
) int {
	batch, err := loadManifest[B](ctx, args, in)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return batchManifestError(out, diagnostics, ctxErr)
	}
	if err != nil {
		return batchManifestError(out, diagnostics, err)
	}
	result, _ := run(ctx, batch)
	return writeJSON(out, diagnostics, result, batchExit(result.ResultStatus()))
}

func loadManifest[B any](ctx context.Context, args []string, stdin io.Reader) (B, error) {
	var zero B
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if len(args) == 1 && args[0] != "-" {
		file, err := os.Open(args[0])
		if err != nil {
			return zero, jobs.WithCode(jobs.ManifestUnreadable, err)
		}
		defer file.Close()
		return readManifest[B](file)
	}

	// Inherited stdin may not support read deadlines. Only the read can
	// outlive cancellation, until EOF or the one-shot CLI process exits.
	type result struct {
		batch B
		err   error
	}
	ready := make(chan result, 1)
	go func() {
		batch, err := readManifest[B](stdin)
		ready <- result{batch, err}
	}()
	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case read := <-ready:
		return read.batch, read.err
	}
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
