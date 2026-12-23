package server

import (
	"context"
	"sync"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/recording"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerRecordingTools(service *mcp.Server, engine *audio.Engine, options Options, reducedDetail bool) {
	registerRecordingBackend(service, engine, recording.Native{}, options, reducedDetail)
}

func registerRecordingBackend(service *mcp.Server, engine *audio.Engine, backend recording.Backend, options Options, reducedDetail bool) {
	var local bool
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &local}
	mcp.AddTool(service, &mcp.Tool{
		Name: "audacity_list_audio_inputs", Description: "List headless input devices, native channel counts, nominal rates and microphone permission. This does not activate the microphone.", Annotations: readonly,
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, recording.Inventory, error) {
		return nil, backend.Discover(), nil
	})

	// Each MCP session owns its capture. Closing the connection stops input and
	// discards unpublished buffers, independently of the initiating tool call.
	var mu sync.Mutex
	sessions := make(map[*mcp.ServerSession]*recording.Manager)
	managerFor := func(session *mcp.ServerSession) *recording.Manager {
		mu.Lock()
		defer mu.Unlock()
		if manager := sessions[session]; manager != nil {
			return manager
		}
		manager := recording.New(context.Background(), engine, backend)
		sessions[session] = manager
		go func() {
			_ = session.Wait()
			manager.Close()
			mu.Lock()
			delete(sessions, session)
			mu.Unlock()
		}()
		return manager
	}
	visibility := func(state recording.State) recording.State {
		if reducedDetail {
			state.Output = ""
		}
		return state
	}
	mcp.AddTool(service, &mcp.Tool{
		Name: "audacity_recording_status", Description: "Report this MCP session's headless input capture state, captured frames, latest channel levels and publication state. Does not activate the microphone.", Annotations: readonly,
	}, func(_ context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, recording.State, error) {
		return nil, visibility(managerFor(req.Session).Status()), nil
	})
	if !options.FileOutput {
		return
	}
	mcp.AddTool(service, &mcp.Tool{
		Name: "audacity_record_audio", Description: "Explicitly start, capture, monitor, pause, resume, stop, cancel or retry session-owned audio input. Starting or monitoring activates the selected input device. Use only at the user's request. For pause/resume/stop/cancel/retry, use the recording ID from current status. Stop publishes a new PCM16 WAV; capture waits through automatic completion. No Audacity desktop controls are used.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &local, OpenWorldHint: &local},
	}, func(ctx context.Context, req *mcp.CallToolRequest, input recording.Request) (*mcp.CallToolResult, recording.State, error) {
		state, err := managerFor(req.Session).Apply(ctx, input)
		return nil, visibility(state), err
	})
}

func recordingCapabilities(engine *audio.Engine, options Options) captureCapabilities {
	inventory := recording.Native{}.Discover()
	ready := availability{Available: inventory.Available, Reason: inventory.Reason}
	scope := engine.FilesystemScope()
	if ready.Available && scope.Mode == "restricted" && len(scope.OutputRoots) == 0 {
		ready = availability{Reason: "output_roots_required", SetupHint: "Configure MCP output roots to publish a recording."}
	}
	return captureCapabilities{
		Discover:             availability{Available: true},
		Record:               writeAvailability(ready, options.FileOutput, "Enable file output in the MCP server configuration to record audio."),
		Monitor:              writeAvailability(availability{Available: inventory.Available, Reason: inventory.Reason}, options.FileOutput, "Enable file output in the MCP server configuration to control audio input."),
		MicrophonePermission: inventory.MicrophonePermission,
		MaxDurationSeconds:   recording.MaxDurationSeconds,
		MaxPCMBytes:          recording.MaxPCMBytes,
	}
}

type captureCapabilities struct {
	Discover             availability `json:"discover"`
	Record               availability `json:"record"`
	Monitor              availability `json:"monitor"`
	MicrophonePermission string       `json:"microphone_permission"`
	MaxDurationSeconds   int          `json:"max_duration_seconds"`
	MaxPCMBytes          int          `json:"max_pcm_bytes"`
}
