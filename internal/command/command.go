// Package command implements the executable's command-line behavior.
package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/codecs"
	"github.com/asari194617/audacity-mcp/internal/desktop"
	"github.com/asari194617/audacity-mcp/internal/filescope"
	"github.com/asari194617/audacity-mcp/internal/projects"
	"github.com/asari194617/audacity-mcp/internal/recording"
	"github.com/asari194617/audacity-mcp/internal/server"
)

const help = `Usage: audacity-desktop-mcp COMMAND

  --version                            Show the build version, revision and bundled runtime status
  probe WAV                            Inspect a WAV file header
  analyze WAV                          Measure WAV loudness, RMS, peaks and clipping
  waveform [OPTIONS] WAV               Read downsampled waveform peak envelopes
  spectrogram [OPTIONS] WAV            Read a bounded page of time-frequency data
  detect-silence [OPTIONS] WAV         Find pauses without editing a WAV file
  effects                              List headless WAV effects
  plugins [REGISTRY.json]              Inspect cached VST3 and Audio Unit metadata and installed bundles
  audio-unit-info [OPTIONS] SUBTYPE    Discover parameters and presets for an installed Audio Unit
  apply-audio-unit [MANIFEST.json|-]   Apply an installed Audio Unit offline to a new WAV
  export-formats                       List WAV export encodings and options
  formats                              List optional compressed audio codec availability
  record-devices                       List native audio input devices and permission
  record                               Control headless input capture via standard input JSON lines
  batch [MANIFEST.json|-]              Process independent audio or generator jobs in parallel
  projects [MANIFEST.json|-]           Inspect, edit and export saved projects in parallel
  stems [MANIFEST.json|-]              Export time-aligned WAVs for selected project tracks
  project-history [MANIFEST.json|-]    Begin, inspect, edit, undo or redo saved-project history
  transport                           Control headless playback over JSON lines
  project-licenses                    Print embedded project runtime notices
  status [--request-access]            Report desktop status and Accessibility access
  menu [TITLE ...]                     Inspect desktop menus
  invoke [--expect-window TITLE] TITLE ...  Dispatch a desktop command
  serve [OPTIONS]                      Run a local MCP server over stdio
    --enable-file-output               Expose headless WAV and project processing
    --enable-desktop-writes            Expose desktop menu dispatch
    --enable-writes                    Enable both write permissions (compatibility)
    --read-root DIR                    Allow headless reads under an absolute directory (repeatable)
    --output-root DIR                  Allow headless outputs under an absolute directory (repeatable)
`

type App struct {
	Desktop  *desktop.Controller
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
	exit := 0
	switch args[0] {
	case "--help", "-h", "help":
		fmt.Fprint(out, help)
		return 0
	case "--version":
		if len(args) != 1 {
			return inputError(diagnostics, "--version takes no arguments")
		}
		value = version()
	case "serve":
		return app.serve(ctx, args[1:], diagnostics)
	case "status":
		flags := flag.NewFlagSet("status", flag.ContinueOnError)
		flags.SetOutput(diagnostics)
		requestAccess := flags.Bool("request-access", false, "ask macOS to show its Accessibility prompt")
		if err := flags.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if flags.NArg() != 0 {
			return inputError(diagnostics, "unexpected command arguments")
		}
		status, statusErr := app.Desktop.Status(*requestAccess)
		if status.Desktop != nil {
			status.Desktop.ID = ""
		}
		value, err = status, statusErr
	case "menu":
		menu, menuErr := app.Desktop.Menu(args[1:])
		if menu.Desktop != nil {
			menu.Desktop.ID = ""
		}
		value, err = menu, menuErr
	case "invoke":
		path, expected, parseErr := invokeFlags(args[1:])
		if parseErr != nil {
			return inputError(diagnostics, parseErr.Error())
		}
		result, _ := app.Desktop.Invoke(ctx, path, expected, nil)
		value = result
		if result.Outcome != desktop.Dispatched {
			exit = executionError(diagnostics, errors.New(result.Message))
		}
	case "probe":
		if len(args) != 2 || args[1] == "" {
			return inputError(diagnostics, "probe requires one WAV path")
		}
		value, err = app.Audio.ProbeWAV(ctx, args[1])
	case "analyze":
		return app.analyze(ctx, args[1:], out, diagnostics)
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
	case "detect-silence":
		return app.detectSilence(ctx, args[1:], out, diagnostics)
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
	return writeJSON(out, diagnostics, value, exit)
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

func invokeFlags(args []string) ([]string, *string, error) {
	path := make([]string, 0, len(args))
	var window *string
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		if arg == "--" {
			return append(path, args...), window, nil
		}
		if title, ok := strings.CutPrefix(arg, "--expect-window="); ok {
			if window != nil {
				return nil, nil, errors.New("--expect-window requires one title")
			}
			window = &title
			continue
		}
		if arg != "--expect-window" {
			path = append(path, arg)
			continue
		}
		if len(args) == 0 || window != nil {
			return nil, nil, errors.New("--expect-window requires one title")
		}
		title := args[0]
		window = &title
		args = args[1:]
	}
	return path, window, nil
}

func inputError(diagnostics io.Writer, message string) int {
	fmt.Fprintln(diagnostics, "audacity-desktop-mcp:", message)
	return 2
}

func executionError(diagnostics io.Writer, err error) int {
	fmt.Fprintln(diagnostics, "audacity-desktop-mcp:", err)
	return 1
}
