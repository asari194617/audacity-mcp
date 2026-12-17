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
	"github.com/asari194617/audacity-mcp/internal/projects"
)

const help = `Usage: audacity-desktop-mcp COMMAND

  status [--request-access]            Report desktop status and Accessibility access
  menu [TITLE ...]                     Inspect desktop menus
  invoke [--expect-window TITLE] TITLE ...  Dispatch a desktop command
  effects                              List headless WAV effects
  batch [MANIFEST.json|-]              Process independent WAV jobs in parallel
  projects [MANIFEST.json|-]           Open, edit and export Audacity projects in parallel
  serve [--enable-writes]              Run a local MCP server over stdio
`

type App struct {
	Desktop  *desktop.Controller
	Audio    *audio.Engine
	Projects *projects.Engine
	Serve    func(context.Context, bool) error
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
	case "status", "serve":
		flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
		flags.SetOutput(diagnostics)
		optionName, description := "request-access", "ask macOS to show its Accessibility prompt"
		if args[0] == "serve" {
			optionName, description = "enable-writes", "expose desktop command and audio processing tools"
		}
		option := flags.Bool(optionName, false, description)
		if err := flags.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if flags.NArg() != 0 {
			return inputError(diagnostics, "unexpected command arguments")
		}
		if args[0] == "serve" {
			err = app.Serve(ctx, *option)
			if err == nil {
				return 0
			}
		} else {
			status, statusErr := app.Desktop.Status(*option)
			if status.Desktop != nil {
				status.Desktop.ID = ""
			}
			value, err = status, statusErr
		}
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
	case "effects":
		if len(args) != 1 {
			return inputError(diagnostics, "effects takes no arguments")
		}
		value = audio.Effects()
	case "batch", "projects":
		if len(args) > 2 {
			return inputError(diagnostics, args[0]+" accepts one manifest path or stdin")
		}
		if len(args) == 2 && args[1] != "-" {
			file, openErr := os.Open(args[1])
			if openErr != nil {
				return executionError(diagnostics, openErr)
			}
			defer file.Close()
			in = file
		}
		if args[0] == "projects" {
			batch, decodeErr := readManifest[projects.Batch](in)
			if decodeErr != nil {
				return executionError(diagnostics, decodeErr)
			}
			result, batchErr := app.Projects.Run(ctx, batch)
			value, err = result, batchErr
			if result.Failed() {
				exit = 1
			}
			break
		}
		batch, decodeErr := readManifest[audio.Batch](in)
		if decodeErr != nil {
			return executionError(diagnostics, decodeErr)
		}
		result, batchErr := app.Audio.Run(ctx, batch)
		value, err = result, batchErr
		if result.Failed() {
			exit = 1
		}
	default:
		return inputError(diagnostics, fmt.Sprintf("unknown command %q", args[0]))
	}
	if err != nil {
		return executionError(diagnostics, err)
	}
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

func readManifest[T any](reader io.Reader) (T, error) {
	var batch T
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return batch, err
	}
	if len(data) > limit {
		return batch, errors.New("manifest exceeds 1 MiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&batch); err != nil {
		return batch, fmt.Errorf("invalid manifest: %w", err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return batch, errors.New("manifest must contain one JSON object")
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
