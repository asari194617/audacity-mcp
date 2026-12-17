package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/command"
	"github.com/asari194617/audacity-mcp/internal/desktop"
	"github.com/asari194617/audacity-mcp/internal/headless"
	"github.com/asari194617/audacity-mcp/internal/projects"
	"github.com/asari194617/audacity-mcp/internal/server"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	controller := desktop.New(desktop.Native{})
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
	engine := audio.NewEngineWithJobTimeout(timeout)
	projectEngine := projects.NewEngineWithJobTimeout(projects.DefaultWorker(), timeout)
	app := command.App{Desktop: controller, Audio: engine, Projects: projectEngine, Serve: func(ctx context.Context, writes bool) error {
		return server.RunStdio(ctx, server.New(controller, engine, projectEngine, writes))
	}}
	return app.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
}
