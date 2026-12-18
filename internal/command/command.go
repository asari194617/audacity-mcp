// Package command implements the executable's command-line behavior.
package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/desktop"
	"github.com/asari194617/audacity-mcp/internal/filescope"
	"github.com/asari194617/audacity-mcp/internal/headless"
	"github.com/asari194617/audacity-mcp/internal/jobs"
	"github.com/asari194617/audacity-mcp/internal/projects"
	"github.com/asari194617/audacity-mcp/internal/server"
)

const help = `Usage: audacity-desktop-mcp COMMAND

  probe WAV                            Inspect a WAV file header
  effects                              List headless WAV effects
  batch [MANIFEST.json|-]              Process independent WAV jobs in parallel
  projects [MANIFEST.json|-]           Inspect, edit and export saved projects in parallel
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
		result, _ := app.Desktop.Invoke(path, expected, nil)
		value = result
		if result.Outcome != desktop.Dispatched {
			exit = executionError(diagnostics, errors.New(result.Message))
		}
	case "probe":
		if len(args) != 2 || args[1] == "" {
			return inputError(diagnostics, "probe requires one WAV path")
		}
		value, err = app.Audio.ProbeWAV(ctx, args[1])
	case "effects":
		if len(args) != 1 {
			return inputError(diagnostics, "effects takes no arguments")
		}
		value = audio.Effects()
	case "project-licenses":
		if len(args) != 1 {
			return inputError(diagnostics, "project-licenses takes no arguments")
		}
		if err := projects.WriteRuntimeNotices(out); err != nil {
			return executionError(diagnostics, err)
		}
		return 0
	case "batch", "projects":
		if len(args) > 2 {
			return inputError(diagnostics, args[0]+" accepts one manifest path or stdin")
		}
		if len(args) == 2 && args[1] != "-" {
			file, openErr := os.Open(args[1])
			if openErr != nil {
				return batchManifestError(out, diagnostics, jobs.WithCode(jobs.ManifestUnreadable, openErr))
			}
			defer file.Close()
			in = file
		}
		if args[0] == "projects" {
			batch, decodeErr := readManifest[projects.Batch](in)
			if decodeErr != nil {
				return batchManifestError(out, diagnostics, decodeErr)
			}
			result, _ := app.Projects.Run(ctx, batch)
			value, exit = result, batchExit(result.Outcome)
			break
		}
		batch, decodeErr := readManifest[audio.Batch](in)
		if decodeErr != nil {
			return batchManifestError(out, diagnostics, decodeErr)
		}
		result, _ := app.Audio.Run(ctx, batch)
		value, exit = result, batchExit(result.Outcome)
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

func batchManifestError(out, diagnostics io.Writer, err error) int {
	outcome := jobs.NewOutcome(err)
	value := struct {
		jobs.Outcome
		Jobs []struct{} `json:"jobs"`
	}{Outcome: outcome, Jobs: []struct{}{}}
	return writeJSON(out, diagnostics, value, batchExit(outcome))
}

func batchExit(outcome jobs.Outcome) int {
	switch outcome.Status {
	case jobs.Succeeded:
		return 0
	case jobs.Invalid:
		return 2
	default:
		return 1
	}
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

func inputError(diagnostics io.Writer, message string) int {
	fmt.Fprintln(diagnostics, "audacity-desktop-mcp:", message)
	return 2
}

func executionError(diagnostics io.Writer, err error) int {
	fmt.Fprintln(diagnostics, "audacity-desktop-mcp:", err)
	return 1
}
