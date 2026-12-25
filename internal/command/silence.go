package command

import (
	"context"
	"errors"
	"flag"
	"io"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

func (app App) detectSilence(ctx context.Context, args []string, out, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("detect-silence", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	req := audio.SilenceRequest{
		ThresholdDBFS:      flags.Float64("threshold-dbfs", audio.DefaultSilenceThresholdDBFS, "maximum silent peak in dBFS across all channels (at most 0)"),
		MinDurationSeconds: flags.Float64("min-duration-seconds", audio.DefaultSilenceDurationSeconds, "minimum pause length in seconds (positive)"),
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 1 || flags.Arg(0) == "" {
		return inputError(diagnostics, "detect-silence requires one audio path")
	}
	req.Path = flags.Arg(0)
	result, err := app.Audio.DetectSilence(ctx, req)
	if err != nil {
		if jobs.NewOutcome(err).ErrorCode == jobs.InvalidJob {
			return inputError(diagnostics, err.Error())
		}
		return executionError(diagnostics, err)
	}
	return writeJSON(out, diagnostics, result, 0)
}
