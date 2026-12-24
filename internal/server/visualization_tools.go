package server

import (
	"context"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerVisualizationTools(service *mcp.Server, engine *audio.Engine, readonly *mcp.ToolAnnotations) {
	mcp.AddTool(service, &mcp.Tool{
		Name: "audacity_waveform", Description: "Read a WAV peak envelope for a selected interval, with bounded time bins and separate channel minima and maxima. Use an absolute path.", Annotations: readonly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input audio.WaveformRequest) (*mcp.CallToolResult, audio.WaveformResult, error) {
		value, err := engine.WaveformWAV(ctx, input)
		return nil, value, err
	})
	mcp.AddTool(service, &mcp.Tool{
		Name: "audacity_spectrogram", Description: "Read one bounded page of WAV time-frequency magnitude spectra. Choose a timeline range, FFT size, hop and window function; follow next_window_offset to read further pages. Use an absolute path.", Annotations: readonly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input audio.SpectrogramRequest) (*mcp.CallToolResult, audio.SpectrogramResult, error) {
		value, err := engine.SpectrogramWAV(ctx, input)
		return nil, value, err
	})
}
