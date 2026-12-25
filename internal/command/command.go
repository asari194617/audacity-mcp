// Package command implements the executable's command-line behavior.
package command

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/codecs"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/asari194617/audacity-tools/internal/recording"
	"github.com/asari194617/audacity-tools/internal/server"
	"github.com/asari194617/audacity-tools/internal/transport"
)

const help = `Usage: audacity-cli COMMAND

  -v, --version [--json]                Show the build version (optionally as JSON)
  probe WAV                            Inspect a WAV file header
  analyze AUDIO                        Measure loudness, RMS, peaks and clipping
  measure-frequency [OPTIONS] WAV      Measure exact-frequency WAV amplitude and recording quality
  waveform [OPTIONS] AUDIO             Read downsampled waveform peak envelopes
  spectrogram [OPTIONS] AUDIO          Read a bounded page of time-frequency data
  detect-silence [OPTIONS] AUDIO        Find pauses without editing the input
  effects                              List headless WAV effects
  project-effects                      Discover native project realtime effects and parameters
  plugins [REGISTRY.json]              Inspect cached VST3 and Audio Unit metadata and installed bundles
  audio-unit-info [OPTIONS] SUBTYPE    Discover parameters and presets for an installed Audio Unit
  apply-audio-unit [MANIFEST.json|-]   Apply an installed Audio Unit offline to a new WAV
  export-formats                       List WAV export encodings and options
  formats                              List optional codecs for audio inspection and processing
  record-devices                       List native audio input devices and permission
  record                               Control headless input capture via standard input JSON lines
  measurement-ledger ACTION ...        Manage a resumable frequency measurement ledger
  batch [MANIFEST.json|-]              Process independent audio or generator jobs in parallel
  projects [MANIFEST.json|-]           Inspect, edit and export saved projects in parallel
  stems [MANIFEST.json|-]              Export time-aligned WAVs for selected project tracks
  project-history [MANIFEST.json|-]    Begin, inspect, edit, undo or redo saved-project history
  playback-devices                     List native audio output devices
  transport                            Control headless playback over JSON lines
  duplex [MANIFEST.json|-]             Play and capture an ordered stimulus sequence
  project-licenses                    Print embedded project runtime notices

`

type App struct {
	Audio    *audio.Engine
	Projects *projects.Engine
	Serve    func(context.Context, server.Options, *filescope.Policy) error
}

func (app App) Run(ctx context.Context, args []string, in io.Reader, out, diagnostics io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(diagnostics, help)
		return 2
	}
	var value any
	var err error
	switch args[0] {
	case "--help", "-h", "help":
		fmt.Fprint(out, help)
		return 0
	case "-v", "--version":
		return writeVersion("audacity-cli", args[1:], out, diagnostics)
	case "probe":
		if len(args) != 2 || args[1] == "" {
			return inputError(diagnostics, "probe requires one WAV path")
		}
		value, err = app.Audio.ProbeWAV(ctx, args[1])
	case "analyze":
		return app.analyze(ctx, args[1:], out, diagnostics)
	case "measure-frequency":
		return app.measureFrequency(ctx, args[1:], out, diagnostics)
	case "export-formats":
		if len(args) != 1 {
			return inputError(diagnostics, "export-formats takes no arguments")
		}
		value = audio.ExportFormats()
	case "formats":
		if len(args) != 1 {
			return inputError(diagnostics, "formats takes no arguments")
		}
		value = codecs.Discover(ctx)
	case "waveform":
		return app.waveform(ctx, args[1:], out, diagnostics)
	case "spectrogram":
		return app.spectrogram(ctx, args[1:], out, diagnostics)
	case "measurement-ledger":
		return runMeasurementLedger(ctx, args[1:], in, out, diagnostics)
	case "record-devices":
		if len(args) != 1 {
			return inputError(diagnostics, "record-devices takes no arguments")
		}
		value = recording.Native{}.Discover()
	case "record":
		return app.record(ctx, args[1:], in, out, diagnostics)
	case "plugins":
		return app.listPlugins(ctx, args[1:], out, diagnostics)
	case "audio-unit-info":
		return app.audioUnitInfo(ctx, args[1:], out, diagnostics)
	case "apply-audio-unit":
		if len(args) > 2 {
			return inputError(diagnostics, "apply-audio-unit accepts one manifest path or stdin")
		}
		return runManifest(ctx, args[1:], in, out, diagnostics, app.Audio.ApplyAudioUnit)
	case "effects":
		if len(args) != 1 {
			return inputError(diagnostics, "effects takes no arguments")
		}
		value = audio.Effects()
	case "project-effects":
		if len(args) != 1 {
			return inputError(diagnostics, "project-effects takes no arguments")
		}
		value = app.Projects.ListRealtimeEffects(ctx)
	case "detect-silence":
		return app.detectSilence(ctx, args[1:], out, diagnostics)
	case "playback-devices":
		if len(args) != 1 {
			return inputError(diagnostics, "playback-devices takes no arguments")
		}
		value = (transport.NativeOutput{}).Discover()
	case "duplex":
		return app.runDuplex(ctx, args[1:], in, out, diagnostics, recording.Native{}, transport.NativeOutput{})
	case "transport":
		return app.runTransport(ctx, args[1:], in, out, diagnostics)
	case "project-licenses":
		if len(args) != 1 {
			return inputError(diagnostics, "project-licenses takes no arguments")
		}
		if err := projects.WriteRuntimeNotices(out); err != nil {
			return executionError(diagnostics, err)
		}
		return 0
	case "batch", "projects", "stems", "project-history":
		return app.runBatch(ctx, args, in, out, diagnostics)
	default:
		return inputError(diagnostics, fmt.Sprintf("unknown command %q", args[0]))
	}
	if err != nil {
		return executionError(diagnostics, err)
	}
	return writeJSON(out, diagnostics, value, 0)
}

func writeJSON(out, diagnostics io.Writer, value any, exit int) int {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return executionError(diagnostics, err)
	}
	return exit
}

func inputError(diagnostics io.Writer, message string) int {
	fmt.Fprintln(diagnostics, "audacity-cli:", message)
	return 2
}

func executionError(diagnostics io.Writer, err error) int {
	fmt.Fprintln(diagnostics, "audacity-cli:", err)
	return 1
}
