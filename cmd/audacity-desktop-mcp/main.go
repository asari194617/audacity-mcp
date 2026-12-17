package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/command"
	"github.com/asari194617/audacity-mcp/internal/desktop"
	"github.com/asari194617/audacity-mcp/internal/filescope"
	"github.com/asari194617/audacity-mcp/internal/projects"
	"github.com/asari194617/audacity-mcp/internal/server"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	controller := desktop.New(desktop.Native{})
	engine := audio.NewEngine()
	projectEngine := projects.NewEngine(projects.DefaultWorker())
	app := command.App{Desktop: controller, Audio: engine, Projects: projectEngine, Serve: func(ctx context.Context, writes bool, policy *filescope.Policy) error {
		return server.New(controller, audio.NewEngineWithScope(policy), projects.NewEngineWithScope(projects.DefaultWorker(), policy), writes).Run(ctx, &mcp.StdioTransport{})
	}}
	return app.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
}
