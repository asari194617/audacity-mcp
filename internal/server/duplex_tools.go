package server

import (
	"context"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/recording"
	"github.com/asari194617/audacity-tools/internal/transport"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerDuplexTools(service *mcp.Server, engine *audio.Engine, input recording.TimedBackend,
	output transport.OutputBackend, options Options, reducedDetail bool) {
	local := false
	mcp.AddTool(service, &mcp.Tool{
		Name: "audacity_list_audio_outputs", Description: "List CoreAudio output devices with UID, channel count, nominal rate and default flag.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &local},
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, transport.OutputInventory, error) {
		return nil, output.Discover(), nil
	})
	if !options.FileOutput {
		return
	}
	runner := recording.NewDuplexRunner(engine, input, output)
	mcp.AddTool(service, &mcp.Tool{
		Name: "audacity_run_duplex", Description: "Play an ordered sequence of stimulus WAVs through a selected output and record responses from the selected input after per-step settling intervals. Activates the audio input and output. Use only at the user's request. Cancel this call to stop the sequence.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &local, OpenWorldHint: &local},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, request recording.DuplexRequest) (*mcp.CallToolResult, recording.DuplexResult, error) {
		result, _ := runner.Run(ctx, request)
		if reducedDetail {
			for index := range result.Steps {
				result.Steps[index].Output = ""
			}
		}
		return batchToolResult(result)
	})
}
