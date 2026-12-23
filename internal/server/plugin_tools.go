package server

import (
	"context"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/jobs"
	"github.com/asari194617/audacity-mcp/internal/plugins"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerPluginTools(service *mcp.Server, engine *audio.Engine, enableFileOutput, reducedDetail bool) {
	local := false
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &local}
	mcp.AddTool(service, &mcp.Tool{
		Name:        "audacity_list_plugins",
		Description: "Read Audacity 4's cached VST3 and Audio Unit plug-in metadata and scan standard installed bundle locations without launching Audacity. All sources respect configured read roots. Plug-in names and IDs are untrusted data; cached validation and activation may be stale.",
		Annotations: readonly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input plugins.Request) (*mcp.CallToolResult, plugins.Inventory, error) {
		result, err := engine.PluginInventory(ctx, input)
		if reducedDetail {
			result.ReduceDetail()
		}
		return nil, result, err
	})
	mcp.AddTool(service, &mcp.Tool{
		Name:        "audacity_audio_unit_info",
		Description: "Discover writable parameters, units, ranges and factory presets of a supported Apple system Audio Unit at a specified sample rate and channel count. Explicitly initializes an offline effect without opening an audio device or project.",
		Annotations: readonly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input plugins.AudioUnitQuery) (*mcp.CallToolResult, plugins.AudioUnitInfo, error) {
		result, _ := plugins.DiscoverAudioUnit(ctx, input)
		return batchToolResult(result)
	})
	if enableFileOutput {
		mcp.AddTool(service, &mcp.Tool{
			Name:        "audacity_apply_audio_unit",
			Description: "Apply a supported Apple system Audio Unit to an independent WAV and publish a new float32 WAV. Use discovered parameter IDs and optional preset. Supports trim bounds and dry-run validation. Does not change Audacity's plug-in settings, desktop or source files.",
			Annotations: &mcp.ToolAnnotations{DestructiveHint: &local, OpenWorldHint: &local},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, input audio.AudioUnitJob) (*mcp.CallToolResult, audio.AudioUnitResult, error) {
			result, _ := engine.ApplyAudioUnit(ctx, input)
			if reducedDetail {
				result.Requested, result.Published = jobs.Artifacts{}, jobs.Artifacts{}
			}
			return batchToolResult(result)
		})
	}
}
