package server

import (
	"context"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type audioInspectionInput struct {
	Path string `json:"path" jsonschema:"Absolute path to an existing WAV or supported compressed audio file."`
}

func registerAnalysisTool(service *mcp.Server, engine *audio.Engine, readonly *mcp.ToolAnnotations) {
	mcp.AddTool(service, &mcp.Tool{
		Name: "audacity_analyze_audio",
		Description: "Measure integrated loudness (LUFS), RMS, sample peaks and counts of samples at or above full scale. " +
			"Use an absolute path to WAV or compressed audio with decoder support in audacity_capabilities.",
		Annotations: readonly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input audioInspectionInput) (*mcp.CallToolResult, audio.Analysis, error) {
		value, err := engine.AnalyzeAudio(ctx, input.Path)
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
