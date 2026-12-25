package command

import (
	"context"
	"errors"
	"flag"
	"io"
	"strconv"

	"github.com/asari194617/audacity-tools/internal/audio"
)

func (app App) measureFrequency(ctx context.Context, args []string, out, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("measure-frequency", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	var req audio.FrequencyRequest
	flags.Func("frequency-hz", "frequency in Hz from DC through Nyquist (repeat for each frequency)", func(value string) error {
		hz, err := strconv.ParseFloat(value, 64)
		req.FrequenciesHz = append(req.FrequenciesHz, hz)
		return err
	})
	flags.Func("channel", "zero-based WAV channel index (repeat for each channel, default all)", func(value string) error {
		channel, err := strconv.Atoi(value)
		req.Channels = append(req.Channels, channel)
		return err
	})
	flags.Int64Var(&req.StartFrame, "start-frame", 0, "inclusive first signal frame")
	flags.IntVar(&req.FrameCount, "frame-count", 0, "required number of frames in each window (2–65536)")
	flags.StringVar(&req.Window, "window", "hann", "periodic hann or rectangular")
	flags.BoolVar(&req.RemoveMean, "remove-mean", false, "subtract the sample mean in each window before windowing")
	req.WindowCount = flags.Int("window-count", 1, "number of windows (1–64)")
	hop := flags.Int64("hop-frames", 0, "positive spacing between window starts (default frame-count)")
	flags.StringVar(&req.ReferencePath, "reference", "", "optional output-off reference WAV path")
	flags.Int64Var(&req.ReferenceStartFrame, "reference-start-frame", 0, "inclusive first reference frame")
	minimum := flags.Float64("min-signal-to-background-db", 0, "flag windows below this signal-to-background ratio in dB")
	clipped := flags.Int64("max-clipped-samples", 0, "flag signal windows with more than this many samples at or above full scale")
	spread := flags.Float64("max-relative-amplitude-range", 0, "flag measurements with a relative amplitude range above this fraction")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 1 || flags.Arg(0) == "" {
		return inputError(diagnostics, "measure-frequency requires one WAV path")
	}
	req.Path = flags.Arg(0)
	var thresholds audio.FrequencyThresholds
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "hop-frames":
			req.HopFrames = hop
		case "min-signal-to-background-db":
			thresholds.MinSignalToBackgroundDB = minimum
		case "max-clipped-samples":
			thresholds.MaxClippedSamples = clipped
		case "max-relative-amplitude-range":
			thresholds.MaxRelativeAmplitudeRange = spread
		}
	})
	req.Thresholds = &thresholds
	result, err := app.Audio.MeasureFrequencyWAV(ctx, req)
	return inspectionResult(out, diagnostics, result, err)
}
