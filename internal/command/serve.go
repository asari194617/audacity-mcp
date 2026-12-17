package command

import (
	"context"
	"errors"
	"flag"
	"io"

	"github.com/asari194617/audacity-mcp/internal/filescope"
	"github.com/asari194617/audacity-mcp/internal/server"
)

func (app App) serve(ctx context.Context, args []string, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	fileOutput := flags.Bool("enable-file-output", false, "expose headless WAV and project processing tools")
	desktopWrites := flags.Bool("enable-desktop-writes", false, "expose desktop menu dispatch")
	allWrites := flags.Bool("enable-writes", false, "enable both write permissions (compatibility)")
	var readRoots, outputRoots []string
	flags.Func("read-root", "allow headless reads under this absolute directory (repeatable)", func(path string) error {
		readRoots = append(readRoots, path)
		return nil
	})
	flags.Func("output-root", "allow headless outputs under this absolute directory (repeatable)", func(path string) error {
		outputRoots = append(outputRoots, path)
		return nil
	})
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		return inputError(diagnostics, "unexpected command arguments")
	}
	policy, err := filescope.New(readRoots, outputRoots)
	if err != nil {
		return inputError(diagnostics, err.Error())
	}
	defer policy.Close()
	options := server.Options{
		FileOutput:    *fileOutput || *allWrites,
		DesktopWrites: *desktopWrites || *allWrites,
	}
	if err := app.Serve(ctx, options, policy); err != nil {
		return executionError(diagnostics, err)
	}
	return 0
}
