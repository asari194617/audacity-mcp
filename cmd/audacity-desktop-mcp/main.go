package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/command"
	"github.com/asari194617/audacity-mcp/internal/desktop"
	"github.com/asari194617/audacity-mcp/internal/filescope"
	"github.com/asari194617/audacity-mcp/internal/headless"
	"github.com/asari194617/audacity-mcp/internal/projects"
	"github.com/asari194617/audacity-mcp/internal/server"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	controller := desktop.New(desktop.Native{})
	defer controller.Close()

	timeout := headless.DefaultJobTimeout
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "batch", "projects", "serve":
			var err error
			timeout, err = headless.ParseJobTimeout(os.Getenv(headless.JobTimeoutEnv))
			if err != nil {
				fmt.Fprintln(os.Stderr, "audacity-desktop-mcp:", err)
				return 1
			}
		}
	}
	worker := projects.DefaultWorker()
	debugDir := os.Getenv("AUDACITY_PROJECT_DEBUG_DIR")
	projectOptions := projects.Options{JobTimeout: timeout, DebugDir: debugDir}
	app := command.App{
		Desktop:  controller,
		Audio:    audio.NewEngineWithOptions(audio.Options{JobTimeout: timeout}),
		Projects: projects.NewEngineWithOptions(worker, projectOptions),
		Serve: func(ctx context.Context, options server.Options, policy *filescope.Policy) error {
			scopedAudio := audio.NewEngineWithOptions(audio.Options{Scope: policy, JobTimeout: timeout})
			scopedProjectOptions := projectOptions
			scopedProjectOptions.Scope = policy
			scopedProjects := projects.NewEngineWithOptions(worker, scopedProjectOptions)
			return server.RunStdio(ctx, server.NewWithOptions(controller, scopedAudio, scopedProjects, options))
		},
	}
	return app.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
}
