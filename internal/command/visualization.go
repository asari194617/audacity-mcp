package command

import (
	"context"
	"errors"
	"flag"
	"io"
	"strconv"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

func visualizationRangeFlags(flags *flag.FlagSet, request *audio.VisualizationRangeRequest) {
	flags.Func("start-seconds", "start on the source timeline (default file start)", func(value string) error {
		seconds, err := strconv.ParseFloat(value, 64)
		request.StartSeconds = &seconds
		return err
	})
	flags.Func("end-seconds", "exclusive end on the source timeline (default file end)", func(value string) error {
		seconds, err := strconv.ParseFloat(value, 64)
		request.EndSeconds = &seconds
		return err
	})
}

func (app App) waveform(ctx context.Context, args []string, out, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("waveform", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	var request audio.WaveformRequest
	visualizationRangeFlags(flags, &request.VisualizationRangeRequest)
	request.Bins = flags.Int("bins", audio.DefaultWaveformBins, "desired number of time bins (1–1024)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 1 || flags.Arg(0) == "" {
		return inputError(diagnostics, "waveform requires one WAV path")
	}
	request.Path = flags.Arg(0)
	result, err := app.Audio.WaveformWAV(ctx, request)
	return visualizationResult(out, diagnostics, result, err)
}

func (app App) spectrogram(ctx context.Context, args []string, out, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("spectrogram", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	var request audio.SpectrogramRequest
	visualizationRangeFlags(flags, &request.VisualizationRangeRequest)
	request.FFTSize = flags.Int("fft-size", audio.DefaultSpectrogramFFTSize, "FFT size (power of two between 64 and 4096 frames)")
	flags.Func("hop-frames", "spacing in frames between window starts (default half the FFT size)", func(value string) error {
		hop, err := strconv.Atoi(value)
		request.HopFrames = &hop
		return err
	})
	flags.StringVar(&request.Window, "window", "hann", "window function (hann or rectangular)")
	flags.Int64Var(&request.WindowOffset, "window-offset", 0, "zero-based first window index for pagination")
	request.MaxWindows = flags.Int("max-windows", audio.DefaultSpectrogramWindows, "maximum number of time windows in a page (1–128)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 1 || flags.Arg(0) == "" {
		return inputError(diagnostics, "spectrogram requires one WAV path")
	}
	request.Path = flags.Arg(0)
	result, err := app.Audio.SpectrogramWAV(ctx, request)
	return visualizationResult(out, diagnostics, result, err)
}

func visualizationResult(out, diagnostics io.Writer, value any, err error) int {
	if err != nil {
		if jobs.NewOutcome(err).ErrorCode == jobs.InvalidJob {
			return inputError(diagnostics, err.Error())
		}
		return executionError(diagnostics, err)
	}
	return writeJSON(out, diagnostics, value, 0)
}
