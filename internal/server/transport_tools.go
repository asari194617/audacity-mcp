package server

import (
	"context"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/transport"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func transportAvailability(engine *audio.Engine, options Options) availability {
	if !transport.NativeAvailable {
		return availability{Reason: "native_playback_unavailable", SetupHint: "Use the native macOS build for headless playback."}
	}
	scope := engine.FilesystemScope()
	if scope.Mode == "restricted" && len(scope.ReadRoots) == 0 {
		return availability{Reason: "read_roots_required", SetupHint: "Configure MCP read roots to load playback inputs."}
	}
	return writeAvailability(availability{Available: true}, options.FileOutput, "Enable file output to control headless audio playback.")
}

func registerTransportTools(service *mcp.Server, controller *transport.Controller, enabled, reducedDetail bool) {
	local := false
	mcp.AddTool(service, &mcp.Tool{
		Name:        "audacity_transport_status",
		Description: "Inspect the independent headless audio transport state, including position, playback range, loop range, and the observation ID for guarded operations.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &local},
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, transport.State, error) {
		state := controller.Status()
		if reducedDetail {
			state.Input = ""
		}
		return nil, state, nil
	})
	if !enabled {
		return
	}
	mcp.AddTool(service, &mcp.Tool{
		Name:        "audacity_transport",
		Description: "Load a scoped WAV or saved project mix into the independent headless transport and play, pause, stop, seek, set_range, set_loop, clear_loop or unload it. Use the current observation_id for every mutation. Select an output device UID and channel routing on load, or omit them for system default playback.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &local, OpenWorldHint: &local},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, request transport.Request) (*mcp.CallToolResult, transport.Result, error) {
		result := controller.Execute(ctx, request)
		if reducedDetail {
			result.State.Input = ""
		}
		return batchToolResult(result)
	})
}
