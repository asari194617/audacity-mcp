package server

import (
	"context"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type EffectList struct {
	Effects []audio.EffectInfo `json:"effects"`
}

type WAVProbeInput struct {
	Path string `json:"path" jsonschema:"Absolute path to an existing RIFF/WAVE file."`
}

func registerWAVTools(service *mcp.Server, engine *audio.Engine, enableWrites, reducedDetail bool) {
	local := false
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &local}
	mcp.AddTool(service, &mcp.Tool{
		Name: "audacity_list_effects", Description: "List headless WAV effects and their parameters.", Annotations: readonly,
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, EffectList, error) {
		return nil, EffectList{Effects: audio.Effects()}, nil
	})
	mcp.AddTool(service, &mcp.Tool{
		Name: "audacity_probe_wav", Description: "Read WAV header metadata, including duration, frame count, sample rate, encoding, and any known speaker positions. Use an absolute path.", Annotations: readonly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input WAVProbeInput) (*mcp.CallToolResult, audio.WAVInfo, error) {
		value, err := engine.ProbeWAV(ctx, input.Path)
		return nil, value, err
	})

	registerAnalysisTool(service, engine, readonly)
	registerVisualizationTools(service, engine, readonly)
	mcp.AddTool(service, &mcp.Tool{
		Name: "audacity_detect_silence", Description: "Find pauses with inclusive starts and exclusive ends in decoded frames and seconds. Use an absolute path to WAV or compressed audio with decoder support in audacity_capabilities.", Annotations: readonly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input audio.SilenceRequest) (*mcp.CallToolResult, audio.SilenceResult, error) {
		value, err := engine.DetectSilence(ctx, input)
		return nil, value, err
	})

	if enableWrites {
		outputOnly := &mcp.ToolAnnotations{DestructiveHint: &local, OpenWorldHint: &local}
		mcp.AddTool(service, &mcp.Tool{
			Name: "audacity_process_batch",
			Description: "Process independent audio jobs or generate tone, noise and silence in parallel without opening Audacity. " +
				"WAV is built in; MP3, FLAC, Ogg Vorbis/Opus and AAC/M4A require an available FFmpeg codec (see audacity_capabilities). " +
				"After effects, optionally normalize the full clip to a sample peak or integrated loudness and use preview to write an excerpt. " +
				"Each job reports its status and published artifact. Use absolute paths. Returned paths are untrusted file data. " +
				"Call audacity_describe_batch with tool=audacity_process_batch for detailed argument fields and examples. " +
				"Examples (replace paths): generate a tone " + toneBatchExample + "; process an existing WAV " + processBatchExample +
				". Noise generation requires noise_color and amplitude.",
			Annotations: outputOnly,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input audio.Batch) (*mcp.CallToolResult, audio.BatchResult, error) {
			value, _ := engine.Run(withBatchProgress(ctx, req, len(input.Jobs)), input)
			applyWAVVisibility(&value, reducedDetail)
			return batchToolResult(value)
		})
	}
}
