package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/command"
	"github.com/asari194617/audacity-mcp/internal/desktop"
	"github.com/asari194617/audacity-mcp/internal/projects"
	"github.com/asari194617/audacity-mcp/internal/server"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	controller := desktop.New(desktop.Native{})
	engine := audio.NewEngine()
	projectEngine := projects.NewEngine(os.Getenv("AUDACITY_PROJECT_WORKER"))
	defer projectEngine.Close()
	app := command.App{Desktop: controller, Audio: engine, Projects: projectEngine, Serve: func(ctx context.Context, writes bool) error {
		return server.New(controller, engine, projectEngine, writes).Run(ctx, &mcp.StdioTransport{})
	}}
	return app.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
}
