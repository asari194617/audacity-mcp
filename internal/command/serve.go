package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/server"
)

// RunMCP handles the dedicated stdio server entry point.
func (app App) RunMCP(ctx context.Context, args []string, out, diagnostics io.Writer) int {
	if len(args) > 0 && (args[0] == "-v" || args[0] == "--version") {
		return writeVersion("audacity-mcp", args[1:], out, diagnostics)
	}
	flags := flag.NewFlagSet("audacity-mcp", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: audacity-mcp [OPTIONS]")
		fmt.Fprintln(flags.Output(), "  -v, --version [--json]  Show the build version (optionally as JSON)")
		flags.PrintDefaults()
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		flags.SetOutput(out)
	}
	fileOutput := flags.Bool("enable-file-output", false, "expose headless processing and playback tools")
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
		fmt.Fprintln(diagnostics, "audacity-mcp: unexpected command arguments")
		return 2
	}
	policy, err := filescope.New(readRoots, outputRoots)
	if err != nil {
		fmt.Fprintln(diagnostics, "audacity-mcp:", err)
		return 2
	}
	defer policy.Close()
	options := server.Options{
		FileOutput:    *fileOutput || *allWrites,
		DesktopWrites: *desktopWrites || *allWrites,
	}
	if err := app.Serve(ctx, options, policy); err != nil {
		fmt.Fprintln(diagnostics, "audacity-mcp:", err)
		return 1
	}
	return 0
}
