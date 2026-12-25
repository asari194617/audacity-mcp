package server

import (
	"context"
	"errors"

	"github.com/asari194617/audacity-tools/internal/headless"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxInboundFrameBytes leaves room for the JSON-RPC envelope and call metadata
// around a headless request. Stdio rejects larger frames before parsing JSON.
const maxInboundFrameBytes = headless.RequestBytes + (64 << 10)

// RunStdio ties active requests to the process lifetime so shutdown can wait
// for workers to stop and staging to be removed.
func RunStdio(ctx context.Context, service *mcp.Server) error {
	service.AddReceivingMiddleware(cancelOnShutdown(ctx))
	return service.Run(ctx, &mcp.StdioTransport{MaxLineLength: maxInboundFrameBytes})
}

func cancelOnShutdown(lifetime context.Context) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			stop := context.AfterFunc(lifetime, cancel)
			defer stop()
			if lifetime.Err() != nil {
				cancel()
			}
			return next(ctx, method, request)
		}
	}
}

func limitHeadlessArguments(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
		if call, ok := request.(*mcp.CallToolRequest); ok && call.Params != nil && len(call.Params.Arguments) > headless.RequestBytes {
			switch call.Params.Name {
			case "audacity_waveform", "audacity_spectrogram", "audacity_measure_frequency", "audacity_transport", "audacity_record_audio", "audacity_run_duplex",
				"audacity_analyze_audio", "audacity_detect_silence", "audacity_probe_wav", "audacity_process_batch",
				"audacity_process_projects", "audacity_inspect_projects", "audacity_export_stems", "audacity_project_history",
				"audacity_list_plugins", "audacity_audio_unit_info", "audacity_apply_audio_unit",
				"audacity_init_measurement_ledger", "audacity_add_measurement_attempt", "audacity_review_measurement_attempt", "audacity_export_measurement_ledger",
				"audacity_measurement_ledger_pending", "audacity_measurement_ledger_history":
				result := &mcp.CallToolResult{}
				result.SetError(errors.New("headless tool arguments exceed 1 MiB; submit a smaller batch"))
				return result, nil
			}
		}
		return next(ctx, method, request)
	}
}
