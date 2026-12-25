package command

import (
	"context"
	"io"
)

func (app App) analyze(ctx context.Context, args []string, out, diagnostics io.Writer) int {
	if len(args) != 1 || args[0] == "" {
		return inputError(diagnostics, "analyze requires one audio path")
	}
	value, err := app.Audio.AnalyzeAudio(ctx, args[0])
	if err != nil {
		return executionError(diagnostics, err)
	}
	return writeJSON(out, diagnostics, value, 0)
}
