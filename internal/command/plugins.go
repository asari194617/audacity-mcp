package command

import (
	"context"
	"errors"
	"flag"
	"io"

	"github.com/asari194617/audacity-tools/internal/plugins"
)

func (app App) listPlugins(ctx context.Context, args []string, out, diagnostics io.Writer) int {
	if len(args) > 1 {
		return inputError(diagnostics, "plugins accepts at most one Audacity 4 registry path")
	}
	request := plugins.Request{}
	if len(args) == 1 {
		request.Registry = args[0]
	}
	result, err := plugins.Read(ctx, nil, request)
	if err != nil {
		return executionError(diagnostics, err)
	}
	return writeJSON(out, diagnostics, result, 0)
}

func (app App) audioUnitInfo(ctx context.Context, args []string, out, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("audio-unit-info", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	query := plugins.AudioUnitQuery{}
	flags.StringVar(&query.Manufacturer, "manufacturer", "appl", "four-character Audio Unit manufacturer code")
	flags.IntVar(&query.SampleRate, "sample-rate", 44100, "source sample rate in Hz")
	flags.IntVar(&query.Channels, "channels", 2, "number of source channels (1 or 2)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 1 {
		return inputError(diagnostics, "audio-unit-info requires one Audio Unit effect subtype")
	}
	query.Subtype = flags.Arg(0)
	result, _ := plugins.DiscoverAudioUnit(ctx, query)
	return writeJSON(out, diagnostics, result, batchExit(result.ResultStatus()))
}
