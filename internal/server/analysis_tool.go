package server

import (
	"context"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerAnalysisTool(service *mcp.Server, engine *audio.Engine, readonly *mcp.ToolAnnotations) {
	mcp.AddTool(service, &mcp.Tool{
		Name:        "audacity_analyze_audio",
		Description: "Scan a WAV file for integrated loudness (LUFS), RMS, sample peaks and counts of samples at or above full scale. Use an absolute path.",
		Annotations: readonly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input WAVProbeInput) (*mcp.CallToolResult, audio.Analysis, error) {
		value, err := engine.AnalyzeWAV(ctx, input.Path)
		return nil, value, err
	})
	mcp.AddTool(service, &mcp.Tool{
		Name:        "audacity_measure_frequency",
		Description: "Measure linear peak amplitudes at exact WAV frequencies over selected frame windows and channels. Optionally compare an output-off WAV and set quality thresholds. Use absolute paths.",
		Annotations: readonly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input audio.FrequencyRequest) (*mcp.CallToolResult, audio.FrequencyResult, error) {
		value, err := engine.MeasureFrequencyWAV(ctx, input)
		return nil, value, err
	})
}
