package server

import (
	"context"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerVisualizationTools(service *mcp.Server, engine *audio.Engine, readonly *mcp.ToolAnnotations) {
	mcp.AddTool(service, &mcp.Tool{
		Name: "audacity_waveform", Description: "Read a peak envelope for a selected interval, with bounded time bins and separate channel minima and maxima. Use an absolute path to WAV or compressed audio with decoder support in audacity_capabilities.", Annotations: readonly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input audio.WaveformRequest) (*mcp.CallToolResult, audio.WaveformResult, error) {
		value, err := engine.Waveform(ctx, input)
		return nil, value, err
	})
	mcp.AddTool(service, &mcp.Tool{
		Name: "audacity_spectrogram", Description: "Read one bounded page of time-frequency magnitude spectra. Choose a timeline range, FFT size, hop and window function. Follow next_window_offset for further pages. Use an absolute path to WAV or compressed audio with decoder support in audacity_capabilities.", Annotations: readonly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input audio.SpectrogramRequest) (*mcp.CallToolResult, audio.SpectrogramResult, error) {
		value, err := engine.Spectrogram(ctx, input)
		return nil, value, err
	})
}
