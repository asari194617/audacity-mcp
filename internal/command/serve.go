package command

import (
	"context"
	"errors"
	"flag"
	"io"

	"github.com/asari194617/audacity-mcp/internal/server"
)

func (app App) serve(ctx context.Context, args []string, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	fileOutput := flags.Bool("enable-file-output", false, "expose headless WAV and project processing tools")
	desktopWrites := flags.Bool("enable-desktop-writes", false, "expose desktop menu dispatch")
	allWrites := flags.Bool("enable-writes", false, "enable both write permissions (compatibility)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		return inputError(diagnostics, "unexpected command arguments")
	}
	if err := app.Serve(ctx, server.Options{
		FileOutput:    *fileOutput || *allWrites,
		DesktopWrites: *desktopWrites || *allWrites,
	}); err != nil {
		return executionError(diagnostics, err)
	}
	return 0
}
