package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/command"
	"github.com/asari194617/audacity-tools/internal/desktop"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/headless"
	"github.com/asari194617/audacity-tools/internal/plugins"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/asari194617/audacity-tools/internal/server"
	"github.com/asari194617/audacity-tools/internal/transport"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == plugins.AudioUnitWorkerCommand {
		os.Exit(plugins.RunAudioUnitWorker())
	}
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	controller := desktop.New(desktop.Native{})
	defer controller.Close()

	name := "audacity-cli"
	mcpMode := filepath.Base(os.Args[0]) == "audacity-mcp"
	if mcpMode {
		name = "audacity-mcp"
	}
	timeout := headless.DefaultJobTimeout
	needsTimeout := mcpMode
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "-v", "--version", "-h", "--help":
			needsTimeout = false
		case "analyze", "batch", "detect-silence", "waveform", "spectrogram", "projects", "stems", "project-history", "transport", "apply-audio-unit":
			needsTimeout = true
		}
	}
	if needsTimeout {
		var err error
		timeout, err = headless.ParseJobTimeout(os.Getenv(headless.JobTimeoutEnv))
		if err != nil {
			fmt.Fprintln(os.Stderr, name+":", err)
			return 1
		}
	}
	projectRuntime := projects.NewWorkerRuntime()
	defer projectRuntime.Close()
	debugDir := os.Getenv("AUDACITY_PROJECT_DEBUG_DIR")
	projectOptions := projects.Options{JobTimeout: timeout, DebugDir: debugDir, Runtime: projectRuntime}
	app := command.App{
		Desktop:  controller,
		Audio:    audio.NewEngineWithOptions(audio.Options{JobTimeout: timeout}),
		Projects: projects.NewEngineWithOptions("", projectOptions),
		Serve: func(ctx context.Context, options server.Options, policy *filescope.Policy) error {
			scopedAudio := audio.NewEngineWithOptions(audio.Options{Scope: policy, JobTimeout: timeout})
			scopedProjectOptions := projectOptions
			scopedProjectOptions.Scope = policy
			scopedProjects := projects.NewEngineWithOptions("", scopedProjectOptions)
			options.Transport = transport.New(scopedAudio, scopedProjects)
			defer options.Transport.Close()
			return server.RunStdio(ctx, server.NewWithOptions(controller, scopedAudio, scopedProjects, options))
		},
	}
	if mcpMode {
		return app.RunMCP(ctx, os.Args[1:], os.Stdout, os.Stderr)
	}
	return app.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
}
